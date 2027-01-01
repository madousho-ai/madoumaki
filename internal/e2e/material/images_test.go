//go:build integration

package material

import (
	"testing"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

func (f *fixture) imagesBlueprint(t *testing.T) {
	t.Helper()
	f.setGrants(t, grantSet{Images: true})
	bp.CommitMain(t, f, f.g.ID, f.owner.TelegramID, bp.ChainFrom(bp.MessageSource().Enrich(nodes.EnrichImages), f.decision(), bp.Record()))
}

// MAT-6: a photo reaches the model scaled to 512px on its long side; an LLM upstream that does not
// allow images gets none and the execution still succeeds.
func TestMAT6_Images(t *testing.T) {
	t.Parallel()
	t.Run("scaled", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		f.allowImages(t)
		f.imagesBlueprint(t)
		f.TG.AddFile("big", "big-u", pngOf(t, 1000, 600))
		f.pushMessage(photo("big", 1000, 600))
		tr := f.record(t, 1).Trace
		sent := fakellm.Images(f.lastDecisionBody(t), fakellm.ProtocolJev)
		if len(sent) != 1 {
			t.Fatalf("fakellm got %d images, want 1", len(sent))
		}
		if w, h := pngSize(t, sent[0].PNG); w != 512 || h != 307 {
			t.Fatalf("image sent at %dx%d, want 512x307", w, h)
		}
		im := decisionStep(t, tr).Decision.Images
		if im == nil || len(im.Sent) != 1 || im.Sent[0].Ref != sent[0].Ref || im.Sent[0].Image != "i1" || im.Reason != "" {
			t.Fatalf("decision images %+v, want one sent as %s for i1", im, sent[0].Ref)
		}
		if n := f.TG.Downloads("big"); n != 1 {
			t.Fatalf("downloaded %d times, want 1", n)
		}
	})
	t.Run("upstream_disallows", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		f.imagesBlueprint(t)
		f.TG.AddFile("big", "big-u", pngOf(t, 1000, 600))
		f.pushMessage(photo("big", 1000, 600))
		tr := f.record(t, 1).Trace
		if sent := fakellm.Images(f.lastDecisionBody(t), fakellm.ProtocolJev); len(sent) != 0 {
			t.Fatalf("fakellm got %d images, want 0", len(sent))
		}
		st := decisionStep(t, tr)
		if st.Status != records.StatusOK || st.Decision.Images == nil || st.Decision.Images.Reason != "llm_upstream_disallows_images" || len(st.Decision.Images.Sent) != 0 {
			t.Fatalf("decision step %s images %+v, want ok with reason llm_upstream_disallows_images", st.Status, st.Decision.Images)
		}
		if tr.Outcome != records.OutcomeOK {
			t.Fatalf("outcome %s, want ended", tr.Outcome)
		}
		if n := f.TG.Downloads("big"); n != 0 {
			t.Fatalf("downloaded %d times, want 0", n)
		}
	})
}
