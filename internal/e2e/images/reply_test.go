//go:build integration

package images

import (
	"reflect"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/records"
)

const replierID = int64(43)

func replyToPhoto(g *grp) models.Message {
	orig := photo("p1", 300, 200)
	orig.ID = 7001
	orig.From = &models.User{ID: replierID, FirstName: "Ann"}
	orig.Chat = models.Chat{ID: g.ChatID, Type: models.ChatTypeSupergroup}
	return models.Message{Text: "看这个", ReplyToMessage: &orig}
}

func decisionStep(t *testing.T, tr records.Trace) *records.DecisionStep {
	t.Helper()
	var out []*records.DecisionStep
	records.Walk(tr, func(_ records.FrameBlueprint, s records.Step) {
		if s.Kind == "decision" {
			out = append(out, s.Decision)
		}
	})
	if len(out) != 1 || out[0] == nil {
		t.Fatalf("trace has %d decision steps, want 1 with decision output", len(out))
	}
	return out[0]
}

// IMG-8: a decision whose material is evt.reply_message sends the model the replied-to message's photo,
// and a stored record keeps it as a message image referenced by the decision.
func TestIMG8_ReplyMessageMaterialSendsRepliedPhoto(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.group(t, groupOpts{owner: 501, stored: true, material: "evt.reply_message"})
	src := pngOf(t, 300, 200)
	e.TG.AddFile("p1", "p1-u", src)
	tr := e.send(t, a, replyToPhoto(a), 1).Trace

	sent := e.sentImages(t)
	if len(sent) != 1 {
		t.Fatalf("fakellm got %d images, want the replied-to photo only", len(sent))
	}
	if !reflect.DeepEqual(sent[0].PNG, src) {
		t.Fatalf("fakellm got %d bytes, want the replied-to photo's %d bytes", len(sent[0].PNG), len(src))
	}

	w, h, n, key, media := 300, 200, int64(len(src)), "p1-u", 0
	want := []records.ImageEntry{{ID: "i1", Kind: material.KindPhoto, Owner: records.ImageOwnerMessage, Media: &media,
		FileID: "p1", FileUniqueID: "p1-u", Width: &w, Height: &h, Bytes: &n, Key: &key, Status: "ok", Stored: true}}
	if !reflect.DeepEqual(tr.Images, want) {
		t.Fatalf("trace images %+v, want %+v", tr.Images, want)
	}

	d := decisionStep(t, tr)
	wantSent := &records.DecisionImages{Sent: []records.SentImage{{Ref: sent[0].Ref, Image: "i1"}}}
	if !reflect.DeepEqual(d.Images, wantSent) {
		t.Fatalf("decision images %+v, want %+v", d.Images, wantSent)
	}
	if n := e.TG.Downloads("p1"); n != 1 {
		t.Fatalf("p1 downloaded %d times, want 1", n)
	}
	wantImage(t, a.owner, a, "p1-u", src)
}

// IMG-9: with the event's own message as material, the reply block carries no image of the replied-to
// message.
func TestIMG9_ReplyBlockSendsNoRepliedPhoto(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.group(t, groupOpts{owner: 501, stored: true,
		blocks: []string{material.BlockMessage, material.BlockSender, material.BlockReply}})
	e.TG.AddFile("p1", "p1-u", pngOf(t, 300, 200))
	tr := e.send(t, a, replyToPhoto(a), 1).Trace

	if sent := e.sentImages(t); len(sent) != 0 {
		t.Fatalf("fakellm got %d images, want none", len(sent))
	}
	if len(tr.Images) != 0 {
		t.Fatalf("trace images %+v, want none", tr.Images)
	}
	d := decisionStep(t, tr)
	if want := (&records.DecisionImages{Sent: []records.SentImage{}}); !reflect.DeepEqual(d.Images, want) {
		t.Fatalf("decision images %+v, want %+v", d.Images, want)
	}
	if n := e.TG.Downloads("p1"); n != 0 {
		t.Fatalf("p1 downloaded %d times, want 0", n)
	}
	wantNoImage(t, a.owner, a, "p1-u")
}
