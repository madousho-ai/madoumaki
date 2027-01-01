//go:build integration

package images

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// recordOnly is a message event source with nothing enriched, straight into record nodes: no decision
// node and no image switch.
func recordOnly(recs ...bp.Node) blueprint.Graph {
	return bp.ChainFrom(bp.MessageSource(), recs...)
}

func storedRecord(subject string) bp.Node {
	return bp.Record().Set("image_storage", "stored").Input("subject", subject)
}

// storedP1 is the trace's only image entry for the 300×200 photo p1 whose file is src.
func storedP1(src []byte) []records.ImageEntry {
	w, h, n, key, media := 300, 200, int64(len(src)), "p1-u", 0
	return []records.ImageEntry{{ID: "i1", Kind: material.KindPhoto, Owner: records.ImageOwnerMessage, Media: &media,
		FileID: "p1", FileUniqueID: "p1-u", Width: &w, Height: &h, Bytes: &n, Key: &key, Status: "ok", Stored: true}}
}

var storedActual = &records.ImageStorage{Wanted: "stored", Actual: "stored"}

// IMG-10: a stored record node whose subject is the replied-to message downloads that message's photo
// itself, with no decision node and no image switch; the entry is stored, the record step lists it, and a
// dry run lists it too without downloading again.
func TestIMG10_StoredRecordDownloadsRepliedPhoto(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.groupWith(t, groupOpts{owner: 501, stored: true}, recordOnly(storedRecord("evt.reply_message")))
	src := pngOf(t, 300, 200)
	e.TG.AddFile("p1", "p1-u", src)
	d := e.send(t, a, replyToPhoto(a), 1)

	testutil.Eq(t, "trace subject", d.Trace.Subject, "reply")
	testutil.Eq(t, "image store", d.Trace.ImageStore, storedActual)
	testutil.Eq(t, "trace images", d.Trace.Images, storedP1(src))
	testutil.Eq(t, "record steps", recordSteps(t, d.body), map[string]any{"r1": map[string]any{"images": []any{"i1"}}})
	testutil.Eq(t, "p1 downloads", e.TG.Downloads("p1"), 1)
	testutil.Eq(t, "rows", e.rows(t), rows{images: 1, strong: 1})
	testutil.Eq(t, "LLM requests", len(e.llm.Requests()), 0)
	wantImage(t, a.owner, a, "p1-u", src)

	testutil.Eq(t, "dry run record steps", recordSteps(t, e.dryRunBody(t, a, d.ID)),
		map[string]any{"r1": map[string]any{"would_record": true, "image_storage": "stored", "images": []any{"i1"}}})
	testutil.Eq(t, "p1 downloads after the dry run", e.TG.Downloads("p1"), 1)
}

// IMG-11: with the subject unfilled the record is about the event's message, whose photo the record node
// downloads; the sender's avatar is not downloaded.
func TestIMG11_StoredRecordDownloadsEventPhotoNotAvatar(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.groupWith(t, groupOpts{owner: 501, stored: true}, recordOnly(storedRecord("")))
	src := pngOf(t, 300, 200)
	e.TG.AddFile("p1", "p1-u", src)
	e.TG.SetUserAvatar(memberID, "av", "av-u")
	e.TG.AddFile("av", "av-u", pngOf(t, 160, 160))
	d := e.send(t, a, photo("p1", 300, 200), 1)

	testutil.Eq(t, "trace subject", d.Trace.Subject, "")
	testutil.Eq(t, "trace images", d.Trace.Images, storedP1(src))
	testutil.Eq(t, "record steps", recordSteps(t, d.body), map[string]any{"r1": map[string]any{"images": []any{"i1"}}})
	testutil.Eq(t, "p1 downloads", e.TG.Downloads("p1"), 1)
	testutil.Eq(t, "avatar downloads", e.TG.Downloads("av"), 0)
	testutil.Eq(t, "rows", e.rows(t), rows{images: 1, strong: 1})
	wantImage(t, a.owner, a, "p1-u", src)
}

// IMG-12: a record node set to metadata downloads nothing.
func TestIMG12_MetadataRecordDownloadsNothing(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.groupWith(t, groupOpts{owner: 501, stored: true}, recordOnly(bp.Record().Set("image_storage", "metadata")))
	e.TG.AddFile("p1", "p1-u", pngOf(t, 300, 200))
	d := e.send(t, a, photo("p1", 300, 200), 1)

	testutil.Eq(t, "image store", d.Trace.ImageStore, &records.ImageStorage{Wanted: "metadata", Actual: "metadata"})
	testutil.Eq(t, "trace images", len(d.Trace.Images), 0)
	testutil.Eq(t, "record steps", recordSteps(t, d.body), map[string]any{"r1": nil})
	testutil.Eq(t, "p1 downloads", e.TG.Downloads("p1"), 0)
	testutil.Eq(t, "rows", e.rows(t), rows{})
	wantNoImage(t, a.owner, a, "p1-u")
}

// IMG-13: a stored record node in a group whose image storage grant was taken away after the commit is
// downgraded and downloads nothing.
func TestIMG13_DowngradedRecordDownloadsNothing(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.groupWith(t, groupOpts{owner: 501, stored: true}, recordOnly(storedRecord("")))
	e.denyStorage(t, a.ID)
	e.TG.AddFile("p1", "p1-u", pngOf(t, 300, 200))
	d := e.send(t, a, photo("p1", 300, 200), 1)

	testutil.Eq(t, "image store", d.Trace.ImageStore, &records.ImageStorage{Wanted: "stored", Actual: "metadata", Downgraded: true})
	testutil.Eq(t, "trace images", len(d.Trace.Images), 0)
	testutil.Eq(t, "record steps", recordSteps(t, d.body), map[string]any{"r1": nil})
	testutil.Eq(t, "p1 downloads", e.TG.Downloads("p1"), 0)
	testutil.Eq(t, "rows", e.rows(t), rows{})
	wantNoImage(t, a.owner, a, "p1-u")
}

