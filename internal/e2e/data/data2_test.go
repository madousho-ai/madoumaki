//go:build integration

package data_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

// DATA-2: groups.retention_after_left defaults to 0, which never purges.
func TestDATA2_DefaultNeverPurges(t *testing.T) {
	t.Parallel()
	llm := fakellm.New(t)
	clk := testutil.NewClock()
	e := start(t, testutil.AppOptions{LLM: llm, Clock: clk}, testutil.GroupOptions{Members: []int64{20}})
	// Age-based retention would delete records and usage after a year on its own; turn it off, and
	// Root's 30-day exception from fillGroup below, so only the left-group purge is under test.
	e.Root(t).Put(t, "/api/root/retention-settings", map[string]any{"records": nil, "days": nil, "usage_days": nil}).
		MustStatus(t, http.StatusOK)
	e.fillGroup(t, llm)
	e.Root(t).Delete(t, "/api/root/groups/"+id(e.G.ID)+"/retention-cap").MustStatus(t, http.StatusOK)
	before := e.counts(t)

	e.kickBot(t)
	if rg := e.rootGroup(t, e.G.ID); rg.PurgeAt != nil {
		t.Errorf("purge_at = %v, want absent with the default 0", rg.PurgeAt)
	}
	clk.Advance(366 * 24 * time.Hour)
	e.sweep(t)

	if got := e.counts(t); got != before {
		t.Errorf("counts a year after leaving = %+v, want unchanged %+v", got, before)
	}
	if g := e.group(t, e.G.ID); g.PurgedAt != nil {
		t.Errorf("purged_at = %v, want null", g.PurgedAt)
	}
}
