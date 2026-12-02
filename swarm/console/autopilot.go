package console

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"

	"github.com/gnosh-ai/gnosh/swarm/internal/autopilot"
)

// Include the operator controls in the existing read-only feed. Older
// daemons predate this resource and still serve their usual mission feed.
func appendAutopilot(r *http.Request, client *http.Client, events []event) ([]event, error) {
	path := scope(r, "/v1/autopilot/status")
	if r.PathValue("project") == "" {
		path = "/v1/p/demo/autopilot/status"
	}
	req, err := http.NewRequestWithContext(r.Context(), "GET", "http://swarm"+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return events, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("read autopilot: %s", resp.Status)
	}
	var status struct {
		Controls map[string]autopilot.Control                        `json:"controls"`
		Waiting  []struct{ Mission, ID, Kind, Prompt, Since string } `json:"waiting_on_human"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&status); err != nil {
		return nil, err
	}
	for _, key := range slices.Sorted(maps.Keys(status.Controls)) {
		c := status.Controls[key]
		events = append(events, event{Seq: len(events) + 1, ID: key, Kind: "autopilot", Mission: c.Mission, State: c.Mode, Reason: c.Reason})
	}
	for _, h := range status.Waiting {
		events = append(events, event{Seq: len(events) + 1, ID: h.ID, Kind: "decision", Mission: h.Mission, Frame: h.ID, State: "waiting", At: h.Since, Title: h.Kind, Detail: h.Prompt})
	}
	return events, nil
}
