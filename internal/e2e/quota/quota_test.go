//go:build integration

package quota_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

var (
	wednesday  = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	nextMonday = time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)
)

// QUO-6: a calls quota of 2 a week stops the third call before it is sent, names the blueprint in
// quota-failures, and comes back after Monday 00:00. Runs on SQLite and PostgreSQL.
func TestQUO6_CallsQuota(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	clk.Set(wednesday)
	f := start(t, testutil.AppOptions{Clock: clk}, testutil.GroupOptions{})
	up := f.platform(t, "plat", fakellm.ProtocolJev)
	f.patchUpstream(t, up.ID, map[string]any{"quota": callsQuota("week", 2)})
	bpID := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(up)).Main

	for i := range 2 {
		f.pushMessage(t, 5001+i, "加我赚钱")
		f.env.WaitRecords(t, f.g.ID, i+1, 5*time.Second)
		f.env.Settle(t)
		f.pinUsage(t, wednesday)
	}
	f.pushMessage(t, 5003, "加我赚钱")
	f.env.Settle(t)

	if n := len(decisionRequests(f.llm)); n != 2 {
		t.Fatalf("decision requests = %d, want 2", n)
	}
	if n := f.countRecords(t); n != 2 {
		t.Fatalf("execution records = %d, want 2", n)
	}
	st := failedWith(t, f.onlyTrace(t, bpID), "d1", records.StepError{Category: "quota", Reason: "quota_exhausted"})
	if r := st.Decision.QuotaResetAt; r == nil || !r.Equal(nextMonday) {
		t.Fatalf("quota_reset_at = %v, want %v", r, nextMonday)
	}
	var qf struct {
		Items []struct {
			BlueprintID int64     `json:"blueprint_id"`
			NodeID      string    `json:"node_id"`
			ResetAt     time.Time `json:"reset_at"`
			LLMUpstream struct {
				ID   int64  `json:"id"`
				Name string `json:"name"`
			} `json:"llm_upstream"`
		} `json:"items"`
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "quota-failures")).MustStatus(t, http.StatusOK).JSON(t, &qf)
	if len(qf.Items) != 1 || qf.Items[0].BlueprintID != bpID || qf.Items[0].NodeID != "d1" || !qf.Items[0].ResetAt.Equal(nextMonday) ||
		qf.Items[0].LLMUpstream.ID != up.ID || qf.Items[0].LLMUpstream.Name != "plat" {
		t.Fatalf("quota failures = %+v, want blueprint %d node d1 on plat resetting %v", qf.Items, bpID, nextMonday)
	}

	clk.Set(nextMonday.Add(time.Second))
	f.pushMessage(t, 5004, "加我赚钱")
	f.env.WaitRecords(t, f.g.ID, 3, 5*time.Second)
	if n := len(decisionRequests(f.llm)); n != 3 {
		t.Fatalf("decision requests after Monday = %d, want 3", n)
	}
}

