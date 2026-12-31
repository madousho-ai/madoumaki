//go:build integration

package material

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

const (
	spamChat    = int64(-1009000000001)
	spamTitle   = "刷单频道"
	spamDesc    = "日入五千 进群了解"
	spamProfile = `"profile":{"kind":"channel","name":"刷单频道","description":"日入五千 进群了解"}`
)

// MAT-1: every grant starts off; a revoked grant stops the lookups on the very next execution.
func TestMAT1_GrantsOffByDefaultAndRevokeTakesEffect(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.channel(spamChat, "spam_ch", spamTitle, spamDesc)

	var defaults grantSet
	f.Root(t).Get(t, "/api/root/grants").MustStatus(t, http.StatusOK).JSON(t, &defaults)
	if defaults != (grantSet{}) {
		t.Fatalf("grants on a new instance %+v, want all false", defaults)
	}
	f.owner.Get(t, "/api/root/grants").MustStatus(t, http.StatusNotFound)
	f.owner.Put(t, "/api/root/grants", grantSet{References: true}).MustStatus(t, http.StatusNotFound)
	f.owner.Get(t, "/api/root/groups/"+itoa(f.g.ID)+"/grants").MustStatus(t, http.StatusNotFound)
	f.Root(t).Get(t, "/api/root/grants").MustStatus(t, http.StatusOK).JSON(t, &defaults)
	if defaults != (grantSet{}) {
		t.Fatalf("owner changed the grants to %+v", defaults)
	}

	// Saving turns off switches the group is not granted, so the blueprint is saved while granted and
	// the grant revoked afterwards: what is checked is the grant at execution time.
	f.setGrants(t, grantSet{References: true})
	bp.CommitMain(t, f, f.g.ID, f.owner.TelegramID, bp.ChainFrom(bp.MessageSource().Enrich(nodes.EnrichReferences), f.decision(), bp.Record()))
	f.setGrants(t, grantSet{})

	f.pushText("找我 @spam_ch")
	tr := f.record(t, 1).Trace
	if tr.Main.Enrich == nil || tr.Main.Enrich.References != records.EnrichmentNotGranted {
		t.Fatalf("enrichment %+v, want references not_granted", tr.Main.Enrich)
	}
	if n := f.usernameLookups("spam_ch"); n != 0 {
		t.Fatalf("getChat @spam_ch %d times without the grant, want 0", n)
	}
	if bytes.Contains(f.lastDecisionBody(t), []byte(spamTitle)) {
		t.Fatal("channel title in the prompt without the grant")
	}

	f.setGrants(t, grantSet{References: true})
	f.pushText("找我 @spam_ch")
	tr = f.record(t, 2).Trace
	if tr.Main.Enrich == nil || tr.Main.Enrich.References != records.EnrichmentOn {
		t.Fatalf("enrichment %+v, want references on", tr.Main.Enrich)
	}
	if n := f.usernameLookups("spam_ch"); n != 1 {
		t.Fatalf("getChat @spam_ch %d times, want 1", n)
	}
	if mat := string(decisionStep(t, tr).Decision.Material); !strings.Contains(mat, spamProfile) {
		t.Fatalf("material %s lacks %s", mat, spamProfile)
	}
	if !bytes.Contains(f.lastDecisionBody(t), []byte(spamTitle)) {
		t.Fatalf("prompt lacks the channel title %q", spamTitle)
	}

	f.setGrants(t, grantSet{})
	f.pushText("找我 @spam_ch")
	tr = f.record(t, 3).Trace
	if tr.Main.Enrich == nil || tr.Main.Enrich.References != records.EnrichmentNotGranted {
		t.Fatalf("enrichment after revoking %+v, want references not_granted", tr.Main.Enrich)
	}
	if n := f.usernameLookups("spam_ch"); n != 1 {
		t.Fatalf("getChat @spam_ch %d times after revoking, want still 1", n)
	}
	if bytes.Contains(f.lastDecisionBody(t), []byte(spamTitle)) {
		t.Fatal("channel title in the prompt after revoking")
	}
}
