//go:build integration

package material

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

// MAT-10: a dry run on an execution record sends the model the text and image of the original
// execution, from the image pool, even after the file is gone from Telegram.
func TestMAT10_DryRunReplaysRecord(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.allowImages(t)
	f.setGrants(t, grantSet{Images: true, ImageStorage: true})
	g := bp.ChainFrom(bp.MessageSource().Enrich(nodes.EnrichImages), f.decision(), bp.Record().Set("image_storage", "stored"))
	bp.CommitMain(t, f, f.g.ID, f.owner.TelegramID, g)
	f.TG.AddFile("p1", "p1-u", pngOf(t, 300, 200))
	m := photo("p1", 300, 200)
	m.Caption = "原样的说明文字"
	f.pushMessage(m)
	rec := f.record(t, 1)
	orig := fakellm.Images(f.lastDecisionBody(t), fakellm.ProtocolJev)
	if len(orig) != 1 {
		t.Fatalf("original execution sent %d images, want 1", len(orig))
	}
	f.TG.SetFileMode("p1", faketg.FileGone)
	getFiles := len(f.TG.Calls("getFile"))

	r := f.dryRun(t, f.owner, g, recordSample(rec.ID), nil)
	r.MustStatus(t, http.StatusOK)
	body := f.lastDecisionBody(t)
	if n := len(f.decisionBodies()); n != 2 {
		t.Fatalf("fakellm got %d decision requests, want 2", n)
	}
	sent := fakellm.Images(body, fakellm.ProtocolJev)
	if len(sent) != 1 || !bytes.Equal(sent[0].PNG, orig[0].PNG) {
		t.Fatalf("dry run sent %d images, or the image differs from the original", len(sent))
	}
	if !strings.Contains(string(body), "原样的说明文字") {
		t.Fatal("dry run prompt lacks the original caption")
	}
	if n := len(f.TG.Calls("getFile")); n != getFiles {
		t.Fatalf("getFile called %d more times during the dry run, want 0", n-getFiles)
	}
	if it := r.trace.Images; len(it) != 1 || it[0].Status != "ok" {
		t.Fatalf("dry run image entries %+v, want one ok", it)
	}
}
