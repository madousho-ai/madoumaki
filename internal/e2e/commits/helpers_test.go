//go:build integration

package commits_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

const (
	ownerID  = int64(10)
	adminID  = int64(11)
	memberID = int64(42)

	recordWait = 10 * time.Second
)

// t0 is where the blueprint service's clock starts in every test.
var t0 = time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)

type fixture struct {
	*testutil.AppEnv

	Clock  *testutil.FrozenClock
	Group  testutil.ServedGroup
	Owner  *testutil.Client
	Admin  *testutil.Client
	Member *testutil.Client
}

// start runs an app with a served supergroup (owner 10, admin 11, member 42) whose blueprint service
// runs on a frozen clock at t0; tune may change the app options before the app starts.
func start(t *testing.T, tune func(*testutil.AppOptions)) *fixture {
	t.Helper()
	clk := testutil.NewFrozenClock(t0)
	opts := testutil.AppOptions{}
	if tune != nil {
		tune(&opts)
	}
	prev := opts.TuneBlueprint
	opts.TuneBlueprint = func(o *blueprint.Options) {
		if prev != nil {
			prev(o)
		}
		o.Clock = clk.Now
	}
	env := testutil.StartApp(t, opts)
	g := env.ServeGroup(t, testutil.GroupOptions{Owner: ownerID, Admins: []int64{adminID}, Members: []int64{memberID}})
	return &fixture{
		AppEnv: env, Clock: clk, Group: g,
		Owner: env.Login(t, ownerID), Admin: env.Login(t, adminID), Member: env.Login(t, memberID),
	}
}

func (f *fixture) path(rest ...string) string { return testutil.GroupPath(f.Group.ID, rest...) }

func ptr[T any](v T) *T { return &v }

func idStr(n int64) string { return strconv.FormatInt(n, 10) }

// ---- responses ----

type actorRef struct {
	TelegramID  int64   `json:"telegram_id"`
	DisplayName *string `json:"display_name"`
}

type commitRef struct {
	ID          int64    `json:"id"`
	CommittedBy actorRef `json:"committed_by"`
	CreatedAt   string   `json:"created_at"`
	Changed     []string `json:"changed"`
}

type problem struct {
	Location string `json:"location"`
	Code     string `json:"code"`
}

type blueprintIssues struct {
	Errors     []problem         `json:"errors"`
	Warnings   []problem         `json:"warnings"`
	NodeEvents map[string]string `json:"node_events"`
}

type turnedOff struct {
	NodeID string `json:"node_id"`
	Field  string `json:"field"`
}

type commitResult struct {
	Commit    *commitRef                 `json:"commit"`
	TurnedOff map[string][]turnedOff     `json:"turned_off"`
	Issues    map[string]blueprintIssues `json:"issues"`
}

type graphInvalidBody struct {
	Status int                        `json:"status"`
	Issues map[string]blueprintIssues `json:"issues"`
}

type errorDetail struct {
	Location string `json:"location"`
	Message  string `json:"message"`
}

type errorBody struct {
	Status int           `json:"status"`
	Errors []errorDetail `json:"errors"`
}

type listItem struct {
	ID      int64   `json:"id"`
	Key     string  `json:"key"`
	IsMain  bool    `json:"is_main"`
	Name    string  `json:"name"`
	Folder  *string `json:"folder"`
	Version int     `json:"version"`
}

type blueprintList struct {
	Head       *commitRef `json:"head"`
	Blueprints []listItem `json:"blueprints"`
}

type checkResult struct {
	Blueprints map[string]blueprintIssues `json:"blueprints"`
	Head       *commitRef                 `json:"head"`
}

type folderItem struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type committedBlueprint struct {
	ID      int64           `json:"id"`
	Key     string          `json:"key"`
	IsMain  bool            `json:"is_main"`
	Name    string          `json:"name"`
	Folder  *string         `json:"folder"`
	Graph   json.RawMessage `json:"graph"`
	Version int             `json:"version"`
}

type commitDetail struct {
	Commit     commitRef            `json:"commit"`
	Folders    []folderItem         `json:"folders"`
	Blueprints []committedBlueprint `json:"blueprints"`
}

type recordDetail struct {
	ID       int64         `json:"id"`
	CommitID int64         `json:"commit_id"`
	Trace    records.Trace `json:"trace"`
}

func recordsBlueprint(id int64, key, name string, version int) records.FrameBlueprint {
	return records.FrameBlueprint{ID: id, Key: key, Name: name, Version: version}
}

type stepView struct {
	Node   string
	Kind   string
	Status string
}

// steps lists the main frame's steps in the order they ran.
func steps(d recordDetail) []stepView {
	out := make([]stepView, len(d.Trace.Main.Steps))
	for i, s := range d.Trace.Main.Steps {
		out[i] = stepView{s.NodeID, s.Kind, s.Status}
	}
	return out
}

// ---- requests ----

// commit posts w with message as c, whatever the answer.
func (f *fixture) commit(t *testing.T, c *testutil.Client, w bp.Workspace, message string) *testutil.Resp {
	t.Helper()
	return c.Post(t, f.path("blueprint-commits"), w.WithMessage(message))
}

// mustCommit posts w as c, requires 201 and returns the new commit.
func (f *fixture) mustCommit(t *testing.T, c *testutil.Client, w bp.Workspace, message string) commitResult {
	t.Helper()
	var r commitResult
	f.commit(t, c, w, message).MustStatus(t, http.StatusCreated).JSON(t, &r)
	if r.Commit == nil {
		t.Fatalf("201 without a commit")
	}
	return r
}

// commitMain commits g as the main blueprint on top of base, as the owner, and returns the commit ID.
func (f *fixture) commitMain(t *testing.T, base *int64, g blueprint.Graph) int64 {
	t.Helper()
	return f.mustCommit(t, f.Owner, bp.Body(base).WithMain(g), "").Commit.ID
}

func (f *fixture) list(t *testing.T) blueprintList {
	t.Helper()
	return testutil.Do[blueprintList](t, f.Owner, http.MethodGet, f.path("blueprints"), nil, http.StatusOK)
}

func (f *fixture) record(t *testing.T, id int64) recordDetail {
	t.Helper()
	return testutil.Do[recordDetail](t, f.Owner, http.MethodGet, f.path("records", idStr(id)), nil, http.StatusOK)
}

// say pushes a text from the member and waits until the group has want execution records.
func (f *fixture) say(t *testing.T, text string, want int) []store.ExecutionRecord {
	t.Helper()
	f.TG.PushGroupText(f.Group.ChatID, memberID, text)
	return f.WaitRecords(t, f.Group.ID, want, recordWait)
}

func idOr0(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// graphJSON is how a graph reads after a round trip through the database, for comparing with what
// was committed.
func graphJSON(t *testing.T, raw []byte) string {
	t.Helper()
	g, err := blueprint.DecodeGraph(raw, true)
	if err != nil {
		t.Fatalf("decode graph %s: %v", raw, err)
	}
	return string(bp.JSON(g))
}
