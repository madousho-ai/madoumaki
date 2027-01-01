//go:build integration

package examples_test

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"strconv"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

type markedRecord struct {
	Labels []string      `json:"labels"`
	Trace  records.Trace `json:"trace"`
}

type markspamSteps struct {
	// Order is the node IDs of markspam's record and delete steps in execution order.
	Order        []string
	RecordImages []string
	DeleteResult string
}

func markspamWalk(t *testing.T, tr records.Trace) markspamSteps {
	t.Helper()
	out := markspamSteps{Order: []string{}}
	records.Walk(tr, func(b records.FrameBlueprint, s records.Step) {
		if b.Key != "kmark001" {
			return
		}
		switch s.Kind {
		case nodes.KindRecordSink:
			out.Order = append(out.Order, s.NodeID)
			if s.Record != nil {
				out.RecordImages = s.Record.Images
			}
		case nodes.KindDeleteMessage:
			out.Order = append(out.Order, s.NodeID)
			if s.Action != nil {
				out.DeleteResult = s.Action.Result
			}
		}
	})
	return out
}

func photoPNG(t *testing.T) []byte {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 7)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// An admin's /spam in reply to a photo, in a group granted stored images: markspam's record node keeps the
// replied-to photo, with no decision node and images off, and only then is the message deleted.
func TestTheAntispamFactsExampleStoresTheMarkedPhotoBeforeDeletingIt(t *testing.T) {
	t.Parallel()
	f := start(t)
	f.Root(t).Put(t, "/api/root/grants", map[string]bool{
		"references": false, "public_pages": false, "images": false, "personal_channel": false, "image_storage": true,
	}).MustStatus(t, http.StatusOK)
	f.importAntispamFacts(t)
	src := photoPNG(t)
	f.TG.AddFile("p1", "p1-u", src)

	// The owner's photo, so the example does not judge it.
	photoID := int(900000 + msgSeq.Add(1))
	orig := models.Message{ID: photoID, From: &models.User{ID: ownerID, FirstName: "u10"}, Caption: "图",
		Photo: []models.PhotoSize{{FileID: "p1", FileUniqueID: "p1-u", Width: 300, Height: 200}}}
	f.TG.PushGroupMessage(f.Group.ChatID, orig)
	f.Settle(t)
	orig.Chat = models.Chat{ID: f.Group.ChatID, Type: models.ChatTypeSupergroup}
	f.TG.PushGroupMessage(f.Group.ChatID, models.Message{ID: int(900000 + msgSeq.Add(1)),
		From: &models.User{ID: adminID, FirstName: "u11"}, Text: "/spam", ReplyToMessage: &orig})
	rs := f.WaitRecords(t, f.Group.ID, 1, waitFor)
	f.Settle(t)
	testutil.Eq(t, "records", len(f.WaitRecords(t, f.Group.ID, 1, waitFor)), 1)

	rec := testutil.Do[markedRecord](t, f.Owner, http.MethodGet, f.path("records", strconv.FormatInt(rs[0].ID, 10)), nil, http.StatusOK)
	testutil.Eq(t, "labels", rec.Labels, []string{"spam", "manual_spam"})
	testutil.Eq(t, "trace subject", rec.Trace.Subject, "reply")
	w, h, n, key, media := 300, 200, int64(len(src)), "p1-u", 0
	testutil.Eq(t, "trace images", rec.Trace.Images, []records.ImageEntry{{ID: "i1", Kind: material.KindPhoto, Owner: records.ImageOwnerMessage,
		Media: &media, FileID: "p1", FileUniqueID: "p1-u", Width: &w, Height: &h, Bytes: &n, Key: &key, Status: "ok", Stored: true}})
	testutil.Eq(t, "markspam steps", markspamWalk(t, rec.Trace), markspamSteps{Order: []string{"rec", "del"}, RecordImages: []string{"i1"}, DeleteResult: "ok"})
	testutil.Eq(t, "photo left", f.TG.HasMessage(f.Group.ChatID, photoID), false)
	testutil.Eq(t, "p1 downloads", f.TG.Downloads("p1"), 1)
	testutil.Eq(t, "LLM requests", len(f.LLM.Requests()), 0)
	r := f.Owner.Get(t, f.path("images", "p1-u")).MustStatus(t, http.StatusOK)
	testutil.Eq(t, "stored image bytes", r.Body, src)
}
