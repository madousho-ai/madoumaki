//go:build integration

package llm_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/llmupstreams"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakeproxy"
)

type testResult struct {
	Result            string   `json:"result"`
	UpstreamStatus    *int     `json:"upstream_status"`
	Models            []string `json:"models"`
	RetryAfterSeconds int      `json:"retry_after_seconds"`
}

func (f *fixture) testUpstream(t *testing.T, id int64) testResult {
	t.Helper()
	return testutil.Do[testResult](t, f.root, http.MethodPost, "/api/root/llm-upstreams/"+strconv.FormatInt(id, 10)+"/test", nil, http.StatusOK)
}

func (f *fixture) rawUpstream(t *testing.T, name, protocol, key string) int64 {
	t.Helper()
	return f.root.Post(t, "/api/root/llm-upstreams", map[string]any{"name": name, "protocol": protocol, "base_url": f.llm.URLFor(protocol), "key": key}).
		MustStatus(t, http.StatusCreated).ID(t)
}

func status(r testResult) string {
	if r.UpstreamStatus == nil {
		return "-"
	}
	return strconv.Itoa(*r.UpstreamStatus)
}

func paths(rs []fakellm.Request) []string {
	out := []string{}
	for _, r := range rs {
		out = append(out, r.Path)
	}
	return out
}

// LLM-11: test connection results, its 5-second cooldown, and OpenRouter checking /key first (f1908a8).
func TestLLM11_TestConnection(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})

	jev := f.rawUpstream(t, "jev", fakellm.ProtocolJev, fakellm.Key)
	r := f.testUpstream(t, jev)
	if r.Result != "ok" || status(r) != "200" || !slices.Equal(r.Models, []string{"jev-latest"}) {
		t.Fatalf("ok case = %+v (status %s), want ok 200 [jev-latest]", r, status(r))
	}
	r = f.testUpstream(t, jev)
	if r.Result != "cooldown" || r.RetryAfterSeconds != 5 {
		t.Fatalf("immediate retest = %+v, want cooldown with retry_after_seconds 5", r)
	}

	f.llm.SetNoModelList(fakellm.ProtocolAnthropic)
	r = f.testUpstream(t, f.rawUpstream(t, "anth", fakellm.ProtocolAnthropic, fakellm.Key))
	if r.Result != "no_model_list" || status(r) != "404" {
		t.Fatalf("no model list = %+v (status %s), want no_model_list 404", r, status(r))
	}

	r = f.testUpstream(t, f.rawUpstream(t, "oai", fakellm.ProtocolOpenAI, "wrong-key-for-openai"))
	if r.Result != "invalid_key" || status(r) != "401" {
		t.Fatalf("wrong key = %+v (status %s), want invalid_key 401", r, status(r))
	}

	before := len(f.llm.Requests())
	r = f.testUpstream(t, f.rawUpstream(t, "or", fakellm.ProtocolOpenRouterLLM, fakellm.Key))
	if r.Result != "ok" || !slices.Equal(r.Models, []string{"openai/gpt-test"}) {
		t.Fatalf("openrouter = %+v, want ok [openai/gpt-test]", r)
	}
	if got, want := paths(f.llm.Requests()[before:]), []string{"/openrouter/api/v1/key", "/openrouter/api/v1/models"}; !slices.Equal(got, want) {
		t.Fatalf("openrouter test requested %q, want %q", got, want)
	}

	before = len(f.llm.Requests())
	r = f.testUpstream(t, f.rawUpstream(t, "or-bad", fakellm.ProtocolOpenRouterLLM, "wrong-key-for-openrouter"))
	if r.Result != "invalid_key" || status(r) != "401" {
		t.Fatalf("openrouter wrong key = %+v (status %s), want invalid_key 401", r, status(r))
	}
	if got, want := paths(f.llm.Requests()[before:]), []string{"/openrouter/api/v1/key"}; !slices.Equal(got, want) {
		t.Fatalf("openrouter wrong-key test requested %q, want %q", got, want)
	}
}

