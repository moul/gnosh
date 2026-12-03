package console

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const identityHeader = "X-Console-Identity"

func roleRequest(h http.Handler, method, path, body string, identities ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "127.0.0.1"
	req.Header.Set("Content-Type", "application/json")
	for _, id := range identities {
		req.Header.Add(identityHeader, id)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestWhoami(t *testing.T) {
	t.Setenv("SWARM_CONSOLE_CONTROL_STUB", "1")
	h, err := Handler(Config{LoopbackOnly: true, IdentityHeader: identityHeader, Admins: " ops, , reviewers "})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		ids   []string
		admin string
	}{
		{"missing", nil, ""},
		{"listed", []string{"reviewers"}, "reviewers"},
		{"unknown", []string{"unknown-id"}, ""},
		{"case mismatch", []string{"Ops"}, ""},
		{"duplicate header", []string{"ops", "unknown-id"}, ""},
		{"combined header", []string{"ops, unknown-id"}, ""},
		{"empty header", []string{""}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := roleRequest(h, "GET", "/api/whoami", "", tc.ids...)
			want := map[string]string{"role": "viewer"}
			if tc.admin != "" {
				want = map[string]string{"role": "admin", "identity": tc.admin}
			}
			var got map[string]string
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || !maps.Equal(got, want) || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("whoami: %d %s", rec.Code, rec.Body)
			}
			for _, path := range []string{"/", "/p/demo/", "/console/v1/feed", "/console/v1/p/demo/doctor"} {
				if rec := roleRequest(h, "GET", path, "", tc.ids...); rec.Code != 200 {
					t.Fatalf("GET %s: %d", path, rec.Code)
				}
			}
		})
	}
}

func TestWriteRoles(t *testing.T) {
	for _, tc := range []struct {
		name, header, stub, id      string
		pauseResume, step, decision int
	}{
		{"missing identity", identityHeader, "", "", 403, 403, 403},
		{"unknown identity with stub", identityHeader, "1", "unknown-id", 403, 403, 403},
		{"listed identity without stub", identityHeader, "", "ops", 200, 200, 200},
		{"legacy read-only", "", "", "ops", 404, 404, 404},
		{"legacy control", "", "1", "", 200, 400, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SWARM_CONSOLE_CONTROL_STUB", tc.stub)
			access := newAccessPolicy(Config{DaemonSocket: "test.sock", IdentityHeader: tc.header, Admins: "ops"})
			var path, body string
			client := &http.Client{Transport: statusTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != "POST" || r.Header.Get(identityHeader) != "" || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("unexpected upstream request: %s %v", r.Method, r.Header)
				}
				path = r.URL.Path
				if r.Body != nil {
					b, err := io.ReadAll(r.Body)
					if err != nil {
						return nil, err
					}
					body = string(b)
				}
				return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
			})}
			get := func(context.Context, string, url.Values) ([]byte, int, error) {
				return []byte(`{"mode":"running","control_enabled":true}`), 200, nil
			}
			mux := http.NewServeMux()
			controlRoutes(mux, "/console/v1", client, get, access)
			controlRoutes(mux, "/console/v1/p/{project}", client, get, access)
			var ids []string
			if tc.id != "" {
				ids = []string{tc.id}
			}
			for _, scope := range []string{"/v1", "/v1/p/demo"} {
				rec := roleRequest(mux, "GET", "/console"+scope+"/autopilot/status", "", ids...)
				var status controlStatus
				if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &status) != nil || status.State != "running" || status.ControlEnabled != (tc.pauseResume == 200) {
					t.Fatalf("status: %d %s", rec.Code, rec.Body)
				}
				const message = `{"message":"Checked."}`
				for _, write := range []struct {
					route, payload, upstream, forwarded string
					code                                int
				}{
					{"/autopilot/control", `{"action":"pause"}`, "/autopilot/pause", "", tc.pauseResume},
					{"/autopilot/control", `{"action":"resume"}`, "/autopilot/resume", "", tc.pauseResume},
					{"/autopilot/control", `{"action":"step"}`, "/autopilot/step", "", tc.step},
					{"/gate/approve/work/nested/review", message, "/gate/approve/work/nested/review", message, tc.decision},
					{"/gate/reject/work/nested/review", message, "/gate/reject/work/nested/review", message, tc.decision},
					{"/runs/run-key/retry", "{}", "/runs/run-key/retry", "", tc.decision},
					{"/human/done/work/manual", message, "/human/done/work/manual", message, tc.decision},
				} {
					path, body = "", ""
					rec := roleRequest(mux, "POST", "/console"+scope+write.route, write.payload, ids...)
					if rec.Code != write.code {
						t.Fatalf("%s %s: got %d %s, want %d", scope, write.upstream, rec.Code, rec.Body, write.code)
					}
					if rec.Code == 403 && (rec.Header().Get("Content-Type") != "application/json" || rec.Body.String() != `{"error":"read-only"}`) {
						t.Fatalf("viewer error: %v %s", rec.Header(), rec.Body)
					}
					if rec.Code == 200 {
						if path != scope+write.upstream || body != write.forwarded {
							t.Fatalf("forwarded %s: %s %s", write.route, path, body)
						}
					} else if path != "" {
						t.Fatalf("denied write reached daemon: %s", path)
					}
				}
			}
		})
	}
}
