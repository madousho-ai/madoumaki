//go:build integration

package blueprint_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	ownerID  = int64(10)
	adminID  = int64(11)
	memberID = int64(42)
	otherID  = int64(43)
	strayID  = int64(77)

	waitFor = 5 * time.Second
)

type fixture struct {
	*testutil.AppEnv

	LLM    *fakellm.Server
	Group  testutil.ServedGroup
	Owner  *testutil.Client
	Admin  *testutil.Client
	Up     int64
	Preset int64
	log    *logBuffer
}

type setup struct {
	opts  testutil.AppOptions
	group testutil.GroupOptions
}

// start runs an app with a served supergroup (owner 10, admin 11, member 42) and a Jev platform
// upstream; tune may change the app and group options before the app starts.
func start(t *testing.T, tune func(*setup)) *fixture {
	t.Helper()
	llm := fakellm.New(t)
	logs := &logBuffer{}
	s := &setup{
		opts:  testutil.AppOptions{LLM: llm, LogWriter: logs},
		group: testutil.GroupOptions{Owner: ownerID, Admins: []int64{adminID}, Members: []int64{memberID, otherID}},
	}
	if tune != nil {
		tune(s)
	}
	env := testutil.StartApp(t, s.opts)
	env.TG.SetUserBio(memberID, "I like coins")
	env.TG.SetUserBio(otherID, "hello")
	f := &fixture{AppEnv: env, LLM: llm, log: logs}
	f.Up, f.Preset = env.PlatformUpstream(t, "Jev", fakellm.ProtocolJev, llm.JevURL(), fakellm.Key, "jev-latest")
	f.Group = env.ServeGroup(t, s.group)
	f.Owner = env.Login(t, f.Group.Owner)
	f.Admin = env.Login(t, adminID)
	return f
}

func (f *fixture) upstream() bp.Upstream { return bp.Platform(f.Up, f.Preset) }

func (f *fixture) money() bp.Node {
	return bp.Decision(f.upstream(), bp.YesNo("money", "是否包含金钱相关内容"))
}

func (f *fixture) path(rest ...string) string { return testutil.GroupPath(f.Group.ID, rest...) }

func bpPath(f *fixture, id int64, rest ...string) string {
	return f.path(append([]string{"blueprints", strconv.FormatInt(id, 10)}, rest...)...)
}

type blueprintList struct {
	Head *struct {
		ID int64 `json:"id"`
	} `json:"head"`
	Blueprints []struct {
		ID     int64  `json:"id"`
		Key    string `json:"key"`
		IsMain bool   `json:"is_main"`
	} `json:"blueprints"`
}

func (f *fixture) list(t *testing.T) blueprintList {
	t.Helper()
	return listOf(t, f.Owner, f.Group.ID)
}

func listOf(t *testing.T, c *testutil.Client, groupID int64) blueprintList {
	t.Helper()
	return testutil.Do[blueprintList](t, c, http.MethodGet, testutil.GroupPath(groupID, "blueprints"), nil, http.StatusOK)
}

// debug turns debug mode on for the main blueprint and returns its ID.
func (f *fixture) debug(t *testing.T) int64 {
	t.Helper()
	id := bp.MainID(t, f, f.Group.ID)
	f.Owner.Patch(t, bpPath(f, id), map[string]any{"debug": true}).MustStatus(t, http.StatusOK)
	return id
}

var msgSeq atomic.Int64

// nextMsgID returns a message ID far from the ones faketg assigns itself (from 1001 up).
func nextMsgID() int { return int(900000 + msgSeq.Add(1)) }

func user(id int64, name string) *models.User {
	return &models.User{ID: id, FirstName: name}
}

// say pushes a text message from a plain member and returns its message ID.
func (f *fixture) say(from *models.User, text string) int {
	id := nextMsgID()
	f.TG.PushGroupMessage(f.Group.ChatID, models.Message{ID: id, From: from, Text: text})
	return id
}

type recordItem struct {
	ID       int64           `json:"id"`
	CommitID int64           `json:"commit_id"`
	Event    string          `json:"event"`
	Trigger  string          `json:"trigger"`
	Edited   bool            `json:"edited"`
	Labels   []string        `json:"labels"`
	Summary  records.Summary `json:"summary"`
}

type recordPage struct {
	Items []recordItem `json:"items"`
	Total int          `json:"total"`
}

