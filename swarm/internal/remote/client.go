package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gnosh-ai/gnosh/swarm/internal/runlog"
	"github.com/gnosh-ai/gnosh/swarm/internal/swarm"
)

var dirName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// Client is the worker side: it polls a hub and runs what it is handed with
// a local engine, under its own root directory.
type Client struct {
	URL     string        // the hub's base URL, ending before /poll
	Name    string        // this worker's name, as the hub's token file lists it
	Token   string        // this worker's bearer token
	Engine  swarm.Engine  // the local driver
	Root    string        // projects/ and control/ are created under it
	Timeout time.Duration // one local engine call (default 15s)
	HTTP    *http.Client
	Version string
	Logf    func(format string, args ...any)
}

func (c *Client) logf(format string, args ...any) {
	if c.Logf != nil {
		c.Logf(format, args...)
	}
}

// Localize maps the hub's directories onto this worker's root, keeping only
// their last element, which must be a plain name.
func (c *Client) Localize(job swarm.Job) (swarm.Job, error) {
	project, control := filepath.Base(job.Project), filepath.Base(job.Control)
	if !dirName.MatchString(project) || !dirName.MatchString(control) || strings.Trim(project, ".") == "" || strings.Trim(control, ".") == "" {
		return job, errors.New("job directories are not plain names")
	}
	job.Project = filepath.Join(c.Root, "projects", project)
	job.Control = filepath.Join(c.Root, "control", control)
	if err := os.MkdirAll(job.Control, 0o700); err != nil {
		return job, err
	}
	if err := os.MkdirAll(job.Project, 0o700); err != nil {
		return job, err
	}
	return job, nil
}

func (c *Client) post(ctx context.Context, path string, body any) (*http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(c.URL, "/")+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("X-Swarm-Worker", c.Name)
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	return client.Do(req)
}

// Once polls one time and handles what it gets. It reports whether a request
// was handled.
func (c *Client) Once(ctx context.Context) (bool, error) {
	resp, err := c.post(ctx, "/poll", map[string]string{"version": c.Version})
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return false, nil
	case http.StatusOK:
	default:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return false, fmt.Errorf("poll: %s %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	var req Request
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&req); err != nil {
		return false, fmt.Errorf("poll: %w", err)
	}
	rep := Reply{ID: req.ID}
	if req.Verb != "ensure" && req.Verb != "inspect" {
		rep.Error = "unknown verb " + req.Verb
	} else if job, err := c.Localize(req.Job); err != nil {
		rep.Error = err.Error()
	} else {
		timeout := c.Timeout
		if timeout <= 0 {
			timeout = 15 * time.Second
		}
		call, cancel := context.WithTimeout(ctx, timeout)
		rep.Report, err = c.Engine.Call(call, req.Verb, job)
		cancel()
		if err != nil {
			rep.Error = err.Error()
		}
		if t, terr := runlog.Load(filepath.Join(job.Control, job.Key)); terr == nil && t != nil {
			rep.Trace = t
		}
	}
	if len(rep.Error) > 4096 {
		rep.Error = rep.Error[:4096]
	}
	c.logf("%s %s %s: %s %s", req.Verb, req.Job.Mission, req.Job.Key, rep.Report.Status, rep.Error)
	r2, err := c.post(ctx, "/reply", rep)
	if err != nil {
		return true, err
	}
	r2.Body.Close()
	if r2.StatusCode != http.StatusNoContent && r2.StatusCode != http.StatusGone {
		return true, fmt.Errorf("reply: %s", r2.Status)
	}
	return true, nil
}

// Run polls until ctx ends, backing off on errors up to 30 seconds.
func (c *Client) Run(ctx context.Context) error {
	if c.URL == "" || c.Token == "" || !namePattern.MatchString(c.Name) || c.Engine == nil || !filepath.IsAbs(c.Root) {
		return errors.New("remote worker needs a hub URL, a token, a plain name, an engine and an absolute root")
	}
	backoff := time.Second
	for ctx.Err() == nil {
		if _, err := c.Once(ctx); err != nil {
			if ctx.Err() != nil {
				break
			}
			c.logf("%v (retry in %s)", err, backoff)
			select {
			case <-ctx.Done():
			case <-time.After(backoff):
			}
			backoff = min(2*backoff, 30*time.Second)
			continue
		}
		backoff = time.Second
	}
	return nil
}
