//go:build integration

package material

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/enrich"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

func (f *fixture) referencesBlueprint(t *testing.T, pages bool) {
	t.Helper()
	f.setGrants(t, grantSet{References: true, PublicPages: pages})
	src := bp.MessageSource().Enrich(nodes.EnrichReferences)
	if pages {
		src = src.Enrich(nodes.EnrichPublicPages)
	}
	bp.CommitMain(t, f, f.g.ID, f.owner.TelegramID, bp.ChainFrom(src, f.decision(), bp.Record()))
}

// MAT-3: a mention written with a full-width ＠ is looked up, its title and description reach the
// prompt, and the profile cache answers the second message.
func TestMAT3_ReferenceInPromptAndCached(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.channel(spamChat, "spam_ch", spamTitle, spamDesc)
	f.referencesBlueprint(t, false)

	f.pushText("加 ＠Spam_Ch 了解")
	tr := f.record(t, 1).Trace
	if mat := string(decisionStep(t, tr).Decision.Material); !strings.Contains(mat, spamProfile) {
		t.Fatalf("material %s lacks %s", mat, spamProfile)
	}
	body := string(f.lastDecisionBody(t))
	if !strings.Contains(body, spamTitle) || !strings.Contains(body, spamDesc) {
		t.Fatalf("prompt lacks the title %q or the description %q: %s", spamTitle, spamDesc, body)
	}
	if u := profileUse(t, tr, "reference", "spam_ch"); u.Status != records.StatusOK || u.Source != records.SourceFetched {
		t.Fatalf("first lookup %+v, want ok fetched", u)
	}

	f.pushText("加 ＠Spam_Ch 了解")
	tr = f.record(t, 2).Trace
	if mat := string(decisionStep(t, tr).Decision.Material); !strings.Contains(mat, spamProfile) {
		t.Fatalf("second material %s lacks %s", mat, spamProfile)
	}
	if u := profileUse(t, tr, "reference", "spam_ch"); u.Status != records.StatusOK || u.Source != records.SourceCache {
		t.Fatalf("second lookup %+v, want ok cache", u)
	}
	if n := f.usernameLookups("spam_ch"); n != 1 {
		t.Fatalf("getChat @spam_ch %d times, want 1", n)
	}
}

// MAT-4: the per-task lookup budget caps lookups, the rest are over_budget and the decision still runs;
// the Root setting is range-checked (按代码 8c823f7).
func TestMAT4_LookupBudget(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.channel(-1009000000011, "ch_aaa", "频道甲", "甲")
	f.channel(-1009000000012, "ch_bbb", "频道乙", "乙")

	type budget struct {
		Lookups       int `json:"lookups"`
		WindowSeconds int `json:"window_seconds"`
	}
	var d budget
	f.Root(t).Get(t, "/api/root/lookup-budget").MustStatus(t, http.StatusOK).JSON(t, &d)
	if d != (budget{12, 10}) {
		t.Fatalf("default lookup budget %+v, want 12 lookups in 10 seconds", d)
	}
	for _, n := range []int{0, 51} {
		var e struct {
			Errors []struct {
				Location string `json:"location"`
				Message  string `json:"message"`
			} `json:"errors"`
		}
		f.Root(t).Put(t, "/api/root/lookup-budget", budget{n, 10}).MustReason(t, http.StatusUnprocessableEntity, "invalid_input").JSON(t, &e)
		if len(e.Errors) != 1 || e.Errors[0].Location != "body.lookups" || e.Errors[0].Message != "out_of_range" {
			t.Fatalf("lookups %d: errors %+v, want body.lookups out_of_range", n, e.Errors)
		}
	}
	f.Root(t).Get(t, "/api/root/lookup-budget").MustStatus(t, http.StatusOK).JSON(t, &d)
	if d != (budget{12, 10}) {
		t.Fatalf("lookup budget after rejected writes %+v", d)
	}
	f.Root(t).Put(t, "/api/root/lookup-budget", budget{1, 10}).MustStatus(t, http.StatusOK)

	f.referencesBlueprint(t, false)
	f.pushText("看 @ch_aaa 和 @ch_bbb")
	tr := f.record(t, 1).Trace
	if n := f.allUsernameLookups(); n != 1 {
		t.Fatalf("%d username lookups, want 1", n)
	}
	if u := profileUse(t, tr, "reference", "ch_aaa"); u.Status != records.StatusOK || u.Source != records.SourceFetched {
		t.Fatalf("ch_aaa %+v, want ok fetched", u)
	}
	if u := profileUse(t, tr, "reference", "ch_bbb"); u.Status != records.StatusOverBudget || u.Source != "" {
		t.Fatalf("ch_bbb %+v, want over_budget with no source", u)
	}
	if st := decisionStep(t, tr); st.Status != records.StatusOK || st.Decision.Requests != 1 {
		t.Fatalf("decision step %s with %d requests, want ok with 1", st.Status, st.Decision.Requests)
	}
	if tr.Outcome != records.OutcomeOK {
		t.Fatalf("outcome %s, want ended", tr.Outcome)
	}
}

// MAT-5: t.me public pages never follow a redirect, give up on huge or slow pages, keep the execution
// going, and do not cache the failure.
func TestMAT5_PublicPagesOnlyTme(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f := start(t, func(o *testutil.AppOptions) {
		o.TuneEnrich = func(eo *enrich.Options) {
			eo.Budget = enrich.Budget{Lookups: 12, Window: 10 * time.Second, PerLookup: 300 * time.Millisecond, Images: 10 * time.Second}
		}
	})
	f.TME.SetRedirect("/+Redir111")
	f.TME.SetHuge("/+Huge2222")
	f.TME.SetSlow("/+Slow3333", release)
	f.referencesBlueprint(t, true)

	text := "看 https://t.me/+Redir111 https://t.me/+Huge2222 https://t.me/+Slow3333"
	pages := []string{"https://t.me/+Redir111", "https://t.me/+Huge2222", "https://t.me/+Slow3333"}
	for n := 1; n <= 2; n++ {
		f.pushText(text)
		tr := f.record(t, n).Trace
		for _, p := range pages {
			if u := profileUse(t, tr, "public_page", p); u.Status != records.StatusFailed || u.Source != records.SourceFetched {
				t.Fatalf("message %d: %s %+v, want failed fetched", n, p, u)
			}
		}
		if st := decisionStep(t, tr); st.Status != records.StatusOK {
			t.Fatalf("message %d: decision step %s, want ok", n, st.Status)
		}
		if tr.Outcome != records.OutcomeOK {
			t.Fatalf("message %d: outcome %s, want ended", n, tr.Outcome)
		}
		for _, path := range []string{"/+Redir111", "/+Huge2222", "/+Slow3333"} {
			if got := f.TME.Requests(path); got != n {
				t.Fatalf("after message %d: %s requested %d times, want %d", n, path, got, n)
			}
		}
		if got := f.TME.Requests("/redirected"); got != 0 {
			t.Fatalf("redirect target requested %d times, want 0", got)
		}
	}
}
