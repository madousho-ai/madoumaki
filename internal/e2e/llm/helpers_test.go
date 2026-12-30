//go:build integration

package llm_test

import (
	"bytes"
	"context"
	"net/http"
	"strconv"
	"sync"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

const member = int64(42)

type fixture struct {
	env   *testutil.AppEnv
	llm   *fakellm.Server
	g     testutil.ServedGroup
	owner *testutil.Client
	root  *testutil.Client
}

// start runs an app with a fakellm upstream and one served group whose plain member is 42.
func start(t *testing.T, opts testutil.AppOptions, gopts testutil.GroupOptions) *fixture {
	t.Helper()
	if opts.LLM == nil {
		opts.LLM = fakellm.New(t)
	}
	env := testutil.StartApp(t, opts)
	gopts.Members = append(gopts.Members, member)
	g := env.ServeGroup(t, gopts)
	return &fixture{env: env, llm: opts.LLM, g: g, owner: env.Login(t, g.Owner), root: env.Root(t)}
}

// platform creates a platform LLM upstream on fakellm with the protocol's model and the fakellm key.
func (f *fixture) platform(t *testing.T, name, protocol string) bp.Upstream {
	t.Helper()
	model := map[string]string{
		fakellm.ProtocolJev: "jev-latest", fakellm.ProtocolOpenAI: "gpt-test", fakellm.ProtocolAnthropic: "claude-test",
		fakellm.ProtocolOpenRouterLLM: "openai/gpt-test", fakellm.ProtocolOpenRouterDecisions: "typesafe/jev-latest",
	}[protocol]
	id, preset := f.env.PlatformUpstream(t, name, protocol, f.llm.URLFor(protocol), fakellm.Key, model)
	return bp.Platform(id, preset)
}

func (f *fixture) template(t *testing.T, name, protocol string) int64 {
	t.Helper()
	return f.root.Post(t, "/api/root/llm-upstream-templates", map[string]any{"name": name, "protocol": protocol, "base_url": f.llm.URLFor(protocol)}).
		MustStatus(t, http.StatusCreated).ID(t)
}

// groupUpstream creates a group LLM upstream from a template, as the owner.
func (f *fixture) groupUpstream(t *testing.T, templateID int64, name, key string) int64 {
	t.Helper()
	return f.owner.Post(t, testutil.GroupPath(f.g.ID, "llm-upstreams"), map[string]any{"template_id": templateID, "name": name, "key": key}).
		MustStatus(t, http.StatusCreated).ID(t)
}

func (f *fixture) enable(t *testing.T, name string, g blueprint.Graph) int64 {
	t.Helper()
	return f.env.EnableBlueprint(t, f.owner, f.g.ID, name, g)
}

// spamChain is decision (question money) -> answer yes -> delete -> record.
func spamChain(up bp.Upstream) blueprint.Graph {
	return bp.Chain(bp.Message,
		bp.Decision(up, bp.YesNo("money", "Is it a money scam?")),
		bp.Condition(`d1.money.answer == "yes"`),
		bp.Delete(),
		bp.Record(),
	)
}

func (f *fixture) push(t *testing.T, text string) {
	t.Helper()
	f.env.TG.PushGroupText(f.g.ChatID, member, text)
}

type traceList struct {
	Items []struct {
		ID         string             `json:"id"`
		Outcome    string             `json:"outcome"`
		KeptFor    string             `json:"kept_for"`
		FailedNode *string            `json:"failed_node"`
		Error      *records.StepError `json:"error"`
	} `json:"items"`
	Total int64 `json:"total"`
}

func (f *fixture) traces(t *testing.T, bpID int64) traceList {
	t.Helper()
	return testutil.Do[traceList](t, f.owner, http.MethodGet, testutil.GroupPath(f.g.ID, "blueprints", strconv.FormatInt(bpID, 10), "traces"), nil, http.StatusOK)
}

func (f *fixture) trace(t *testing.T, bpID int64, id string) records.Trace {
	t.Helper()
	var out struct {
		Trace records.Trace `json:"trace"`
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "blueprints", strconv.FormatInt(bpID, 10), "traces", id)).MustStatus(t, http.StatusOK).JSON(t, &out)
	return out.Trace
}

// onlyTrace returns the single temporary execution log of the blueprint.
func (f *fixture) onlyTrace(t *testing.T, bpID int64) records.Trace {
	t.Helper()
	l := f.traces(t, bpID)
	if l.Total != 1 || len(l.Items) != 1 {
		t.Fatalf("blueprint %d has %d temporary execution logs, want 1", bpID, l.Total)
	}
	return f.trace(t, bpID, l.Items[0].ID)
}

func (f *fixture) recordTrace(t *testing.T, recordID int64) records.Trace {
	t.Helper()
	var out struct {
		Trace records.Trace `json:"trace"`
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "records", strconv.FormatInt(recordID, 10))).MustStatus(t, http.StatusOK).JSON(t, &out)
	return out.Trace
}

func (f *fixture) usage(t *testing.T) []store.UsageRecord {
	t.Helper()
	var rows []store.UsageRecord
	if err := f.env.DB.WithContext(context.Background()).Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

func (f *fixture) countRecords(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := f.env.DB.WithContext(context.Background()).Model(&store.ExecutionRecord{}).Where("group_id = ?", f.g.ID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func decisionRequests(s *fakellm.Server) []fakellm.Request {
	var out []fakellm.Request
	for _, r := range s.Requests() {
		switch r.Path {
		case "/jev/v1/systemone", "/openai/v1/chat/completions", "/anthropic/v1/messages",
			"/openrouter/api/v1/chat/completions", "/openrouter/api/v1/decisions":
			out = append(out, r)
		}
	}
	return out
}

func stepOf(t *testing.T, tr records.Trace, nodeID string) records.Step {
	t.Helper()
	for _, s := range tr.Steps {
		if s.NodeID == nodeID {
			return s
		}
	}
	t.Fatalf("trace %s has no step for node %s; steps %+v", tr.ID, nodeID, tr.Steps)
	return records.Step{}
}

// pushMessage sends a text message with a fixed message ID from member 42.
func (f *fixture) pushMessage(t *testing.T, id int, text string) {
	t.Helper()
	f.env.TG.PushGroupMessage(f.g.ChatID, models.Message{ID: id, From: &models.User{ID: member, FirstName: "Member"}, Text: text})
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type problem struct {
	Detail string `json:"detail"`
	Errors []struct {
		Location string `json:"location"`
		Message  string `json:"message"`
	} `json:"errors"`
}

func problemOf(t *testing.T, r *testutil.Resp) problem {
	t.Helper()
	var p problem
	r.JSON(t, &p)
	return p
}

// fieldErrors renders a problem's errors as "location=message" lines.
func fieldErrors(t *testing.T, r *testutil.Resp) []string {
	t.Helper()
	out := []string{}
	for _, e := range problemOf(t, r).Errors {
		out = append(out, e.Location+"="+e.Message)
	}
	return out
}