// LLM-12: one decision on each base protocol acts on the answer and records one usage row with its tokens.
func TestLLM12_BaseProtocols(t *testing.T) {
	t.Parallel()
	for _, p := range []string{fakellm.ProtocolJev, fakellm.ProtocolOpenAI, fakellm.ProtocolAnthropic} {
		t.Run(p, func(t *testing.T) {
			t.Parallel()
			f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
			up := f.platform(t, "plat", p)
			model := map[string]string{fakellm.ProtocolJev: "jev-latest", fakellm.ProtocolOpenAI: "gpt-test", fakellm.ProtocolAnthropic: "claude-test"}[p]
			bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(up))

			f.pushMessage(t, 5001, "加我赚钱")
			rs := f.env.WaitRecords(t, f.g.ID, 1, 5*time.Second)
			f.env.Settle(t)

			dels := f.env.TG.Calls("deleteMessage")
			if len(dels) != 1 || dels[0].Params["message_id"] != "5001" || dels[0].Params["chat_id"] != strconv.FormatInt(f.g.ChatID, 10) {
				t.Fatalf("deleteMessage calls = %+v, want one for message 5001", dels)
			}
			if n := len(decisionRequests(f.llm)); n != 1 {
				t.Fatalf("decision requests = %d, want 1", n)
			}
			tr := f.recordTrace(t, rs[0].ID)
			d := stepOf(t, tr, "d1").Decision
			if d == nil || d.Requests != 1 || deref64(d.InputTokens) != 120 || deref64(d.OutputTokens) != 12 || d.Model != model {
				t.Fatalf("decision step = %+v, want 1 request, 120 in, 12 out, model %s", d, model)
			}
			if a := d.Answers["money"]; a.Yes == nil || !*a.Yes {
				t.Fatalf("answer money = %+v, want yes", a)
			}
			u := f.usage(t)
			if len(u) != 1 {
				t.Fatalf("usage rows = %d, want 1", len(u))
			}
			got := u[0]
			if got.Outcome != "ok" || got.KeyType != "platform" || got.LLMUpstreamKind != "platform" || got.LLMUpstreamID != up.ID ||
				got.RequestedModel != model || deref64(got.InputTokens) != 120 || deref64(got.OutputTokens) != 12 || got.CacheTokens != nil ||
				got.Source != "blueprint" || got.TaskRef == nil || *got.TaskRef != tr.Task {
				t.Fatalf("usage row = %s, want ok platform %s 120/12/nil blueprint task %s", fmtUsage(got), model, tr.Task)
			}
		})
	}
}

func deref64(p *int64) int64 {
	if p == nil {
		return -999
	}
	return *p
}

func fmtUsage(u store.UsageRecord) string {
	b, _ := json.Marshal(map[string]any{"outcome": u.Outcome, "key_type": u.KeyType, "kind": u.LLMUpstreamKind, "id": u.LLMUpstreamID,
		"model": u.RequestedModel, "in": u.InputTokens, "out": u.OutputTokens, "cache": u.CacheTokens, "source": u.Source, "task": u.TaskRef})
	return string(b)
}

// mode tells which answer mode a decision request body used.
func mode(t *testing.T, r fakellm.Request) string {
	t.Helper()
	var b map[string]json.RawMessage
	if err := json.Unmarshal(r.Body, &b); err != nil {
		t.Fatal(err)
	}
	_, structured := b["response_format"]
	if oc, ok := b["output_config"]; ok && strings.Contains(string(oc), `"format"`) {
		structured = true
	}
	_, tools := b["tools"]
	switch {
	case structured && !tools:
		return "structured"
	case tools && !structured:
		return "tool"
	}
	return "unknown"
}

func modes(t *testing.T, rs []fakellm.Request) []string {
	t.Helper()
	out := []string{}
	for _, r := range rs {
		out = append(out, mode(t, r))
	}
	return out
}

func outcomes(rows []store.UsageRecord) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r.Outcome)
	}
	return out
}

