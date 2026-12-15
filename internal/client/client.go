// Package client provides a typed HTTP and Unix-socket client for the tracker API.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bysse/embedded-tracker-workflow/internal/sessions"
	"github.com/bysse/embedded-tracker-workflow/internal/store"
	"github.com/bysse/embedded-tracker-workflow/internal/update"
)

const defaultTimeout = 30 * time.Second

// Client communicates with a running tracker server over HTTP(S) or a Unix domain socket.
type Client struct {
	baseURL string
	HTTP    *http.Client
	display string
}

// New constructs a Client targeting baseURL, which may be an http(s):// URL or
// a unix:///path/to/socket.sock address.
func New(baseURL string) *Client {
	if sock, ok := strings.CutPrefix(baseURL, "unix://"); ok {
		var dialer net.Dialer
		transport := &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", sock)
			},
		}
		return &Client{
			baseURL: "http://unix",
			HTTP:    &http.Client{Timeout: defaultTimeout, Transport: transport},
			display: baseURL,
		}
	}
	trimmed := strings.TrimRight(baseURL, "/")
	return &Client{
		baseURL: trimmed,
		HTTP:    &http.Client{Timeout: defaultTimeout},
		display: trimmed,
	}
}

// APIError represents a non-2xx HTTP response returned by the tracker server.
type APIError struct {
	Status  int
	Message string
}

// Error formats the HTTP status and server message.
func (e *APIError) Error() string {
	return fmt.Sprintf("%s (HTTP %d)", e.Message, e.Status)
}

func parseAPIError(status int, raw []byte) *APIError {
	var payload struct {
		Error string `json:"error"`
	}
	msg := ""
	if json.Unmarshal(raw, &payload) == nil && payload.Error != "" {
		msg = payload.Error
	} else {
		msg = strings.TrimSpace(string(raw))
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	return &APIError{Status: status, Message: msg}
}

// do sends an HTTP request with an optional JSON request body, checks for 2xx
// status, and optionally unmarshals the JSON response into out while returning
// the raw response bytes.
func (c *Client) do(ctx context.Context, method, path string, in, out any) ([]byte, error) {
	var body io.Reader
	if in != nil {
		encoded, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach tracker at %s: %w", c.display, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= http.StatusMultipleChoices {
		return raw, parseAPIError(resp.StatusCode, raw)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return raw, fmt.Errorf("decoding response: %w", err)
		}
	}
	return raw, nil
}

func doVal[T any](ctx context.Context, c *Client, method, path string, in any) (T, []byte, error) {
	var out T
	raw, err := c.do(ctx, method, path, in, &out)
	return out, raw, err
}

func doPtr[T any](ctx context.Context, c *Client, method, path string, in any) (*T, []byte, error) {
	var out T
	raw, err := c.do(ctx, method, path, in, &out)
	return &out, raw, err
}

func esc(segment string) string {
	return url.PathEscape(segment)
}

func listQuery(statuses []string, q string) url.Values {
	v := url.Values{}
	if len(statuses) > 0 {
		v.Set("status", strings.Join(statuses, ","))
	}
	if q != "" {
		v.Set("q", q)
	}
	return v
}

func withQuery(path string, v url.Values) string {
	if len(v) > 0 {
		return path + "?" + v.Encode()
	}
	return path
}

// Health describes the JSON payload returned by GET /healthz.
type Health struct {
	Status  string         `json:"status"`
	Version string         `json:"version"`
	Update  *update.Status `json:"update,omitempty"`
}

// Healthz checks server reachability and access control on GET /healthz.
func (c *Client) Healthz(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach tracker at %s: %w", c.display, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return parseAPIError(resp.StatusCode, raw)
	}
	return nil
}

// HealthzInfo queries GET /healthz and returns the decoded health payload.
func (c *Client) HealthzInfo(ctx context.Context) (*Health, error) {
	h, _, err := doPtr[Health](ctx, c, http.MethodGet, "/healthz", nil)
	if err != nil {
		return nil, err
	}
	return h, nil
}

// Version queries GET /healthz and returns the reported server version string.
func (c *Client) Version(ctx context.Context) (string, error) {
	h, err := c.HealthzInfo(ctx)
	if err != nil {
		return "", err
	}
	return h.Version, nil
}