// QUO-7: a tokens quota stops at the first kind that reaches its limit; it is checked before the call, so
// one call overshoots (8260974). All three kinds unlimited is refused. Runs on SQLite and PostgreSQL.
func TestQUO7_TokensQuota(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
	up := f.platform(t, "plat", fakellm.ProtocolJev)
	f.patchUpstream(t, up.ID, map[string]any{"quota": tokensQuota("week", -1, 20, -1)})
	bpID := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(up)).Main

	for i := range 2 {
		f.pushMessage(t, 5001+i, "加我赚钱")
		f.env.WaitRecords(t, f.g.ID, i+1, 5*time.Second)
		f.env.Settle(t)
	}
	f.pushMessage(t, 5003, "加我赚钱")
	f.env.Settle(t)
	if n := len(decisionRequests(f.llm)); n != 2 {
		t.Fatalf("decision requests = %d, want 2", n)
	}
	failedWith(t, f.onlyTrace(t, bpID), "d1", records.StepError{Category: "quota", Reason: "quota_exhausted"})
	var v struct {
		Platform []struct {
			Quota *struct {
				Unit         string `json:"unit"`
				InputTokens  *meter `json:"input_tokens"`
				OutputTokens *meter `json:"output_tokens"`
				CacheTokens  *meter `json:"cache_tokens"`
			} `json:"quota"`
		} `json:"platform_llm_upstreams"`
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "llm-upstreams")).MustStatus(t, http.StatusOK).JSON(t, &v)
	q := v.Platform[0].Quota
	if q == nil || q.Unit != "tokens" || *q.InputTokens != (meter{-1, 240}) || *q.OutputTokens != (meter{20, 24}) || *q.CacheTokens != (meter{-1, 0}) {
		t.Fatalf("quota view = %+v, want tokens: input -1/240, output 20/24, cache -1/0", q)
	}

	r := f.root.Patch(t, "/api/root/llm-upstreams/"+strconv.FormatInt(up.ID, 10), map[string]any{"quota": tokensQuota("week", -1, -1, -1)}).
		MustReason(t, http.StatusUnprocessableEntity, "invalid_input")
	if got, want := fieldErrors(t, r), []string{"body.quota=all_unlimited"}; !slices.Equal(got, want) {
		t.Fatalf("errors = %q, want %q", got, want)
	}
}

type meter struct {
	Limit int64 `json:"limit"`
	Used  int64 `json:"used"`
}

// QUO-8: a group's exception replaces the default quota; 0 makes the upstream unusable there; removing it
// returns to the default; a default of 0 stays selectable and fails at run time with quota_exhausted.
func TestQUO8_GroupException(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
	up := f.platform(t, "plat", fakellm.ProtocolJev)
	f.patchUpstream(t, up.ID, map[string]any{"quota": callsQuota("week", 1)})
	a := f.g
	b := f.serve(t, 11)
	ownerB := f.env.Login(t, 11)
	bpA := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(up)).Main
	bpB := bp.CommitMain(t, f.env, b.ID, ownerB.TelegramID, spamChain(up)).Main
	f.setGroupQuota(t, up.ID, a.ID, callsQuota("week", 5))

	for i := range 2 {
		f.pushTo(t, a, 5001+i, "a")
		f.pushTo(t, b, 6001+i, "b")
		f.env.Settle(t)
	}
	if na, nb := f.recordsOf(t, a.ID), f.recordsOf(t, b.ID); na != 2 || nb != 1 {
		t.Fatalf("records A=%d B=%d, want 2 and 1", na, nb)
	}
	failedWith(t, f.lastTrace(t, ownerB, b.ID, bpB), "d1", records.StepError{Category: "quota", Reason: "quota_exhausted"})

	f.setGroupQuota(t, up.ID, a.ID, callsQuota("week", 0))
	usable := func(c *testutil.Client, gid int64) string {
		var v struct {
			Platform []struct {
				Usable         bool    `json:"usable"`
				UnusableReason *string `json:"unusable_reason"`
			} `json:"platform_llm_upstreams"`
		}
		c.Get(t, testutil.GroupPath(gid, "llm-upstreams")).MustStatus(t, http.StatusOK).JSON(t, &v)
		if v.Platform[0].UnusableReason != nil {
			return strconv.FormatBool(v.Platform[0].Usable) + " " + *v.Platform[0].UnusableReason
		}
		return strconv.FormatBool(v.Platform[0].Usable)
	}
	if got := usable(f.owner, a.ID); got != "false quota_zero" {
		t.Fatalf("A with exception 0: %q, want false quota_zero", got)
	}
	f.pushTo(t, a, 5003, "a")
	f.env.Settle(t)
	failedWith(t, f.lastTrace(t, f.owner, a.ID, bpA), "d1", records.StepError{Category: "unavailable", Reason: "quota_zero"})

	f.root.Delete(t, "/api/root/llm-upstreams/"+strconv.FormatInt(up.ID, 10)+"/group-quotas/"+strconv.FormatInt(a.ID, 10)).MustStatus(t, http.StatusNoContent)
	if got := usable(f.owner, a.ID); got != "true" {
		t.Fatalf("A after removing the exception: %q, want true", got)
	}
	f.pushTo(t, a, 5004, "a")
	f.env.Settle(t)
	failedWith(t, f.lastTrace(t, f.owner, a.ID, bpA), "d1", records.StepError{Category: "quota", Reason: "quota_exhausted"})
	if n := len(decisionRequests(f.llm)); n != 3 {
		t.Fatalf("decision requests = %d, want 3", n)
	}

	f.patchUpstream(t, up.ID, map[string]any{"quota": callsQuota("week", 0)})
	c := f.serve(t, 12)
	ownerC := f.env.Login(t, 12)
	if got := usable(ownerC, c.ID); got != "true" {
		t.Fatalf("C with default 0: %q, want true", got)
	}
	bpC := bp.CommitMain(t, f.env, c.ID, ownerC.TelegramID, spamChain(up)).Main
	f.pushTo(t, c, 7001, "c")
	f.env.Settle(t)
	failedWith(t, f.lastTrace(t, ownerC, c.ID, bpC), "d1", records.StepError{Category: "quota", Reason: "quota_exhausted"})
	if n := len(decisionRequests(f.llm)); n != 3 {
		t.Fatalf("decision requests after default 0 = %d, want still 3", n)
	}
}