// LLM-13: an upstream that rejects structured output (400/422) or answers in plain text is switched to tool
// calling, which is remembered; when tool calling then fails the mark is dropped.
func TestLLM13_SwitchToToolCalling(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, protocol, structured, firstOutcome string
	}{
		{"openai reject400", fakellm.ProtocolOpenAI, fakellm.StructuredReject400, "bad_request"},
		{"openai reject422", fakellm.ProtocolOpenAI, fakellm.StructuredReject422, "bad_request"},
		{"openai plain text", fakellm.ProtocolOpenAI, fakellm.StructuredIgnorePlain, "unparseable"},
		{"anthropic reject400", fakellm.ProtocolAnthropic, fakellm.StructuredReject400, "bad_request"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
			f.llm.SetStructured(c.structured)
			bpID := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(f.platform(t, "plat", c.protocol))).Main

			f.pushMessage(t, 5001, "one")
			f.env.WaitRecords(t, f.g.ID, 1, 5*time.Second)
			f.env.Settle(t)
			if got, want := modes(t, decisionRequests(f.llm)), []string{"structured", "tool"}; !slices.Equal(got, want) {
				t.Fatalf("first call modes = %q, want %q", got, want)
			}
			if got, want := outcomes(f.usage(t)), []string{c.firstOutcome, "ok"}; !slices.Equal(got, want) {
				t.Fatalf("usage outcomes = %q, want %q", got, want)
			}

			f.pushMessage(t, 5002, "two")
			f.env.WaitRecords(t, f.g.ID, 2, 5*time.Second)
			f.env.Settle(t)
			if got, want := modes(t, decisionRequests(f.llm)), []string{"structured", "tool", "tool"}; !slices.Equal(got, want) {
				t.Fatalf("after the switch modes = %q, want %q", got, want)
			}

			f.llm.SetTool(fakellm.ToolReject400)
			f.pushMessage(t, 5003, "three")
			f.env.Settle(t)
			if got, want := modes(t, decisionRequests(f.llm)), []string{"structured", "tool", "tool", "tool"}; !slices.Equal(got, want) {
				t.Fatalf("tool failure modes = %q, want %q", got, want)
			}
			st := stepOf(t, f.onlyTrace(t, bpID), "d1")
			if st.Error == nil || *st.Error != (records.StepError{Category: "upstream", Reason: "bad_request"}) {
				t.Fatalf("tool failure step error = %+v, want upstream/bad_request", st.Error)
			}

			f.llm.SetTool(fakellm.ToolCall)
			f.llm.SetStructured(fakellm.StructuredSupported)
			f.pushMessage(t, 5004, "four")
			f.env.WaitRecords(t, f.g.ID, 3, 5*time.Second)
			f.env.Settle(t)
			if got, want := modes(t, decisionRequests(f.llm)), []string{"structured", "tool", "tool", "tool", "structured"}; !slices.Equal(got, want) {
				t.Fatalf("after the mark was dropped modes = %q, want %q", got, want)
			}
		})
	}
}

