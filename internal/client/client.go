// Package client is a small HTTP client for the PirateTM customer cloud API.
//
// Every call goes to <endpoint>/api/v1/... with a personal API token
// ("Authorization: Bearer tvp_…", issued in the customer area under
// Profile → API tokens). The brand (storefront) is chosen by the host of the
// endpoint, so the endpoint is the address of the site the account lives on,
// for example https://piratetm.com.
//
// A call works in one cloud project of the account: the one named by the
// X-Cloud-Project header, or the account's default project when none is named.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultEndpoint is the PirateTM site.
	DefaultEndpoint = "https://piratetm.com"
	// DefaultTimeout bounds one HTTP request (not a whole operation).
	DefaultTimeout = 2 * time.Minute
	// DefaultMaxRetries is how many times a retryable request is repeated.
	DefaultMaxRetries = 5

	// ProjectHeader names the cloud project a call works in.
	ProjectHeader = "X-Cloud-Project"

	maxErrorBody   = 64 << 10
	maxBackoff     = 30 * time.Second
	maxRetryAfter  = 2 * time.Minute
	initialBackoff = time.Second
)

// Config configures a Client.
type Config struct {
	// Endpoint is the site of the brand, e.g. https://piratetm.com.
	Endpoint string
	// Token is a personal API token (tvp_…).
	Token string
	// ProjectID is the cloud project calls work in when they name none
	// ("" — the account's default project).
	ProjectID string
	// UserAgent identifies the caller.
	UserAgent string
	// Timeout bounds one HTTP request (0 — DefaultTimeout).
	Timeout time.Duration
	// MaxRetries bounds the retries of a retryable request (<0 — none,
	// 0 — DefaultMaxRetries).
	MaxRetries int
	// HTTPClient replaces the HTTP client (tests).
	HTTPClient *http.Client
}

// Client calls the customer cloud API.
type Client struct {
	base       *url.URL
	token      string
	projectID  string
	userAgent  string
	maxRetries int
	http       *http.Client

	mu             sync.Mutex
	defaultProject string
}

// New checks the configuration and returns a client.
func New(cfg Config) (*Client, error) {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	base, err := url.Parse(strings.TrimRight(endpoint, "/"))
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") {
		return nil, fmt.Errorf("the endpoint %q is not an http(s) URL", endpoint)
	}
	if base.RawQuery != "" || base.Fragment != "" {
		return nil, fmt.Errorf("the endpoint %q must not carry a query or a fragment", endpoint)
	}
	token := strings.TrimSpace(cfg.Token)
	if token == "" {
		return nil, errors.New("an API token is required")
	}
	hc := cfg.HTTPClient
	if hc == nil {
		timeout := cfg.Timeout
		if timeout <= 0 {
			timeout = DefaultTimeout
		}
		hc = &http.Client{Timeout: timeout}
	}
	retries := cfg.MaxRetries
	switch {
	case retries == 0:
		retries = DefaultMaxRetries
	case retries < 0:
		retries = 0
	}
	ua := strings.TrimSpace(cfg.UserAgent)
	if ua == "" {
		ua = "terraform-provider-piratetm"
	}
	return &Client{base: base, token: token, projectID: strings.TrimSpace(cfg.ProjectID), userAgent: ua,
		maxRetries: retries, http: hc}, nil
}

// Endpoint is the site the client calls.
func (c *Client) Endpoint() string { return c.base.String() }

// ProjectID is the project calls work in when they name none ("" — the
// account's default project).
func (c *Client) ProjectID() string { return c.projectID }

// Request is one API call.
type Request struct {
	Method string
	// Path is relative to /api/v1, e.g. "/cloud/networks".
	Path  string
	Query url.Values
	// Body is sent as JSON (nil — no body).
	Body any
	// Project is the cloud project of the call ("" — the client's project,
	// else the account's default one).
	Project string
}

// Do sends the request and decodes a JSON answer into out (nil — the answer
// is dropped). A non-2xx answer is an *Error.
func (c *Client) Do(ctx context.Context, req Request, out any) error {
	raw, err := c.DoRaw(ctx, req)
	if err != nil {
		return err
	}
	if out == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s %s: cannot decode the answer: %w", req.Method, req.Path, err)
	}
	return nil
}