func keys(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// QUO-9: a group owner sees only the group's own quota and usage: no concurrency or per-minute limit, no
// default quota, no other group's exception, and no Root endpoint.
func TestQUO9_QuotaNotLeaked(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
	up := f.platform(t, "plat", fakellm.ProtocolJev)
	f.patchUpstream(t, up.ID, map[string]any{
		"quota":  callsQuota("month", 9876),
		"limits": map[string]any{"max_concurrency": 7, "per_minute": 4567},
	})
	a := f.g
	b := f.serve(t, 11)
	f.setGroupQuota(t, up.ID, a.ID, callsQuota("week", 5))
	f.setGroupQuota(t, up.ID, b.ID, callsQuota("week", 4321))
	bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(up))
	bp.CommitMain(t, f.env, b.ID, f.env.Login(t, 11).TelegramID, spamChain(up))
	f.pushTo(t, a, 5001, "a")
	f.pushTo(t, b, 6001, "b")
	f.env.WaitRecords(t, a.ID, 1, 5*time.Second)
	f.env.WaitRecords(t, b.ID, 1, 5*time.Second)

	r := f.owner.Get(t, testutil.GroupPath(a.ID, "llm-upstreams")).MustStatus(t, http.StatusOK)
	var v struct {
		Platform []json.RawMessage `json:"platform_llm_upstreams"`
	}
	r.JSON(t, &v)
	if len(v.Platform) != 1 {
		t.Fatalf("platform upstreams = %d, want 1", len(v.Platform))
	}
	if got, want := keys(t, v.Platform[0]), []string{"allow_images", "id", "name", "presets", "protocol", "quota", "unusable_reason", "usable"}; !slices.Equal(got, want) {
		t.Fatalf("platform upstream fields = %q, want %q", got, want)
	}
	var p struct {
		Quota json.RawMessage `json:"quota"`
	}
	if err := json.Unmarshal(v.Platform[0], &p); err != nil {
		t.Fatal(err)
	}
	var q struct {
		Unit   string `json:"unit"`
		Period string `json:"period"`
		Limit  int64  `json:"limit"`
		Used   int64  `json:"used"`
	}
	if err := json.Unmarshal(p.Quota, &q); err != nil {
		t.Fatal(err)
	}
	if q.Unit != "calls" || q.Period != "week" || q.Limit != 5 || q.Used != 1 {
		t.Fatalf("quota = %s, want this group's exception: calls week 5, used 1", p.Quota)
	}
	for _, leak := range []string{"9876", "4567", "4321", "max_concurrency", "per_minute", "default_quota", "month"} {
		if bytes.Contains(r.Body, []byte(leak)) {
			t.Errorf("group view contains %q: %s", leak, r.Body)
		}
	}

	var u struct {
		Rows []struct {
			GroupID int64 `json:"group_id"`
		} `json:"rows"`
		Groups []struct {
			ID int64 `json:"id"`
		} `json:"groups"`
	}
	today := time.Now().UTC().Format(time.DateOnly)
	f.owner.Get(t, testutil.GroupPath(a.ID, "usage")+"?from="+time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly)+"&to="+today).MustStatus(t, http.StatusOK).JSON(t, &u)
	if len(u.Rows) != 1 || u.Rows[0].GroupID != a.ID || len(u.Groups) != 1 || u.Groups[0].ID != a.ID {
		t.Fatalf("group usage = %+v, want one row and one group, both %d", u, a.ID)
	}

	id := strconv.FormatInt(up.ID, 10)
	for _, path := range []string{
		"/api/root/llm-upstreams",
		"/api/root/llm-upstreams/" + id,
		"/api/root/llm-upstreams/" + id + "/group-quotas",
		"/api/root/groups/" + strconv.FormatInt(a.ID, 10) + "/llm-upstream-quotas",
		"/api/root/usage?from=" + today + "&to=" + today,
		testutil.GroupPath(b.ID, "llm-upstreams"),
		testutil.GroupPath(b.ID, "usage") + "?from=" + today + "&to=" + today,
	} {
		f.owner.Get(t, path).MustStatus(t, http.StatusNotFound)
	}
}

