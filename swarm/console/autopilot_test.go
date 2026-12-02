package console

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type statusTransport func(*http.Request) (*http.Response, error)

func (f statusTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAutopilotFeed(t *testing.T) {
	client := &http.Client{Transport: statusTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.Path != "/v1/p/garden/autopilot/status" {
			return nil, fmt.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{
			"controls":{"global":{"mode":"paused","reason":"Operator requested pause."}},
			"waiting_on_human":[{"mission":"guide","id":"review","kind":"gate","prompt":"Review the guide.","since":"2026-01-01T10:00:00Z"}]
		}`))}, nil
	})}
	request := httptest.NewRequest("GET", "/", nil)
	request.SetPathValue("project", "garden")
	events, err := appendAutopilot(request, client, []event{{Seq: 1, Kind: "roadmap"}})
	if err != nil || len(events) != 3 || events[1].Seq != 2 || events[1].Kind != "autopilot" || events[1].State != "paused" || events[2].Frame != "review" || events[2].At != "2026-01-01T10:00:00Z" {
		t.Fatal(events, err)
	}
}
