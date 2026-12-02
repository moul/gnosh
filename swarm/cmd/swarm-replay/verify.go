package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

type AttemptView struct {
	Number      int        `json:"attempt"`
	Worker      string     `json:"worker_id"`
	Grant       int        `json:"grant_revision"`
	Until       *time.Time `json:"lease_until"`
	Expired     int        `json:"expired_revision,omitempty"`
	Receipt     int        `json:"result_revision"`
	Disposition string     `json:"disposition"`
	Reason      string     `json:"reason"`
	Proof       *Proof     `json:"proof"`
}

type MemberView struct {
	Worker string `json:"worker_id"`
	Boot   string `json:"linux_boot_id"`
	Cursor int    `json:"observed_through"`
}

type Console struct {
	Mission         string        `json:"mission_id"`
	Action          string        `json:"action_id"`
	Status          string        `json:"status"`
	Canonical       string        `json:"canonical_result_id"`
	Decision        int           `json:"decision_revision"`
	MissionRevision int           `json:"stream_revision"`
	Native          NativeView    `json:"native_readback"`
	Attempts        []AttemptView `json:"attempts"`
	Members         []MemberView  `json:"members"`
}

func rows[T any](dir, file string) ([]T, error) {
	f, err := os.Open(filepath.Join(dir, file))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var list []T
	s := bufio.NewScanner(f)
	for s.Scan() {
		var v T
		if err := json.Unmarshal(s.Bytes(), &v); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", file, len(list)+1, err)
		}
		list = append(list, v)
	}
	return list, s.Err()
}

func validateJournal(ev []Event) error {
	want := []string{"mission.opened", "worker.joined", "worker.joined", "lease.granted", "action.progress", "lease.expired", "lease.granted", "action.progress", "result.accepted", "result.late"}
	if len(ev) != len(want) {
		return fmt.Errorf("expected %d events, got %d", len(want), len(ev))
	}
	for i, e := range ev {
		if e.Kind != want[i] || e.Revision != i+1 || e.Mission != missionID || e.At.IsZero() || i > 0 && e.At.Before(ev[i-1].At) {
			return fmt.Errorf("unexpected event or time at revision %d: %+v", i+1, e)
		}
		if e.Kind != "worker.joined" && e.Action != actionID {
			return fmt.Errorf("foreign action at %d", i+1)
		}
	}
	if ev[1].Worker == ev[2].Worker || ev[1].Boot == ev[2].Boot || len(ev[1].Boot) != 36 || len(ev[2].Boot) != 36 {
		return errors.New("expected distinct guest kernels and members")
	}
	if !(ev[1].Worker == "alpha" && ev[2].Worker == "bravo" || ev[1].Worker == "bravo" && ev[2].Worker == "alpha") {
		return errors.New("missing named guest")
	}
	for _, i := range []int{3, 4, 5, 9} {
		if ev[i].Worker != "alpha" || ev[i].Attempt != 1 {
			return fmt.Errorf("incorrect first grant at %d", i+1)
		}
	}
	for _, i := range []int{6, 7, 8} {
		if ev[i].Worker != "bravo" || ev[i].Attempt != 2 {
			return fmt.Errorf("incorrect replacement grant at %d", i+1)
		}
	}
	for _, i := range []int{4, 7} {
		if ev[i].Proof == nil || ev[i].Proof.Through != 50 || ev[i].Proof.Total != 1275 {
			return fmt.Errorf("no halfway calculation at %d", i+1)
		}
	}
	a, b := ev[3], ev[6]
	if a.Until == nil || b.Until == nil || ev[5].Until == nil || !a.Until.Equal(*ev[5].Until) || !a.At.Before(*a.Until) ||
		!ev[4].At.Before(*a.Until) || ev[5].At.Before(*a.Until) || ev[5].Reason != "daemon_deadline_reached" || !ev[8].At.Before(*b.Until) {
		return errors.New("deadline or expiration evidence differs")
	}
	win, late := ev[8], ev[9]
	if win.Proof == nil || late.Proof == nil || *win.Proof != (Proof{"bravo-2", 100, 5050}) || *late.Proof != (Proof{"alpha-1", 100, 5050}) {
		return errors.New("expected two complete, separately addressable proofs")
	}
	if win.Canonical != win.Proof.ID || late.Canonical != win.Canonical || win.Reason != "current_unexpired_grant" || late.Reason != "grant_superseded" {
		return errors.New("authority or reason differs")
	}
	return nil
}

