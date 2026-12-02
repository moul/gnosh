package demo

import (
	"context"
	"fmt"
	"time"
)

type liveAction struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Status    string   `json:"status"`
	DependsOn []string `json:"depends_on"`
}

type liveMission struct {
	ID      string       `json:"id"`
	Status  string       `json:"status"`
	Actions []liveAction `json:"actions"`
}

// Direct plays the people around the demo until ctx ends: it spawns the fix
// mission when the audit reports its finding, the escalation mission when a
// todo gives up, and fills each gate once its upstream work has succeeded
// and its scripted delay has passed. Every decision goes to say.
func Direct(ctx context.Context, socket string, speed float64, say func(level, mission, action, text string)) error {
	c := NewClient(socket)
	tick := time.Duration(float64(time.Second) / speed)
	tick = max(tick, 50*time.Millisecond)
	readySince := map[string]time.Time{}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		var list []liveMission
		if err := c.Call(ctx, "GET", "/v1/missions", nil, &list); err == nil {
			step(ctx, c, list, speed, readySince, say)
		} else if ctx.Err() == nil {
			say("warn", "", "", "director: "+err.Error())
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

func step(ctx context.Context, c Client, list []liveMission, speed float64, readySince map[string]time.Time, say func(level, mission, action, text string)) {
	status := map[string]string{} // "mission" and "mission/action" to status
	missions := map[string]liveMission{}
	for _, mi := range list {
		missions[mi.ID] = mi
		status[mi.ID] = mi.Status
		for _, a := range mi.Actions {
			status[mi.ID+"/"+a.ID] = a.Status
		}
	}
	for _, sp := range Spawns {
		if status[sp.When] != sp.State || status[sp.Mission] != "" {
			continue
		}
		for _, mi := range Spawned {
			if mi.ID != sp.Mission {
				continue
			}
			if err := c.Call(ctx, "PUT", "/v1/missions/"+mi.ID, mi.Definition(), nil); err != nil {
				say("warn", mi.ID, "", "director: spawn failed: "+err.Error())
				continue
			}
			say("info", mi.ID, "", "director: spawned "+mi.ID+" because "+sp.When+" "+sp.State)
		}
	}
	for _, g := range Gates {
		key := g.Mission + "/" + g.Action
		if status[key] != "pending" {
			continue
		}
		ready := true
		for _, a := range missions[g.Mission].Actions {
			if a.ID == g.Action {
				for _, d := range a.DependsOn {
					ready = ready && status[g.Mission+"/"+d] == "succeeded"
				}
			}
		}
		for _, up := range g.After {
			ready = ready && status[up] == "succeeded"
		}
		if !ready {
			continue
		}
		since, seen := readySince[key]
		if !seen {
			readySince[key] = time.Now()
			say("info", g.Mission, g.Action, fmt.Sprintf("director: gate %s is ready; holding it for %.0fs of scripted review", key, g.Delay))
			continue
		}
		if time.Since(since).Seconds()*speed < g.Delay {
			continue
		}
		body := map[string]string{"text": g.Text}
		if err := c.Call(ctx, "PUT", "/v1/missions/"+g.Mission+"/inputs/"+g.Action, body, nil); err != nil {
			say("warn", g.Mission, g.Action, "director: gate failed: "+err.Error())
			continue
		}
		say("info", g.Mission, g.Action, "director: opened "+key+": "+g.Text)
	}
}
