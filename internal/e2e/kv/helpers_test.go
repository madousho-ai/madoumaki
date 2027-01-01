//go:build integration

package kv_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

const recordWait = 10 * time.Second

// trace fetches an execution record through the record detail API, the way the records page reads it.
func trace(t *testing.T, c *testutil.Client, groupID, recordID int64) records.Trace {
	t.Helper()
	var out struct {
		Trace records.Trace `json:"trace"`
	}
	c.Get(t, testutil.GroupPath(groupID, "records", strconv.FormatInt(recordID, 10))).MustStatus(t, http.StatusOK).JSON(t, &out)
	return out.Trace
}

// step returns the step of node id, failing when the execution did not run it.
func step(t *testing.T, tr records.Trace, id string) records.Step {
	t.Helper()
	for _, s := range tr.Main.Steps {
		if s.NodeID == id {
			return s
		}
	}
	t.Fatalf("trace %s has no step for node %s; steps %s", tr.Task, id, mustJSON(t, tr.Main.Steps))
	return records.Step{}
}

// kvResult is the KV node's recorded result as JSON, so a test compares the whole result at once.
func kvResult(t *testing.T, tr records.Trace, id string) string {
	t.Helper()
	s := step(t, tr, id)
	if s.KV == nil || s.KV.Result == nil {
		t.Fatalf("node %s has no KV result: %s", id, mustJSON(t, s))
	}
	return mustJSON(t, s.KV.Result)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// pushAndRecord pushes one group message and returns the trace of the n-th record of the group (1-based).
func pushAndRecord(t *testing.T, env *testutil.AppEnv, c *testutil.Client, g testutil.ServedGroup, m models.Message, n int) records.Trace {
	t.Helper()
	env.TG.PushGroupMessage(g.ChatID, m)
	rs := env.WaitRecords(t, g.ID, n, recordWait)
	if len(rs) != n {
		t.Fatalf("group %d has %d records, want %d", g.ID, len(rs), n)
	}
	return trace(t, c, g.ID, rs[n-1].ID)
}

func text(from int64, s string) models.Message {
	return models.Message{Text: s, From: &models.User{ID: from, FirstName: "u" + strconv.FormatInt(from, 10)}}
}

type entry struct {
	Name      string     `json:"name"`
	Type      string     `json:"type"`
	Items     int64      `json:"items"`
	ExpiresAt *time.Time `json:"expires_at"`
	Value     *string    `json:"value"`
}

func getEntry(t *testing.T, c *testutil.Client, groupID int64, name string) *testutil.Resp {
	t.Helper()
	return c.Get(t, testutil.GroupPath(groupID, "kv", "entry")+"?name="+url.QueryEscape(name))
}

func setString(t *testing.T, c *testutil.Client, groupID int64, name, value string) {
	t.Helper()
	c.Post(t, testutil.GroupPath(groupID, "kv", "edit"), map[string]any{"op": "set_string", "name": name, "value": value}).
		MustStatus(t, http.StatusOK)
}

// setLimits sets a group's KV limits as Root; nil keeps the instance default.
func setLimits(t *testing.T, env *testutil.AppEnv, groupID int64, itemLimit, rate, burst *int, disabled bool) {
	t.Helper()
	env.Root(t).Put(t, "/api/root/groups/"+strconv.FormatInt(groupID, 10)+"/kv",
		map[string]any{"item_limit": itemLimit, "rate": rate, "burst": burst, "disabled": disabled}).MustStatus(t, http.StatusOK)
}

// gatedSleep is the group KV store's Clock and Sleep: time stands still unless a waiter sleeps.
// While held every sleeper blocks and Release moves time once for all of them, so concurrent waiters
// do not each push the shared clock past one another's deadlines.
type gatedSleep struct {
	mu   sync.Mutex
	now  time.Time
	gate chan struct{}
}

func newGatedSleep() *gatedSleep { return &gatedSleep{now: time.Now().UTC()} }

func (s *gatedSleep) Now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now
}

func (s *gatedSleep) Sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	at, g := s.now.Add(d), s.gate
	s.mu.Unlock()
	if g != nil {
		select {
		case <-g:
			return ctx.Err()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.mu.Lock()
	if at.After(s.now) {
		s.now = at
	}
	s.mu.Unlock()
	return ctx.Err()
}

func (s *gatedSleep) Hold() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gate == nil {
		s.gate = make(chan struct{})
	}
}

// Release lets every blocked sleeper go after moving time forward by d.
func (s *gatedSleep) Release(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = s.now.Add(d)
	if s.gate != nil {
		close(s.gate)
		s.gate = nil
	}
}