type recordDetail struct {
	recordItem

	Trace records.Trace `json:"trace"`
}

type tracePage struct {
	Items []records.TraceSummary `json:"items"`
	Total int                    `json:"total"`
}

type traceDetail struct {
	Trace records.Trace `json:"trace"`
}

func (f *fixture) records(t *testing.T) recordPage {
	t.Helper()
	return testutil.Do[recordPage](t, f.Owner, http.MethodGet, f.path("records"), nil, http.StatusOK)
}

func (f *fixture) record(t *testing.T, id int64) recordDetail {
	t.Helper()
	return testutil.Do[recordDetail](t, f.Owner, http.MethodGet, f.path("records", strconv.FormatInt(id, 10)), nil, http.StatusOK)
}

// waitRecord waits for the group's n-th execution record and returns its detail.
func (f *fixture) waitRecord(t *testing.T, n int) recordDetail {
	t.Helper()
	rs := f.WaitRecords(t, f.Group.ID, n, waitFor)
	return f.record(t, rs[n-1].ID)
}

func (f *fixture) recordCount(t *testing.T) int {
	t.Helper()
	var n int64
	if err := f.DB.Model(&store.ExecutionRecord{}).Where("group_id = ?", f.Group.ID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return int(n)
}

func (f *fixture) traces(t *testing.T, bpID int64) tracePage {
	t.Helper()
	return testutil.Do[tracePage](t, f.Owner, http.MethodGet, bpPath(f, bpID, "traces"), nil, http.StatusOK)
}

func (f *fixture) waitTraces(t *testing.T, bpID int64, n int) tracePage {
	t.Helper()
	var p tracePage
	if !testutil.Poll(waitFor, 20*time.Millisecond, func() bool { p = f.traces(t, bpID); return len(p.Items) >= n }) {
		t.Fatalf("blueprint %d has %d temporary execution logs after %v, want %d", bpID, len(p.Items), waitFor, n)
	}
	return p
}

func (f *fixture) trace(t *testing.T, bpID int64, traceID string) traceDetail {
	t.Helper()
	return testutil.Do[traceDetail](t, f.Owner, http.MethodGet, bpPath(f, bpID, "traces", traceID), nil, http.StatusOK)
}

// decisions counts the decision requests fakellm received (model listing excluded).
func (f *fixture) decisions() int {
	n := 0
	for _, r := range f.LLM.Requests() {
		if r.Method == http.MethodPost {
			n++
		}
	}
	return n
}

func stepKinds(tr records.Trace) []string {
	out := make([]string, len(tr.Main.Steps))
	for i, s := range tr.Main.Steps {
		out[i] = s.Kind
	}
	return out
}

func stepStatuses(tr records.Trace) []string {
	out := make([]string, len(tr.Main.Steps))
	for i, s := range tr.Main.Steps {
		out[i] = s.Status
	}
	return out
}

func (f *fixture) valkeyDump(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	keys, err := f.Valkey.Keys(ctx, "*").Result()
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	for _, k := range keys {
		sb.WriteString(k + " ")
		typ, err := f.Valkey.Type(ctx, k).Result()
		if err != nil {
			t.Fatal(err)
		}
		switch typ {
		case "string":
			v, _ := f.Valkey.Get(ctx, k).Result()
			sb.WriteString(v)
		case "hash":
			v, _ := f.Valkey.HGetAll(ctx, k).Result()
			for fk, x := range v {
				sb.WriteString(fk + "=" + x + " ")
			}
		case "list":
			v, _ := f.Valkey.LRange(ctx, k, 0, -1).Result()
			sb.WriteString(strings.Join(v, " "))
		case "set":
			v, _ := f.Valkey.SMembers(ctx, k).Result()
			sb.WriteString(strings.Join(v, " "))
		case "zset":
			v, _ := f.Valkey.ZRange(ctx, k, 0, -1).Result()
			sb.WriteString(strings.Join(v, " "))
		case "stream":
			v, _ := f.Valkey.XRange(ctx, k, "-", "+").Result()
			for _, m := range v {
				for fk, x := range m.Values {
					sb.WriteString(fk + "=" + toString(x) + " ")
				}
			}
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func (f *fixture) taskKeys(t *testing.T) []string {
	t.Helper()
	keys, err := f.Valkey.Keys(context.Background(), "mdm:task:*").Result()
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(keys)
	return keys
}

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func itoa(n int) string { return strconv.Itoa(n) }

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}
