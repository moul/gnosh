package swarm

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

// Finish the old writer's transaction against its original journal, after
// backup and before either the snapshot or its journal prefix is transformed.
func recoverBeforeMigration(dir string) error {
	if !exists(filepath.Join(dir, pendingCommit)) {
		return nil
	}
	entries, _, err := loadJournal(filepath.Join(dir, journalName))
	if err != nil {
		return err
	}
	s := Store{dir: dir, journal: entries, missions: map[string]Mission{}, pilot: autopilot.NewLedger(DefaultProject), series: newSeries(4000)}
	return s.recoverCommit()
}

// v2 stores already used graph nodes. The earlier, single-store autopilot
// journal used separate goal IDs, sometimes identical to a required mission.
// Preserve revision numbers (including causal references) during conversion.
func migrateAutopilot(dir string) error {
	project := DefaultProject
	if exists(filepath.Join(dir, projectFile)) {
		project = filepath.Base(dir)
	}
	entries, _, err := loadJournal(filepath.Join(dir, journalName))
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, e := range entries {
		used[e.Mission] = true
		used[e.Node] = true
		if e.Goal != nil {
			for _, r := range e.Goal.Requires {
				used[r.Mission] = true
			}
		}
	}
	original := map[string]bool{}
	for _, e := range entries {
		if e.Goal != nil && e.Goal.Project == project {
			original[e.Goal.ID] = true
		}
	}
	names := map[string]string{}
	for _, e := range entries {
		if e.Kind != "goal.created" || e.Goal == nil {
			continue
		}
		id := e.Goal.ID
		old := autopilot.GoalNode(e.Goal.Project, id)
		for i := 0; used[id] || original[id] && old != autopilot.GoalNode(project, id); i++ {
			hash := sha256.Sum256([]byte(fmt.Sprintf("%s/%d", old, i)))
			id = fmt.Sprintf("goal-%.64s-%x", e.Goal.ID, hash[:6])
		}
		names[old] = id
		used[id] = true
	}
	remap := func(ref string) string {
		if id, ok := names[ref]; ok {
			return autopilot.GoalNode(project, id)
		}
		return ref
	}
	fixOrigin := func(o *autopilot.Origin) {
		if o.CausedBy != nil {
			o.CausedBy.Node = remap(o.CausedBy.Node)
		}
	}
	// Snapshots precede the journal replacement. Applying the same conversion
	// again after an interrupted migration leaves their contents unchanged.
	files, err := filepath.Glob(filepath.Join(dir, "missions", "*.json"))
	if err != nil {
		return err
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var m Mission
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		if m.Project == "" {
			continue
		}
		// Keep the directory that existing driver sessions were started in.
		if !segment.MatchString(m.Project) {
			return invalidf("invalid legacy workspace in %s", m.ID)
		}
		if m.Workspace == "" {
			m.Workspace = m.Project
		}
		m.Project = project
		if m.PlanTask != nil {
			m.PlanTask.Goal = remap(m.PlanTask.Goal)
		}
		fixOrigin(&m.Origin)
		for i := range m.Actions {
			fixOrigin(&m.Actions[i].Origin)
		}
		if err := saveJSON(path, m); err != nil {
			return err
		}
	}
	legacyControl, controlRev := legacyProjectControl(entries, project)
	local := runningControl()
	dirty := false
	for i := range entries {
		e := &entries[i]
		if e.Goal != nil {
			g := e.Goal
			if e.Kind == "goal.created" {
				e.Kind, e.NodeKind, e.Node, e.Title = JournalNodeAdded, KindGoal, names[autopilot.GoalNode(g.Project, g.ID)], g.Title
				e.Requires = g.Requires
				for _, dep := range g.DependsOn {
					e.Dependencies = append(e.Dependencies, names[autopilot.GoalNode(g.Project, dep)])
				}
			}
			e.Goal = nil
			dirty = true
		}
		if e.Control != nil && !e.DaemonControl {
			switch {
			case e.Control.Mission != "":
			case e.Control.Project == "" && e.Kind != "autopilot.guard":
				e.DaemonControl = true
			default:
				e.Control.Project = project
			}
			dirty = true
		}
		if e.Control != nil && !e.DaemonControl && e.Control.Project == project {
			local = *e.Control
		}
		if local.Mode == "step" && e.Kind == JournalStatus && e.To == Starting {
			local.Mode = "paused"
		}
		if e.Project != "" {
			e.Project = project
			dirty = true
		}
		fixOrigin(&e.Origin)
		for j := range e.Nodes {
			n := &e.Nodes[j]
			n.ID = remap(n.ID)
			fixOrigin(&n.Origin)
		}
	}
	if controlRev != 0 && local.Mode != legacyControl.Mode {
		// Several formerly independent labels now share the demo project.
		// Keep a pending hold even if a different label resumed later.
		entries = append(entries, JournalEntry{Rev: uint64(len(entries) + 1), At: time.Now().UTC(), Build: Build(), Project: project, Kind: "autopilot.migrated", Control: &legacyControl, Origin: autopilot.Because("operator", controlRev, legacyControl.Reason)})
		dirty = true
	}
	if dirty {
		return rewriteJournal(dir, entries)
	}
	return nil
}

// Collapse the old labels only at the migration boundary. A stopped group
// takes precedence over an armed step, which takes precedence over running.
func legacyProjectControl(entries []JournalEntry, project string) (autopilot.Control, uint64) {
	type setting struct {
		control autopilot.Control
		rev     uint64
	}
	groups := map[string]setting{}
	var last uint64
	for _, e := range entries {
		if c := e.Control; c != nil && c.Mission == "" && !e.DaemonControl {
			if c.Project == "" && e.Kind != "autopilot.guard" {
				delete(groups, "") // a global command supersedes a legacy global guard
			} else {
				groups[c.Project] = setting{*c, e.Rev}
				last = e.Rev
			}
		}
		if e.Kind == JournalStatus && e.To == Starting {
			group := e.Project
			if group == "" {
				group = e.Mission
			}
			if v := groups[group]; v.control.Mode == "step" {
				v.control.Mode, v.control.Reason, v.rev = "paused", "Single step dispatched.", e.Rev
				groups[group] = v
			}
		}
	}
	result := runningControl()
	rank := map[string]int{"running": 0, "step": 1, "draining": 2, "paused": 3}
	for _, id := range slices.Sorted(maps.Keys(groups)) {
		v := groups[id]
		if rank[v.control.Mode] > rank[result.Mode] {
			result = v.control
			last = v.rev
		}
	}
	result.Project = project
	return result, last
}