// QUO-10: usage is summed by day in quota.timezone, and a range over 92 days is refused. Runs on SQLite and
// PostgreSQL.
func TestQUO10_UsageByDayInTimezone(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{Configure: func(c *config.Config) { c.Quota.Timezone = "Asia/Shanghai" }}, testutil.GroupOptions{})
	bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(f.platform(t, "plat", fakellm.ProtocolJev)))
	f.pushMessage(t, 5001, "加我赚钱")
	f.env.WaitRecords(t, f.g.ID, 1, 5*time.Second)
	f.env.Settle(t)
	f.pinUsage(t, time.Date(2026, 12, 27, 16, 30, 0, 0, time.UTC))

	type row struct {
		Day          string `json:"day"`
		GroupID      int64  `json:"group_id"`
		Source       string `json:"source"`
		Requests     int64  `json:"requests"`
		OK           int64  `json:"ok"`
		InputTokens  int64  `json:"input_tokens"`
		OutputTokens int64  `json:"output_tokens"`
	}
	type usage struct {
		Timezone string `json:"timezone"`
		Rows     []row  `json:"rows"`
	}
	get := func(from, to string) usage {
		return testutil.Do[usage](t, f.owner, http.MethodGet, testutil.GroupPath(f.g.ID, "usage")+"?from="+from+"&to="+to, nil, http.StatusOK)
	}
	u := get("2026-12-28", "2026-12-28")
	want := []row{{Day: "2026-12-28", GroupID: f.g.ID, Source: "blueprint", Requests: 1, OK: 1, InputTokens: 120, OutputTokens: 12}}
	if u.Timezone != "Asia/Shanghai" || !slices.Equal(u.Rows, want) {
		t.Fatalf("usage of 12-28 = %+v, want Asia/Shanghai %+v", u, want)
	}
	if u := get("2026-12-27", "2026-12-27"); len(u.Rows) != 0 {
		t.Fatalf("usage of 12-27 = %+v, want no rows", u.Rows)
	}
	if u := get("2026-01-01", "2026-04-02"); len(u.Rows) != 0 {
		t.Fatalf("usage of a 92-day range (both ends included) = %+v, want no rows", u.Rows)
	}
	r := f.owner.Get(t, testutil.GroupPath(f.g.ID, "usage")+"?from=2026-01-01&to=2026-04-03").MustReason(t, http.StatusUnprocessableEntity, "invalid_input")
	if got, want := fieldErrors(t, r), []string{"query.to=out_of_range"}; !slices.Equal(got, want) {
		t.Fatalf("errors = %q, want %q", got, want)
	}
}