// ListProjects returns all projects along with the raw JSON response body.
func (c *Client) ListProjects(ctx context.Context) ([]*store.Project, []byte, error) {
	return doVal[[]*store.Project](ctx, c, http.MethodGet, "/projects", nil)
}

// CreateProject creates a new project and returns the created record and raw JSON.
func (c *Client) CreateProject(ctx context.Context, p store.Project) (*store.Project, []byte, error) {
	return doPtr[store.Project](ctx, c, http.MethodPost, "/projects", p)
}

// GetProject retrieves a single project by key.
func (c *Client) GetProject(ctx context.Context, key string) (*store.Project, []byte, error) {
	return doPtr[store.Project](ctx, c, http.MethodGet, "/projects/"+esc(key), nil)
}

// UpdateProject applies a partial update to the project identified by key.
func (c *Client) UpdateProject(ctx context.Context, key string, p store.ProjectPatch) (*store.Project, []byte, error) {
	return doPtr[store.Project](ctx, c, http.MethodPatch, "/projects/"+esc(key), p)
}

// DeleteProject removes the project identified by key; when force is true, its
// issues and ADRs are also deleted.
func (c *Client) DeleteProject(ctx context.Context, key string, force bool) error {
	path := "/projects/" + esc(key)
	if force {
		path += "?force=1"
	}
	_, err := c.do(ctx, http.MethodDelete, path, nil, nil)
	return err
}

// ListIssues returns issues for project key, or across all projects when key is empty.
func (c *Client) ListIssues(ctx context.Context, key string, f store.IssueFilter) ([]*store.Issue, []byte, error) {
	v := listQuery(f.Statuses, f.Query)
	if f.Label != "" {
		v.Set("label", f.Label)
	}
	if f.Epic != "" {
		v.Set("epic", f.Epic)
	}
	path := "/issues"
	if key != "" {
		path = "/projects/" + esc(key) + "/issues"
	}
	return doVal[[]*store.Issue](ctx, c, http.MethodGet, withQuery(path, v), nil)
}

// CreateIssueWith creates an issue in project key using the full NewIssue payload.
func (c *Client) CreateIssueWith(ctx context.Context, key string, in store.NewIssue) (*store.Issue, []byte, error) {
	return doPtr[store.Issue](ctx, c, http.MethodPost, "/projects/"+esc(key)+"/issues", in)
}

// PruneIssues deletes finished issues in project key (or across all projects when
// key is empty) not updated within days days, or lists candidates when dryRun is true.
func (c *Client) PruneIssues(ctx context.Context, key string, days int, dryRun bool) ([]*store.Issue, []byte, error) {
	path := "/issues/prune"
	if key != "" {
		path = "/projects/" + esc(key) + "/issues/prune"
	}
	in := struct {
		Days   int  `json:"days"`
		DryRun bool `json:"dry_run"`
	}{Days: days, DryRun: dryRun}
	return doVal[[]*store.Issue](ctx, c, http.MethodPost, path, in)
}

// ListLabels returns distinct labels used on project key's issues, or across all
// projects when key is empty.
func (c *Client) ListLabels(ctx context.Context, key string) ([]string, []byte, error) {
	path := "/labels"
	if key != "" {
		path = "/projects/" + esc(key) + "/labels"
	}
	return doVal[[]string](ctx, c, http.MethodGet, path, nil)
}

// Stats returns issue summary statistics for project key (or all projects when
// key is empty), optionally filtered by label and windowed to weeks weeks.
func (c *Client) Stats(ctx context.Context, key, label string, weeks int) (*store.Stats, []byte, error) {
	path := "/stats"
	if key != "" {
		path = "/projects/" + esc(key) + "/stats"
	}
	v := url.Values{}
	if label != "" {
		v.Set("label", label)
	}
	if weeks > 0 {
		v.Set("weeks", strconv.Itoa(weeks))
	}
	return doPtr[store.Stats](ctx, c, http.MethodGet, withQuery(path, v), nil)
}