// DoRaw sends the request and returns the body of a 2xx answer.
func (c *Client) DoRaw(ctx context.Context, req Request) ([]byte, error) {
	var payload []byte
	if req.Body != nil {
		var err error
		if payload, err = json.Marshal(req.Body); err != nil {
			return nil, fmt.Errorf("%s %s: cannot encode the body: %w", req.Method, req.Path, err)
		}
	}
	target := c.url(req.Path, req.Query)
	project := req.Project
	if project == "" {
		project = c.projectID
	}
	for attempt := 0; ; attempt++ {
		body, status, header, err := c.send(ctx, req.Method, target, project, payload)
		if err == nil && status >= 200 && status < 300 {
			return body, nil
		}
		var apiErr *Error
		if err == nil {
			apiErr = decodeError(req.Method, req.Path, status, body)
			err = apiErr
		}
		if attempt >= c.maxRetries || ctx.Err() != nil || !retryable(req.Method, status, err) {
			return nil, err
		}
		wait := backoff(attempt, header)
		select {
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), err)
		case <-time.After(wait):
		}
	}
}

func (c *Client) url(path string, query url.Values) string {
	u := *c.base
	u.Path = strings.TrimRight(c.base.Path, "/") + "/api/v1/" + strings.TrimLeft(path, "/")
	if len(query) > 0 {
		u.RawQuery = query.Encode()
	}
	return u.String()
}

func (c *Client) send(ctx context.Context, method, target, project string, payload []byte) ([]byte, int, http.Header, error) {
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	r, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, 0, nil, err
	}
	r.Header.Set("Authorization", "Bearer "+c.token)
	r.Header.Set("Accept", "application/json")
	r.Header.Set("User-Agent", c.userAgent)
	if payload != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if project != "" {
		r.Header.Set(ProjectHeader, project)
	}
	resp, err := c.http.Do(r)
	if err != nil {
		return nil, 0, nil, &TransportError{Method: method, URL: redact(target), Err: err}
	}
	defer resp.Body.Close()
	limit := int64(64 << 20)
	if resp.StatusCode >= 300 {
		limit = maxErrorBody
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, 0, nil, &TransportError{Method: method, URL: redact(target), Err: err}
	}
	return data, resp.StatusCode, resp.Header, nil
}

// TransportError is a request that got no HTTP answer.
type TransportError struct {
	Method string
	URL    string
	Err    error
}

func (e *TransportError) Error() string {
	return fmt.Sprintf("%s %s: %v", e.Method, e.URL, e.Err)
}

func (e *TransportError) Unwrap() error { return e.Err }

func redact(target string) string {
	if u, err := url.Parse(target); err == nil {
		u.RawQuery = ""
		return u.String()
	}
	return target
}

// idempotent methods may be repeated after a lost answer.
func idempotent(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut, http.MethodDelete:
		return true
	}
	return false
}

// retryable: a rate-limited request (refused before it was processed) is
// always repeated; a gateway error or a lost answer only when the method is
// idempotent — a create repeated after a timeout could make a second resource.
func retryable(method string, status int, err error) bool {
	if status == http.StatusTooManyRequests {
		return true
	}
	if !idempotent(method) {
		return false
	}
	switch status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	var te *TransportError
	if errors.As(err, &te) {
		// A cancelled operation stops; a lost connection or a request timeout
		// is tried again (the caller's deadline still bounds the loop).
		var ne net.Error
		return !errors.Is(te.Err, context.Canceled) || errors.As(te.Err, &ne) && ne.Timeout()
	}
	return false
}

// backoff honours Retry-After (seconds or an HTTP date), else grows
// exponentially with jitter.
func backoff(attempt int, header http.Header) time.Duration {
	if header != nil {
		if v := strings.TrimSpace(header.Get("Retry-After")); v != "" {
			if secs, err := strconv.Atoi(v); err == nil && secs >= 0 {
				return min(time.Duration(secs)*time.Second+250*time.Millisecond, maxRetryAfter)
			}
			if at, err := http.ParseTime(v); err == nil {
				if d := time.Until(at); d > 0 {
					return min(d, maxRetryAfter)
				}
			}
		}
	}
	d := initialBackoff << min(attempt, 5)
	d = min(d, maxBackoff)
	jitter := time.Duration(rand.Int64N(int64(d / 2)))
	return d/2 + jitter
}

// DefaultProject resolves the project calls without a project work in: the
// client's configured project, else the account's default project (read once).
func (c *Client) DefaultProject(ctx context.Context) (string, error) {
	if c.projectID != "" {
		return c.projectID, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.defaultProject != "" {
		return c.defaultProject, nil
	}
	p, err := c.CurrentProject(ctx, "")
	if err != nil {
		if IsNotFound(err) {
			return "", errors.New("the account has no cloud project yet: activate the cloud in the customer area or create one with the piratetm_project resource")
		}
		return "", err
	}
	c.defaultProject = p.ID
	return p.ID, nil
}