// IMG-14: a photo a decision already sent the model is not downloaded again by the stored record node
// after it: one entry, referenced by the decision's sent images and by the record step.
func TestIMG14_RecordReusesTheDecisionsEntry(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.group(t, groupOpts{owner: 501, stored: true})
	src := pngOf(t, 300, 200)
	e.TG.AddFile("p1", "p1-u", src)
	d := e.send(t, a, photo("p1", 300, 200), 1)

	sent := e.sentImages(t)
	testutil.Eq(t, "images sent to the model", len(sent), 1)
	testutil.Eq(t, "trace images", d.Trace.Images, storedP1(src))
	testutil.Eq(t, "decision images", decisionStep(t, d.Trace).Images, &records.DecisionImages{Sent: []records.SentImage{{Ref: sent[0].Ref, Image: "i1"}}})
	testutil.Eq(t, "record steps", recordSteps(t, d.body), map[string]any{"r1": map[string]any{"images": []any{"i1"}}})
	testutil.Eq(t, "p1 downloads", e.TG.Downloads("p1"), 1)
	testutil.Eq(t, "rows", e.rows(t), rows{images: 1, strong: 1})
}

// IMG-15: a record node whose subject evt.reply_message reads nil keeps the earlier subject, the event's
// message, and downloads that message's photo.
func TestIMG15_MissingSubjectKeepsTheEventsPhoto(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.groupWith(t, groupOpts{owner: 501, stored: true}, recordOnly(storedRecord("evt.reply_message")))
	src := pngOf(t, 300, 200)
	e.TG.AddFile("p1", "p1-u", src)
	d := e.send(t, a, photo("p1", 300, 200), 1)

	testutil.Eq(t, "trace subject", d.Trace.Subject, "")
	testutil.Eq(t, "trace images", d.Trace.Images, storedP1(src))
	testutil.Eq(t, "record steps", recordSteps(t, d.body), map[string]any{"r1": map[string]any{"subject_missing": true, "images": []any{"i1"}}})
	testutil.Eq(t, "p1 downloads", e.TG.Downloads("p1"), 1)
}

// IMG-16: a second stored record node with its subject unfilled keeps the first one's subject, the
// replied-to message, and reuses the entry the first one made.
func TestIMG16_UnfilledSubjectKeepsTheEarlierRecordsSubject(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.groupWith(t, groupOpts{owner: 501, stored: true}, recordOnly(storedRecord("evt.reply_message"), storedRecord("")))
	src := pngOf(t, 300, 200)
	e.TG.AddFile("p1", "p1-u", src)
	d := e.send(t, a, replyToPhoto(a), 1)

	testutil.Eq(t, "trace subject", d.Trace.Subject, "reply")
	testutil.Eq(t, "trace images", d.Trace.Images, storedP1(src))
	testutil.Eq(t, "record steps", recordSteps(t, d.body), map[string]any{
		"r1": map[string]any{"images": []any{"i1"}},
		"r2": map[string]any{"images": []any{"i1"}},
	})
	testutil.Eq(t, "p1 downloads", e.TG.Downloads("p1"), 1)
}

func gifOf(t *testing.T) []byte {
	t.Helper()
	pal := color.Palette{color.Black, color.White}
	anim := &gif.GIF{}
	for _, c := range []uint8{0, 1} {
		m := image.NewPaletted(image.Rect(0, 0, 40, 30), pal)
		for i := range m.Pix {
			m.Pix[i] = c
		}
		anim.Image = append(anim.Image, m)
		anim.Delay = append(anim.Delay, 10)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, anim); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

type entryView struct {
	ID, Kind, Owner string
	Media           int
	Key             string
	Status          string
	Stored          bool
}

// IMG-17: a GIF gives the stored record node two images from one media, its first and last frames, in
// that order, from one download.
func TestIMG17_StoredRecordKeepsBothGIFFrames(t *testing.T) {
	t.Parallel()
	e := start(t)
	a := e.groupWith(t, groupOpts{owner: 501, stored: true}, recordOnly(storedRecord("")))
	src := gifOf(t)
	e.TG.AddFile("g1", "g1-u", src)
	d := e.send(t, a, models.Message{Caption: "动图", Document: &models.Document{FileID: "g1", FileUniqueID: "g1-u", MimeType: "image/gif", FileSize: int64(len(src))}}, 1)

	got := []entryView{}
	for _, it := range d.Trace.Images {
		v := entryView{ID: it.ID, Kind: it.Kind, Owner: it.Owner, Status: it.Status, Stored: it.Stored, Media: -1}
		if it.Media != nil {
			v.Media = *it.Media
		}
		if it.Key != nil {
			v.Key = *it.Key
		}
		got = append(got, v)
	}
	testutil.Eq(t, "trace images", got, []entryView{
		{ID: "i1", Kind: material.KindGIFFirst, Owner: records.ImageOwnerMessage, Media: 0, Key: "g1-u-first", Status: "ok", Stored: true},
		{ID: "i2", Kind: material.KindGIFLast, Owner: records.ImageOwnerMessage, Media: 0, Key: "g1-u-last", Status: "ok", Stored: true},
	})
	testutil.Eq(t, "record steps", recordSteps(t, d.body), map[string]any{"r1": map[string]any{"images": []any{"i1", "i2"}}})
	testutil.Eq(t, "g1 downloads", e.TG.Downloads("g1"), 1)
}
