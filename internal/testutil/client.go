//go:build integration

package testutil

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/clientinfo"
	"github.com/madousho-ai/madoumaki/internal/httpapi/middleware"
	"github.com/madousho-ai/madoumaki/internal/store"
)

const RootID = int64(1)

// Client is a logged-in browser: cookie jar, the app's own Origin on every request, paths relative
// to the app's base URL.
type Client struct {
	HTTP       *http.Client
	BaseURL    string
	TelegramID int64
}

type Resp struct {
	Method string
	Path   string
	Status int
	// Reason is the X-Madoumaki-Reason header.
	Reason string
	Header http.Header
	Body   []byte
}

// NewClient returns a client without a session.
func (e *AppEnv) NewClient() *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{HTTP: &http.Client{Jar: jar, Timeout: 30 * time.Second}, BaseURL: e.BaseURL}
}

// Login returns a client logged in as tgID. It issues the session through the auth service instead
// of the deep-link flow, so it is not limited by the per-IP login rate limit and does not check that
// tgID may log in; AUTH scenarios drive the real flow themselves.
func (e *AppEnv) Login(t *testing.T, tgID int64) *Client {
	t.Helper()
	ctx := context.Background()
	name := "User " + strconv.FormatInt(tgID, 10)
	u, err := store.UpsertUserByTelegramID(ctx, e.DB, store.Profile{TelegramID: tgID, DisplayName: name}, time.Now())
	if err != nil {
		t.Fatalf("login %d: %v", tgID, err)
	}
	token, _, err := e.sessions.IssueSession(ctx, nil, u.ID, clientinfo.Info{IP: netip.MustParseAddr("127.0.0.1"), UserAgent: "madoumaki-test", Browser: "test"})
	if err != nil {
		t.Fatalf("login %d: %v", tgID, err)
	}
	c := e.NewClient()
	c.TelegramID = tgID
	base, _ := url.Parse(e.BaseURL)
	ck := middleware.SessionCookie(token, false)
	c.HTTP.Jar.SetCookies(base, []*http.Cookie{&ck})
	return c
}

// Root returns the shared Root client, logging in on first use.
func (e *AppEnv) Root(t *testing.T) *Client {
	t.Helper()
	if e.root == nil {
		e.root = e.Login(t, RootID)
	}
	return e.root
}

// Do sends body as JSON (nil for none; a []byte or json.RawMessage is sent as is).
func (c *Client) Do(t *testing.T, method, path string, body any) *Resp {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	case json.RawMessage:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("%s %s: encode body: %v", method, path, err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, c.BaseURL+path, rd)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Origin", c.BaseURL)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s %s: read body: %v", method, path, err)
	}
	return &Resp{Method: method, Path: path, Status: resp.StatusCode, Reason: resp.Header.Get("X-Madoumaki-Reason"), Header: resp.Header, Body: out}
}

func (c *Client) Get(t *testing.T, path string) *Resp {
	t.Helper()
	return c.Do(t, http.MethodGet, path, nil)
}
func (c *Client) Post(t *testing.T, path string, body any) *Resp {
	t.Helper()
	return c.Do(t, http.MethodPost, path, body)
}
func (c *Client) Put(t *testing.T, path string, body any) *Resp {
	t.Helper()
	return c.Do(t, http.MethodPut, path, body)
}
func (c *Client) Patch(t *testing.T, path string, body any) *Resp {
	t.Helper()
	return c.Do(t, http.MethodPatch, path, body)
}
func (c *Client) Delete(t *testing.T, path string) *Resp {
	t.Helper()
	return c.Do(t, http.MethodDelete, path, nil)
}

// MustStatus fails the test unless the response has status want.
func (r *Resp) MustStatus(t *testing.T, want int) *Resp {
	t.Helper()
	if r.Status != want {
		t.Fatalf("%s %s: status %d (reason %q), want %d; body %s", r.Method, r.Path, r.Status, r.Reason, want, r.Body)
	}
	return r
}

// MustReason fails the test unless the response has status want and X-Madoumaki-Reason reason.
func (r *Resp) MustReason(t *testing.T, want int, reason string) *Resp {
	t.Helper()
	r.MustStatus(t, want)
	if r.Reason != reason {
		t.Fatalf("%s %s: reason %q, want %q; body %s", r.Method, r.Path, r.Reason, reason, r.Body)
	}
	return r
}

// JSON decodes the body into v.
func (r *Resp) JSON(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Fatalf("%s %s: decode %s: %v", r.Method, r.Path, r.Body, err)
	}
}

// ID returns the body's top-level "id".
func (r *Resp) ID(t *testing.T) int64 {
	t.Helper()
	var v struct {
		ID *int64 `json:"id"`
	}
	r.JSON(t, &v)
	if v.ID == nil {
		t.Fatalf("%s %s: no id in %s", r.Method, r.Path, r.Body)
	}
	return *v.ID
}

// Do returns the JSON-decoded body of a request that must answer want.
func Do[T any](t *testing.T, c *Client, method, path string, body any, want int) T {
	t.Helper()
	var v T
	c.Do(t, method, path, body).MustStatus(t, want).JSON(t, &v)
	return v
}

func GroupPath(groupID int64, rest ...string) string {
	p := "/api/groups/" + strconv.FormatInt(groupID, 10)
	if len(rest) > 0 {
		p += "/" + strings.Join(rest, "/")
	}
	return p
}