// LLM-14: group LLM upstream calls and tests go through Root's group proxy, platform ones do not; the
// password is shown as xxxxx and sending that back keeps it.
func TestLLM14_GroupProxy(t *testing.T) {
	t.Parallel()
	proxy := fakeproxy.New(t)
	f := start(t, testutil.AppOptions{ExtraLLMHosts: []string{proxy.Host()}}, testutil.GroupOptions{})
	f.llm.SetKeys(fakellm.Key, groupKey)

	stored := "http://alice:s3cret@" + proxy.Host()
	shown := "http://alice:xxxxx@" + proxy.Host()
	type settings struct {
		GroupProxy string `json:"group_proxy"`
	}
	s := testutil.Do[settings](t, f.root, http.MethodPut, "/api/root/llm-upstream-settings", map[string]any{"group_proxy": stored}, http.StatusOK)
	if s.GroupProxy != shown {
		t.Fatalf("group_proxy = %q, want %q", s.GroupProxy, shown)
	}

	plat := f.platform(t, "plat", fakellm.ProtocolJev)
	own := f.groupUpstream(t, f.template(t, "tpl", fakellm.ProtocolJev), "own", groupKey)
	// One main blueprint per group: the two decisions that were two blueprints run one after another.
	bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, bp.Chain(bp.Message,
		bp.Decision(plat, bp.YesNo("money", "Is it a money scam?")),
		bp.Decision(bp.Upstream{Group: true, ID: own, ModelID: "jev-latest"}, bp.YesNo("money", "Is it a money scam?")),
		bp.Record(),
	))
	f.push(t, "加我赚钱")
	f.env.WaitRecords(t, f.g.ID, 1, 5*time.Second)
	f.env.Settle(t)

	if n := len(decisionRequests(f.llm)); n != 2 {
		t.Fatalf("decision requests = %d, want 2", n)
	}
	want := []fakeproxy.Request{{Method: "POST", Host: f.llm.Host(), Path: "/jev/v1/systemone"}}
	if got := proxy.Requests(); !slices.Equal(got, want) {
		t.Fatalf("proxied = %+v, want %+v", got, want)
	}

	if r := testutil.Do[testResult](t, f.owner, http.MethodPost, testutil.GroupPath(f.g.ID, "llm-upstreams", strconv.FormatInt(own, 10), "test"), nil, http.StatusOK); r.Result != "ok" {
		t.Fatalf("group test = %+v, want ok", r)
	}
	if r := f.testUpstream(t, plat.ID); r.Result != "ok" {
		t.Fatalf("platform test = %+v, want ok", r)
	}
	want = append(want, fakeproxy.Request{Method: "GET", Host: f.llm.Host(), Path: "/jev/v1/models"})
	if got := proxy.Requests(); !slices.Equal(got, want) {
		t.Fatalf("proxied after tests = %+v, want %+v", got, want)
	}

	s = testutil.Do[settings](t, f.root, http.MethodPut, "/api/root/llm-upstream-settings", map[string]any{"group_proxy": shown}, http.StatusOK)
	if s.GroupProxy != shown {
		t.Fatalf("group_proxy after sending it back = %q, want %q", s.GroupProxy, shown)
	}
	b, err := store.GetGroupBYOK(t.Context(), f.env.DB)
	if err != nil || b.Proxy != stored {
		t.Fatalf("stored proxy = %q, %v; want %q", b.Proxy, err, stored)
	}
}

// LLM-15: with 程序身份 on, OpenRouter requests carry X-OpenRouter-Title: Madoumaki; off, they do not.
func TestLLM15_OpenRouterIdentity(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
	bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(f.platform(t, "or", fakellm.ProtocolOpenRouterLLM)))

	f.pushMessage(t, 5001, "one")
	f.env.WaitRecords(t, f.g.ID, 1, 5*time.Second)
	f.root.Put(t, "/api/root/llm-upstream-settings", map[string]any{"program_identity": map[string]any{"enabled": false}}).MustStatus(t, http.StatusOK)
	f.pushMessage(t, 5002, "two")
	f.env.WaitRecords(t, f.g.ID, 2, 5*time.Second)

	reqs := decisionRequests(f.llm)
	if len(reqs) != 2 {
		t.Fatalf("decision requests = %d, want 2", len(reqs))
	}
	type hdr struct{ title, referer, agent string }
	get := func(r fakellm.Request) hdr {
		return hdr{r.Header.Get("X-Openrouter-Title"), r.Header.Get("Http-Referer"), r.Header.Get("User-Agent")}
	}
	if got, want := get(reqs[0]), (hdr{"Madoumaki", llmupstreams.DefaultIdentityReferer, "madoumaki/test"}); got != want {
		t.Fatalf("identity on: headers %+v, want %+v", got, want)
	}
	if got, want := get(reqs[1]), (hdr{"", "", ""}); got != want {
		t.Fatalf("identity off: headers %+v, want %+v", got, want)
	}
	if _, ok := reqs[1].Header["X-Openrouter-Title"]; ok {
		t.Fatal("identity off: X-OpenRouter-Title header present")
	}
}
