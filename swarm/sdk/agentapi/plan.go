package agentapi

import (
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/roadmap"
	"github.com/gnosh-ai/gnosh/swarm/sdk"
)

func (s *State) next(mission, prefix string) sdk.Receipt {
	s.Revision++
	return sdk.Receipt{ID: fmt.Sprintf("%s:%s:%d", mission, prefix, s.Revision), Revision: s.Revision}
}
func action(g *sdk.Objective, id, title, actor string) sdk.Action {
	return sdk.Action{Action: roadmap.Action{ID: id, Title: title, MissionID: g.MissionID, GoalIDs: []string{g.ID}}, Actor: actor}
}
func (s *State) propose(in sdk.ProposeActionInput, actor string) (sdk.Receipt, *sdk.APIError) {
	if strings.TrimSpace(in.Title) == "" {
		return sdk.Receipt{}, invalid("empty action title")
	}
	for i := range s.Goals {
		g := &s.Goals[i]
		if g.ID != in.ObjectiveID {
			continue
		}
		r := s.next(g.MissionID, "action")
		g.Actions = append(g.Actions, action(g, r.ID, in.Title, actor))
		return r, nil
	}
	return sdk.Receipt{}, Missing("objective")
}

func valid(g *sdk.Objective, v sdk.Measurement) bool { return v.Metric == g.Metric && v.Value >= 0 }

func (s *State) observe(in sdk.RecordObservationInput, actor string) (sdk.Receipt, *sdk.APIError) {
	for i := range s.Goals {
		g := &s.Goals[i]
		for _, a := range g.Actions {
			if a.ID != in.ActionID {
				continue
			}
			if !valid(g, in.Result) {
				return sdk.Receipt{}, invalid("expected a nonnegative measurement of " + g.Metric)
			}
			r := s.next(g.MissionID, "observation")
			o := roadmap.Observation{ID: r.ID, ActionID: a.ID, RecordedAt: time.Now().UTC(), Summary: fmt.Sprintf("%s = %d", g.Metric, in.Result.Value), MemCursor: in.MemCursor}
			g.Observations = append(g.Observations, sdk.Observation{Observation: o, Actor: actor, Result: in.Result})
			return r, nil
		}
	}
	return sdk.Receipt{}, Missing("action")
}
func (s *State) observation(id string) (*sdk.Objective, sdk.Observation) {
	for i := range s.Goals {
		for _, o := range s.Goals[i].Observations {
			if o.ID == id {
				return &s.Goals[i], o
			}
		}
	}
	return nil, sdk.Observation{}
}
func (s *State) verify(in sdk.AttachEvidenceInput, actor string) (sdk.Receipt, *sdk.APIError) {
	g, obs := s.observation(in.ObservationID)
	if g == nil {
		return sdk.Receipt{}, Missing("observation")
	}
	if actor == obs.Actor {
		return sdk.Receipt{}, &sdk.APIError{Status: 422, Code: "self_verification", Message: "an independent actor must attach the evidence"}
	}
	digest, err := hex.DecodeString(in.SHA256)
	if err != nil || len(digest) != 32 {
		return sdk.Receipt{}, invalid("expected a hex SHA-256 digest")
	}
	u, err := url.ParseRequestURI(in.URI)
	if err != nil || !u.IsAbs() {
		return sdk.Receipt{}, invalid("expected an absolute artifact URI")
	}
	if !valid(g, in.Result) {
		return sdk.Receipt{}, invalid("evidence must measure " + g.Metric)
	}
	r := s.next(g.MissionID, "evidence")
	e := roadmap.Evidence{ID: r.ID, ObservationID: obs.ID, URI: in.URI, SHA256: strings.ToLower(in.SHA256)}
	g.Evidence = append(g.Evidence, sdk.Evidence{Evidence: e, Actor: actor, Result: in.Result})
	return r, nil
}
func (s *State) evaluate(in sdk.RequestEvaluationInput, _ string) (sdk.Receipt, *sdk.APIError) {
	g, obs := s.observation(in.ObservationID)
	if g == nil {
		return sdk.Receipt{}, Missing("observation")
	}
	for _, e := range g.Evidence {
		if e.ID != in.EvidenceID {
			continue
		}
		if e.ObservationID != obs.ID {
			return sdk.Receipt{}, invalid("evidence belongs to a different observation")
		}
		if r, ok := s.Evaluations[e.ID]; ok {
			return r, nil
		}
		ev := sdk.Evaluation{ObservationID: obs.ID, EvidenceID: e.ID}
		var next string
		switch {
		case obs.Result != e.Result:
			ev.Decision = "reconcile"
			ev.Reason = "The independent measurement disagrees with the observation."
			next = "Reconcile the measurements for " + g.Metric + " and repeat verification"
		case e.Result.Value < g.Target:
			ev.Decision = "repair"
			ev.Reason = fmt.Sprintf("Verified %s = %d, target %d.", g.Metric, e.Result.Value, g.Target)
			next = fmt.Sprintf("Close the gap of %d in %s and repeat verification", g.Target-e.Result.Value, g.Metric)
		default:
			ev.Decision = "satisfied"
			ev.Reason = fmt.Sprintf("Verified %s meets the target of %d.", g.Metric, g.Target)
		}
		r := s.next(g.MissionID, "evaluation")
		if next != "" {
			ev.NextActionID = r.ID + ":followup"
			g.Actions = append(g.Actions, action(g, ev.NextActionID, next, "swarm"))
		}
		g.Plan = ev.Decision
		r.Evaluation = &ev
		s.Evaluations[e.ID] = r
		return r, nil
	}
	return sdk.Receipt{}, Missing("evidence")
}
