//go:build integration

package quota_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

func callsQuota(period string, limit int64) map[string]any {
	return map[string]any{"unit": "calls", "period": period, "limit": limit, "input_tokens": nil, "output_tokens": nil, "cache_tokens": nil}
}

func tokensQuota(period string, in, out, cache int64) map[string]any {
	return map[string]any{"unit": "tokens", "period": period, "limit": nil, "input_tokens": in, "output_tokens": out, "cache_tokens": cache}
}

func (f *fixture) patchUpstream(t *testing.T, id int64, body map[string]any) {
	t.Helper()
	f.root.Patch(t, "/api/root/llm-upstreams/"+strconv.FormatInt(id, 10), body).MustStatus(t, http.StatusOK)
}

func (f *fixture) setGroupQuota(t *testing.T, upstreamID, groupID int64, q map[string]any) {
	t.Helper()
	f.root.Put(t, "/api/root/llm-upstreams/"+strconv.FormatInt(upstreamID, 10)+"/group-quotas/"+strconv.FormatInt(groupID, 10), q).MustStatus(t, http.StatusOK)
}

// serve adds another served group with member 42.
func (f *fixture) serve(t *testing.T, owner int64) testutil.ServedGroup {
	t.Helper()
	return f.env.ServeGroup(t, testutil.GroupOptions{Owner: owner, Members: []int64{member}})
}

func (f *fixture) pushTo(t *testing.T, g testutil.ServedGroup, id int, text string) {
	t.Helper()
	f.env.TG.PushGroupMessage(g.ChatID, models.Message{ID: id, From: &models.User{ID: member, FirstName: "Member"}, Text: text})
}

func (f *fixture) recordsOf(t *testing.T, groupID int64) int64 {
	t.Helper()
	var n int64
	if err := f.env.DB.WithContext(context.Background()).Model(&store.ExecutionRecord{}).Where("group_id = ?", groupID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// lastTrace returns the newest temporary execution log of a blueprint of group g.
func (f *fixture) lastTrace(t *testing.T, c *testutil.Client, groupID, bpID int64) records.Trace {
	t.Helper()
	base := testutil.GroupPath(groupID, "blueprints", strconv.FormatInt(bpID, 10), "traces")
	l := testutil.Do[traceList](t, c, http.MethodGet, base, nil, http.StatusOK)
	if len(l.Items) == 0 {
		t.Fatalf("blueprint %d has no temporary execution log", bpID)
	}
	var out struct {
		Trace records.Trace `json:"trace"`
	}
	c.Get(t, base+"/"+l.Items[0].ID).MustStatus(t, http.StatusOK).JSON(t, &out)
	return out.Trace
}

// pinUsage moves every usage row to at. The LLM client stamps usage rows with its own clock, which
// AppOptions.Clock does not reach (app.go builds llmclient without one), so a scenario on the fake clock
// moves them onto it.
func (f *fixture) pinUsage(t *testing.T, at time.Time) {
	t.Helper()
	if err := f.env.DB.WithContext(context.Background()).Model(&store.UsageRecord{}).Where("1 = 1").Update("at", at.UTC()).Error; err != nil {
		t.Fatal(err)
	}
}

func failedWith(t *testing.T, tr records.Trace, nodeID string, want records.StepError) records.Step {
	t.Helper()
	st := stepOf(t, tr, nodeID)
	if st.Status != records.StatusFailed || st.Error == nil || *st.Error != want {
		t.Fatalf("step %s = %s %+v, want failed %s/%s", nodeID, st.Status, st.Error, want.Category, want.Reason)
	}
	return st
}

func attemptsOf(d *records.DecisionStep) []string {
	out := []string{}
	if d == nil {
		return out
	}
	for _, a := range d.Attempts {
		s := a.Outcome
		if a.Stop != "" {
			s += "/" + a.Stop
		}
		out = append(out, s)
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