// GetIssue fetches an issue by reference (e.g. "ET-1").
func (c *Client) GetIssue(ctx context.Context, ref string) (*store.Issue, []byte, error) {
	return doPtr[store.Issue](ctx, c, http.MethodGet, "/issues/"+esc(ref), nil)
}

// UpdateIssue applies a partial update to the issue identified by ref.
func (c *Client) UpdateIssue(ctx context.Context, ref string, p store.IssuePatch) (*store.Issue, []byte, error) {
	return doPtr[store.Issue](ctx, c, http.MethodPatch, "/issues/"+esc(ref), p)
}

// ClaimIssues acquires or renews a lease for owner on refs atomically.
// When ttl is empty, the server default is used.
func (c *Client) ClaimIssues(ctx context.Context, refs []string, owner, ttl string, renew bool) ([]*store.Issue, []byte, error) {
	in := struct {
		Refs  []string `json:"refs"`
		Owner string   `json:"owner"`
		TTL   string   `json:"ttl,omitempty"`
		Renew bool     `json:"renew,omitempty"`
	}{Refs: refs, Owner: owner, TTL: ttl, Renew: renew}
	return doVal[[]*store.Issue](ctx, c, http.MethodPost, "/issues/claim", in)
}

// ReleaseIssue drops the lease on ref and updates its status (defaulting to "open").
func (c *Client) ReleaseIssue(ctx context.Context, ref, owner string, force bool, status string) (*store.Issue, []byte, error) {
	in := struct {
		Owner  string `json:"owner,omitempty"`
		Force  bool   `json:"force,omitempty"`
		Status string `json:"status,omitempty"`
	}{Owner: owner, Force: force, Status: status}
	return doPtr[store.Issue](ctx, c, http.MethodPost, "/issues/"+esc(ref)+"/release", in)
}

// AddComment appends a comment to the issue identified by ref.
func (c *Client) AddComment(ctx context.Context, ref, author, body string) (*store.Comment, []byte, error) {
	in := struct {
		Author string `json:"author"`
		Body   string `json:"body"`
	}{Author: author, Body: body}
	return doPtr[store.Comment](ctx, c, http.MethodPost, "/issues/"+esc(ref)+"/comments", in)
}

// ListADRs returns ADRs for project key matching filter f.
func (c *Client) ListADRs(ctx context.Context, key string, f store.ADRFilter) ([]*store.ADR, []byte, error) {
	path := withQuery("/projects/"+esc(key)+"/adrs", listQuery(f.Statuses, f.Query))
	return doVal[[]*store.ADR](ctx, c, http.MethodGet, path, nil)
}

// CreateADR creates an ADR in project key; an empty status uses the server default.
func (c *Client) CreateADR(ctx context.Context, key, title, body, status string) (*store.ADR, []byte, error) {
	in := struct {
		Title  string `json:"title"`
		Body   string `json:"body"`
		Status string `json:"status"`
	}{Title: title, Body: body, Status: status}
	return doPtr[store.ADR](ctx, c, http.MethodPost, "/projects/"+esc(key)+"/adrs", in)
}

// GetADR fetches an ADR by reference (e.g. "ET-ADR-1").
func (c *Client) GetADR(ctx context.Context, ref string) (*store.ADR, []byte, error) {
	return doPtr[store.ADR](ctx, c, http.MethodGet, "/adrs/"+esc(ref), nil)
}

// UpdateADR applies a partial update to the ADR identified by ref.
func (c *Client) UpdateADR(ctx context.Context, ref string, p store.ADRPatch) (*store.ADR, []byte, error) {
	return doPtr[store.ADR](ctx, c, http.MethodPatch, "/adrs/"+esc(ref), p)
}

// RecordSessionEvent posts an agent session lifecycle event to the server.
func (c *Client) RecordSessionEvent(ctx context.Context, ev sessions.Event) error {
	_, err := c.do(ctx, http.MethodPost, "/sessions/events", ev, nil)
	return err
}

// ListSessions returns active sessions filtered by project key (or all when empty).
func (c *Client) ListSessions(ctx context.Context, key string) ([]sessions.Session, []byte, error) {
	return doVal[[]sessions.Session](ctx, c, http.MethodGet, "/sessions?project="+url.QueryEscape(key), nil)
}
