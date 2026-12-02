package sdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxResponse = 2 << 20

// Client binds one actor to one mission. Its methods may run concurrently.
type Client struct {
	base  string
	actor string
	http  *http.Client
}

// NewClient accepts an absolute HTTP(S) base URL, including an optional path prefix.
// A nil transport uses a bounded HTTP client. Redirects are refused to preserve
// mutation semantics and avoid forwarding agent metadata to another host.
func NewClient(baseURL, mission, actor string, httpClient *http.Client) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("expected an absolute HTTP(S) base URL without credentials, query or fragment")
	}
	if !pathID(mission) || !headerID(actor) {
		return nil, errors.New("a mission and actor are required")
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	h := *httpClient
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{base: strings.TrimRight(u.String(), "/") + "/v1/missions/" + url.PathEscape(mission), actor: actor, http: &h}, nil
}

func pathID(s string) bool { return strings.TrimSpace(s) != "" && s != "." && s != ".." }
func headerID(s string) bool {
	if len(s) == 0 || len(s) > 160 {
		return false
	}
	for _, c := range s {
		if c < 33 || c > 126 {
			return false
		}
	}
	return true
}

// APIError preserves the daemon's status and machine-readable reason.
type APIError struct {
	Status  int    `json:"status"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("swarm HTTP %d (%s): %s", e.Status, e.Code, e.Message)
}

func (c *Client) ReadObjective(ctx context.Context, in ReadObjectiveInput) (Objective, error) {
	var out Objective
	if !pathID(in.ObjectiveID) {
		return out, errors.New("invalid objective_id")
	}
	err := c.call(ctx, http.MethodGet, "/objectives/"+url.PathEscape(in.ObjectiveID), nil, nil, &out)
	return out, err
}

func (c *Client) ProposeAction(ctx context.Context, in ProposeActionInput) (Receipt, error) {
	return c.write(ctx, "/actions", in.WriteOptions, in)
}
func (c *Client) RecordObservation(ctx context.Context, in RecordObservationInput) (Receipt, error) {
	return c.write(ctx, "/observations", in.WriteOptions, in)
}
func (c *Client) AttachEvidence(ctx context.Context, in AttachEvidenceInput) (Receipt, error) {
	return c.write(ctx, "/evidence", in.WriteOptions, in)
}
func (c *Client) RequestEvaluation(ctx context.Context, in RequestEvaluationInput) (Receipt, error) {
	return c.write(ctx, "/evaluations", in.WriteOptions, in)
}
func (c *Client) write(ctx context.Context, path string, opts WriteOptions, body any) (Receipt, error) {
	var out Receipt
	if !headerID(opts.RequestID) {
		return out, errors.New("invalid request_id")
	}
	err := c.call(ctx, http.MethodPost, path, &opts, body, &out)
	return out, err
}

func (c *Client) call(ctx context.Context, method, path string, opts *WriteOptions, body, out any) error {
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Swarm-Actor", c.actor)
	if opts != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", opts.RequestID)
		if opts.IfRevision != nil {
			req.Header.Set("If-Match", strconv.Quote(strconv.FormatUint(*opts.IfRevision, 10)))
		}
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return err
	}
	if len(b) > maxResponse {
		return errors.New("Swarm response exceeds 2 MiB")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var failure APIError
		_ = json.Unmarshal(b, &failure)
		failure.Status = res.StatusCode
		if failure.Message == "" {
			failure.Message = http.StatusText(res.StatusCode)
		}
		return &failure
	}
	if err = json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("decode Swarm response: %w", err)
	}
	return nil
}
