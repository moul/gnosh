package console

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSchedulerStatus(t *testing.T) {
	for _, tt := range []struct {
		name, upstream, want string
		daemon               bool
		code                 int
	}{
		{"demo", "", "demo", false, 200},
		{"legacy", "", "unknown", true, 404},
		{"pause bit", `{"paused":true}`, "paused", true, 200},
		{"state", `{"state":"running"}`, "running", true, 200},
		{"effective mode", `{"mode":"draining","waiting_on_human":[]}`, "draining", true, 200},
		{"missing state", `{}`, "unknown", true, 200},
		{"outage", "", "", true, 503},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("SWARM_CONSOLE_CONTROL_STUB", "")
			var client *http.Client
			if tt.daemon {
				client = &http.Client{}
			}
			mux := http.NewServeMux()
			controlRoutes(mux, "/console/v1/p/{project}", client, func(_ context.Context, path string, _ url.Values) ([]byte, int, error) {
				if path != "/v1/p/garden/autopilot/status" || !tt.daemon {
					t.Fatal(path)
				}
				return []byte(tt.upstream), tt.code, nil
			}, accessPolicy{})
			code, body := route(t, mux, "/console/v1/p/garden/autopilot/status")
			if tt.code == 503 {
				if code != 503 {
					t.Fatal(code)
				}
			} else if code != 200 || string(body["state"]) != fmt.Sprintf("%q", tt.want) || string(body["control_enabled"]) != "false" {
				t.Fatalf("status %d %s", code, body)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest("POST", "/console/v1/p/garden/autopilot/control", nil))
			if rec.Code != 404 {
				t.Fatal(rec.Code)
			}
		})
	}
}

func TestEnabledControlForwardsOnlyPauseAndResume(t *testing.T) {
	t.Setenv("SWARM_CONSOLE_CONTROL_STUB", "1")
	var forwarded []string
	client := &http.Client{Transport: statusTransport(func(r *http.Request) (*http.Response, error) {
		forwarded = append(forwarded, r.Method+" "+r.URL.Path)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"mode":"running"}`))}, nil
	})}
	mux := http.NewServeMux()
	for _, base := range []string{"/console/v1", "/console/v1/p/{project}"} {
		controlRoutes(mux, base, client, nil, newAccessPolicy(Config{DaemonSocket: "test.sock"}))
	}
	for _, tc := range []struct {
		path, body string
		code       int
	}{
		{"/console/v1", `{"action":"pause"}`, 200},
		{"/console/v1/p/garden", `{"action":"resume"}`, 200},
		{"/console/v1/p/garden", `{"action":"drain"}`, 400},
		{"/console/v1/p/garden", `{"action":"pause","project":"other"}`, 400},
	} {
		req := httptest.NewRequest("POST", tc.path+"/autopilot/control", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != tc.code {
			t.Fatalf("%s: %d", tc.body, rec.Code)
		}
	}
	if got := strings.Join(forwarded, ","); got != "POST /v1/autopilot/pause,POST /v1/p/garden/autopilot/resume" {
		t.Fatal(got)
	}
}

func TestProjectBudgetStatus(t *testing.T) {
	mux := http.NewServeMux()
	controlRoutes(mux, "/console/v1/p/{project}", &http.Client{}, func(context.Context, string, url.Values) ([]byte, int, error) {
		return []byte(`{"usage_today":{"tokens":73},"limits":{"per_day":{"tokens":1000},"per_mission":{"tokens":120}}}`), 200, nil
	}, accessPolicy{})
	resp := httptest.NewRecorder()
	mux.ServeHTTP(resp, httptest.NewRequest("GET", "/console/v1/p/field/autopilot/status", nil))
	var status controlStatus
	if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &status) != nil ||
		status.Today == nil || status.Today.Tokens != 73 || status.Limits == nil ||
		status.Limits.PerDay.Tokens != 1000 || status.Limits.PerMission.Tokens != 120 {
		t.Fatal(resp.Code, resp.Body)
	}
}
