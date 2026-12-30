//go:build integration

package runner_test

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

const (
	ownerID = int64(10)
	waitFor = 5 * time.Second
)

// gate is the group KV service's Sleep: a waiting KV node blocks in it until the test opens the gate,
// then sleeps for real. Each blocked call is announced on entered.
type gate struct {
	open    chan struct{}
	entered chan struct{}
	once    sync.Once
}

func newGate() *gate { return &gate{open: make(chan struct{}), entered: make(chan struct{}, 64)} }

func (g *gate) sleep(ctx context.Context, d time.Duration) error {
	select {
	case g.entered <- struct{}{}:
	default:
	}
	select {
	case <-g.open:
	case <-ctx.Done():
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *gate) release() { g.once.Do(func() { close(g.open) }) }

// waitEntered waits until n KV nodes are blocked at the gate.
func (g *gate) waitEntered(t *testing.T, n int) {
	t.Helper()
	for i := range n {
		select {
		case <-g.entered:
		case <-time.After(waitFor):
			t.Fatalf("%d of %d KV nodes reached the group KV wait within %v", i, n, waitFor)
		}
	}
}

func newApp(t *testing.T, opts testutil.AppOptions) *testutil.AppEnv {
	t.Helper()
	opts.LLM = fakellm.New(t)
	return testutil.StartApp(t, opts)
}

// limitKV gives the group one KV command per second with a burst of one.
func limitKV(t *testing.T, env *testutil.AppEnv, groupID int64) {
	t.Helper()
	env.Root(t).Put(t, "/api/root/groups/"+strconv.FormatInt(groupID, 10)+"/kv",
		map[string]any{"item_limit": nil, "rate": 1, "burst": 1, "disabled": false}).MustStatus(t, http.StatusOK)
}

// warnChain increments warn:<sender id> and records the execution.
func warnChain() bp.Node {
	return bp.KVWrite("incr", "warn:{{ src.sender.id }}").Set("max_wait", 10)
}

var msgSeq sync.Mutex
var nextID = 900000

func say(env *testutil.AppEnv, chatID, from int64, text string) {
	msgSeq.Lock()
	nextID++
	id := nextID
	msgSeq.Unlock()
	env.TG.PushGroupMessage(chatID, models.Message{ID: id, From: &models.User{ID: from, FirstName: "u" + strconv.FormatInt(from, 10)}, Text: text})
}

func recordCount(t *testing.T, env *testutil.AppEnv, groupID int64) int {
	t.Helper()
	var n int64
	if err := env.DB.Model(&store.ExecutionRecord{}).Where("group_id = ?", groupID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return int(n)
}

type recordDetail struct {
	ID    int64         `json:"id"`
	Trace records.Trace `json:"trace"`
}

func record(t *testing.T, c *testutil.Client, groupID, id int64) recordDetail {
	t.Helper()
	return testutil.Do[recordDetail](t, c, http.MethodGet, testutil.GroupPath(groupID, "records", strconv.FormatInt(id, 10)), nil, http.StatusOK)
}

// kvStep returns the KV step of a record's trace.
func kvStep(t *testing.T, d recordDetail) records.Step {
	t.Helper()
	for _, s := range d.Trace.Steps {
		if s.KV != nil {
			return s
		}
	}
	t.Fatalf("record %d has no KV step", d.ID)
	return records.Step{}
}

func senderOf(d recordDetail) int64 {
	if m := d.Trace.Snapshot.Message; m != nil && m.From != nil {
		return m.From.ID
	}
	return 0
}

func kvValue(t *testing.T, c *testutil.Client, groupID int64, name string) string {
	t.Helper()
	var e struct {
		Value *string `json:"value"`
	}
	c.Get(t, testutil.GroupPath(groupID, "kv", "entry")+"?name="+name).MustStatus(t, http.StatusOK).JSON(t, &e)
	if e.Value == nil {
		return "<nil>"
	}
	return *e.Value
}

type tracePage struct {
	Items []records.TraceSummary `json:"items"`
	Total int                    `json:"total"`
}

func waitTraces(t *testing.T, c *testutil.Client, groupID, bpID int64, n int) tracePage {
	t.Helper()
	var p tracePage
	path := testutil.GroupPath(groupID, "blueprints", strconv.FormatInt(bpID, 10), "traces")
	if !testutil.Poll(waitFor, 20*time.Millisecond, func() bool {
		p = testutil.Do[tracePage](t, c, http.MethodGet, path, nil, http.StatusOK)
		return len(p.Items) >= n
	}) {
		t.Fatalf("blueprint %d has %d temporary execution logs after %v, want %d", bpID, len(p.Items), waitFor, n)
	}
	return p
}
