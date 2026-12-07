// Package console serves the Swarm console and exports its offline
// demo. The static assets are embedded, so one binary carries the whole UI.
package console

import (
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/logring"
)

//go:embed assets testdata/qualification.json
var assets embed.FS

// scriptFiles are joined in this order into the page's one inline script.
var scriptFiles = []string{"model.js", "views.js", "roadmap.js", "mission.js", "fleet.js", "charts.js", "insight.js", "graphs.js", "work.js", "explorer.js", "overview.js", "exec.js", "run.js", "project.js", "evolution.js", "live.js", "client.js"}

func page(f *scenario) (string, error) {
	read := func(name string) ([]byte, error) { return assets.ReadFile("assets/" + name) }
	html, err := read("index.html")
	if err != nil {
		return "", err
	}
	css, err := read("console.css")
	if err != nil {
		return "", err
	}
	font, err := read("inter/latin-wght.woff2")
	if err != nil {
		return "", err
	}
	license, err := read("inter/OFL.txt")
	if err != nil {
		return "", err
	}
	for _, name := range []string{"graphs.css", "views.css", "project.css", "workspace.css", "monitor.css"} {
		part, err := read(name)
		if err != nil {
			return "", err
		}
		css = append(append(css, '\n'), part...)
	}
	sheet := strings.Replace(string(css), "SWARM_INTER", "data:font/woff2;base64,"+base64.StdEncoding.EncodeToString(font), 1)
	var script strings.Builder
	for _, name := range scriptFiles {
		part, err := read(name)
		if err != nil {
			return "", err
		}
		script.Write(part)
		script.WriteByte('\n')
	}
	data, err := json.Marshal(f)
	if err != nil {
		return "", err
	}
	// Include the OFL in the downloadable document as well as in the repository.
	sheet = "/*\n" + string(license) + "\n*/\n" + sheet
	return strings.NewReplacer("/* SWARM_STYLE */", sheet, "/* SWARM_SCRIPT */", script.String(), "/* SWARM_FIXTURE */", string(data)).Replace(string(html)), nil
}

// Loopback reports whether host names the local machine.
func Loopback(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

// Export writes the synthetic, self-contained HTML demo to path.
func Export(path string) error {
	fixture, err := loadScenario()
	if err != nil {
		return err
	}
	content, err := page(&fixture)
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0600)
}

// Config selects the console's data source.
type Config struct {
	// DaemonSocket reads GET /v1/missions over this swarmd Unix socket.
	// Empty serves the synthetic demonstration journal.
	DaemonSocket string
	// Roadmap is optional roadmap metadata for daemon mode.
	Roadmap string
	// RoadmapJSON is inline roadmap metadata, used when Roadmap is empty.
	RoadmapJSON []byte
	// Step is the simulator delay between journal events (0 freezes it).
	Step time.Duration
	// LoopbackOnly rejects requests whose Host header is not loopback, which
	// guards a loopback listener against DNS rebinding.
	LoopbackOnly bool
	// IdentityHeader is set by the authenticating proxy on a loopback listener.
	IdentityHeader string
	// Admins is a comma-separated list of case-sensitive proxy identities.
	Admins string
	// Log receives the console's own lines and, without a daemon, backs the
	// Log view. Nil keeps a small private ring.
	Log *logring.Ring
}

// Handler returns the console HTTP handler.
func Handler(cfg Config) (http.Handler, error) {
	if cfg.IdentityHeader != "" && !cfg.LoopbackOnly {
		return nil, errors.New("the identity header requires a loopback listener")
	}
	if cfg.Step < 0 {
		return nil, errors.New("invalid simulator step")
	}
	if cfg.DaemonSocket == "" && (cfg.Roadmap != "" || len(cfg.RoadmapJSON) != 0) {
		return nil, errors.New("a roadmap requires a daemon socket")
	}
	fixture, err := loadScenario()
	if err != nil {
		return nil, err
	}
	read, source := simulator(fixture, cfg.Step), "simulator"
	if cfg.DaemonSocket != "" {
		read, err = daemonFeed(cfg.DaemonSocket, cfg.Roadmap, cfg.RoadmapJSON)
		if err != nil {
			return nil, err
		}
		source = "daemon"
	}
	content, err := page(nil)
	if err != nil {
		return nil, err
	}
	if cfg.Log == nil {
		cfg.Log = logring.New(500)
	}
	cfg.Log.Logf(logring.Info, "console", "", "", "", "console ready, source %s", source)
	mux := http.NewServeMux()
	access := newAccessPolicy(cfg)
	feed := feedHandler(source, read, access)
	mux.HandleFunc("GET /console/v1/feed", feed)
	mux.HandleFunc("GET /console/v1/p/{project}/feed", feed)
	mux.HandleFunc("GET /api/whoami", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(access.resolve(r))
	})
	insightRoutes(mux, cfg, access)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "ok")
	})
	servePage := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, content)
	}
	mux.HandleFunc("GET /{$}", servePage)
	// The project is in every page URL: /p/<id>/#/view/...
	mux.HandleFunc("GET /p/{project}/{$}", servePage)
	mux.HandleFunc("GET /p/{project}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/p/"+url.PathEscape(r.PathValue("project"))+"/", http.StatusFound)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cfg.LoopbackOnly {
			requestHost := r.Host
			if h, _, err := net.SplitHostPort(requestHost); err == nil {
				requestHost = h
			}
			if !Loopback(requestHost) {
				http.Error(w, "loopback host required", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		mux.ServeHTTP(w, r)
	}), nil
}

// Serve runs handler on ln until ctx ends.
func Serve(ctx context.Context, ln net.Listener, handler http.Handler) error {
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 12 * time.Second, IdleTimeout: 30 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	closing, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := srv.Shutdown(closing); err != nil {
		return err
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