func validateLab(steps []Step, ev []Event) error {
	byKind := map[string]Step{}
	for _, s := range steps {
		if _, ok := byKind[s.Kind]; ok {
			return fmt.Errorf("duplicate lab step %q", s.Kind)
		}
		byKind[s.Kind] = s
	}
	for _, k := range []string{"halfway", "busy", "winner", "done/alpha", "done/bravo", "vm.stopped", "vm.resumed"} {
		if _, ok := byKind[k]; !ok {
			return fmt.Errorf("missing lab step %q", k)
		}
	}
	stopped, resumed := byKind["vm.stopped"], byKind["vm.resumed"]
	if stopped.Worker != "alpha" || stopped.Cursor != 5 || stopped.Revision != 5 || stopped.At.Before(ev[4].At) || !stopped.At.Before(*ev[3].Until) {
		return errors.New("alpha was not stopped in a valid first grant at recorded progress")
	}
	if resumed.Worker != "alpha" || resumed.Cursor != 5 || resumed.Revision != 9 || resumed.At.Before(ev[8].At) || resumed.At.After(ev[9].At) {
		return errors.New("alpha did not resume after the accepted decision and before its late proof")
	}
	if byKind["busy"].Worker != "bravo" || byKind["busy"].Revision != 5 || byKind["winner"].Cursor != 9 || byKind["winner"].At.After(resumed.At) {
		return errors.New("missing occupied-lease refusal or winner acknowledgement")
	}
	for _, id := range []string{"alpha", "bravo"} {
		s := byKind["done/"+id]
		if s.Worker != id || s.Cursor != len(ev) || s.Revision != len(ev) {
			return fmt.Errorf("%s missed the final decision", id)
		}
	}
	return nil
}

func checkViews(views []NativeView, win Event) error {
	if len(views) != 2 || views[0].Backend != views[1].Backend {
		return errors.New("need initial and final reads of the same backend")
	}
	if views[0].Backend == "fixture" && views[0].Mission == nil && views[1].Mission == nil {
		return nil
	}
	before, after := views[0].Mission, views[1].Mission
	if views[0].Backend != "swarmd" || before == nil || after == nil || before.ID != missionID || after.ID != missionID || before.Revision != 1 || after.Revision != 2 ||
		before.Status != "pending" || after.Status != "succeeded" || len(before.Actions) != 1 || len(after.Actions) != 1 {
		return errors.New("unexpected native mission transition")
	}
	start, end := before.Actions[0], after.Actions[0]
	text := proofText(win)
	if start.ID != actionID || end.ID != actionID || start.Kind != "input" || start.Status != "pending" || start.Proof != nil ||
		end.Status != "succeeded" || end.Ended != after.Revision || end.Proof == nil || end.Proof.Text != text || end.Proof.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(text))) {
		return errors.New("native action's proof or revision differs from the accepted result")
	}
	return nil
}

func inspect(dir string) (Console, error) {
	var c Console
	ev, err := rows[Event](dir, "daemon.jsonl")
	if err != nil {
		return c, err
	}
	if err := validateJournal(ev); err != nil {
		return c, err
	}
	lab, err := rows[Step](dir, "lab.jsonl")
	if err != nil {
		return c, err
	}
	if err := validateLab(lab, ev); err != nil {
		return c, err
	}
	c = Console{Mission: missionID, Action: actionID, Status: "succeeded", Canonical: ev[8].Canonical, Decision: ev[8].Revision, MissionRevision: len(ev)}
	for _, id := range []string{"alpha", "bravo"} {
		observed, err := rows[Observation](dir, id+".jsonl")
		if err != nil {
			return c, err
		}
		if len(observed) != len(ev) {
			return c, fmt.Errorf("%s observed %d/%d", id, len(observed), len(ev))
		}
		lastBatch := -1
		for i, o := range observed {
			if !reflect.DeepEqual(o.Event, ev[i]) || o.After != lastBatch && o.After != i || o.After < 0 || o.After > i {
				return c, fmt.Errorf("%s read a different event or cursor at %d", id, i+1)
			}
			lastBatch = o.After
		}
		if id == "alpha" && (observed[5].After != 5 || observed[8].After != 5) {
			return c, errors.New("alpha did not catch up from its pre-cut cursor")
		}
		views, err := rows[NativeView](dir, id+".native.jsonl")
		if err != nil {
			return c, err
		}
		if err := checkViews(views, ev[8]); err != nil {
			return c, fmt.Errorf("%s: %w", id, err)
		}
		if c.Native.Backend != "" && !reflect.DeepEqual(c.Native, views[1]) {
			return c, errors.New("guests saw different native decisions")
		}
		c.Native = views[1]
		for _, member := range ev[1:3] {
			if member.Worker == id {
				c.Members = append(c.Members, MemberView{id, member.Boot, len(observed)})
			}
		}
	}
	for _, e := range ev {
		switch e.Kind {
		case "lease.granted":
			c.Attempts = append(c.Attempts, AttemptView{Number: e.Attempt, Worker: e.Worker, Grant: e.Revision, Until: e.Until})
		case "lease.expired":
			c.Attempts[e.Attempt-1].Expired = e.Revision
		case "result.accepted", "result.late":
			a := &c.Attempts[e.Attempt-1]
			a.Proof, a.Receipt, a.Reason, a.Disposition = e.Proof, e.Revision, e.Reason, e.Kind
		}
	}
	return c, nil
}

func checkRun(dir string, write bool) error {
	c, err := inspect(dir)
	if err != nil {
		return err
	}
	blob, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	blob = append(blob, '\n')
	path := filepath.Join(dir, "console.json")
	if write {
		if err := os.WriteFile(path, blob, 0600); err != nil {
			return err
		}
	} else {
		saved, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(saved, blob) {
			return errors.New("saved console differs from the observed decision")
		}
	}
	fmt.Printf("%s/%s %s: %s accepted at %d, alpha-1 retained at %d; both guests observed %d events (%s).\n", c.Mission, c.Action, c.Status, c.Canonical, c.Decision, c.Attempts[0].Receipt, c.MissionRevision, c.Native.Backend)
	return nil
}
