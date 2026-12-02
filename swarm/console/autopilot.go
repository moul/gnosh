package console

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

// Include the operator controls in the existing read-only feed. Older
// daemons predate this resource and still serve their usual mission feed.
func appendAutopilot(r *http.Request, client *http.Client, events []event) ([]event, error) {
	path := scope(r, "/v1/autopilot/status")
	if r.PathValue("project") == "" {
		path = "/v1/p/" + swarm.DefaultProject + "/autopilot/status"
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
	var status controlStatus
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&status); err != nil {
		return nil, err
	}
	for _, key := range slices.Sorted(maps.Keys(status.Controls)) {
		c := status.Controls[key]
		events = append(events, event{Seq: len(events) + 1, ID: key, Kind: "autopilot", Mission: c.Mission, State: c.Mode, Reason: c.Reason})
	}
	for _, h := range status.Waiting {
		events = append(events, event{Seq: len(events) + 1, ID: h.ID, Kind: "decision", Mission: h.Mission, Frame: h.ID, State: "waiting", At: h.Since.Format(time.RFC3339Nano), Title: h.ID, Detail: h.Prompt})
	}
	return events, nil
}
