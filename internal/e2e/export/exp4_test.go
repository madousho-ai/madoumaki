//go:build integration

package export_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strconv"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 90, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// EXP-4: with all six redaction options the same person is user_1 with ID 1 on every line, and no
// real name, ID, bio or file_id is left; stored images are numbered.
func TestEXP4_FullRedaction(t *testing.T) {
	t.Parallel()
	llm := fakellm.New(t)
	e := start(t, testutil.AppOptions{LLM: llm}, testutil.GroupOptions{Owner: ownerID, Members: []int64{senderID}})
	e.setSettings(t, settings{})
	root := e.Root(t)
	root.Put(t, "/api/root/grants", map[string]any{"references": false, "public_pages": false, "images": true,
		"personal_channel": false, "image_storage": true}).MustStatus(t, http.StatusOK)
	upID, presetID := e.PlatformUpstream(t, "up", fakellm.ProtocolJev, llm.JevURL(), fakellm.Key, "jev-latest")
	root.Patch(t, "/api/root/llm-upstreams/"+strconv.FormatInt(upID, 10), map[string]any{"allow_images": true}).MustStatus(t, http.StatusOK)
	bp.CommitMain(t, e, e.G.ID, e.Owner.TelegramID, bp.ChainFrom(bp.MessageSource().Enrich(nodes.EnrichImages),
		bp.Decision(bp.Platform(upID, presetID), bp.YesNo("spam", "垃圾?")),
		bp.Record().Set("image_storage", "stored")))

	e.TG.SetUserBio(senderID, "简介秘密Bq7")
	e.TG.AddFile("photo-fid-Kx3", "photoUidKx3", pngOf(t, 40, 30))
	from := &models.User{ID: senderID, FirstName: "Zelda", LastName: "Qorv", Username: "zeldaqorv"}
	e.TG.PushGroupMessage(e.G.ChatID, models.Message{From: from, Caption: "看图",
		Photo: []models.PhotoSize{{FileID: "photo-fid-Kx3", FileUniqueID: "photoUidKx3", Width: 40, Height: 30, FileSize: 100}}})
	e.WaitRecords(t, e.G.ID, 1, recordWait)
	e.TG.PushGroupMessage(e.G.ChatID, models.Message{From: from, Text: "第二条"})
	e.WaitRecords(t, e.G.ID, 2, recordWait)

	// The records hold every value, so their absence below is redaction removing them.
	plain := e.submitAndPack(t, map[string]any{"with_images": true})
	mustContain(t, "unredacted package", plain.all(), "Zelda Qorv", "zeldaqorv", "7000000789", "简介秘密Bq7", "photo-fid-Kx3", "images/photoUidKx3.png")

	p := e.submitAndPack(t, map[string]any{"with_images": true,
		"redaction": []string{"group", "user_ids", "names", "profiles", "contacts", "links"}})
	if len(p.lines) != 2 {
		t.Fatalf("package has %d lines, want 2", len(p.lines))
	}
	mustNotContain(t, "redacted package", p.all(), "Zelda", "Qorv", "zeldaqorv", "7000000789", "简介秘密Bq7", "photo-fid-Kx3", "photoUidKx3")
	for i, l := range p.lines {
		from := path(t, l, "trace", "snapshot", "message", "from").(map[string]any)
		if from["id"] != float64(1) || from["name"] != "user_1" || from["username"] != "user_1" {
			t.Errorf("line %d sender = %v, want id 1, name and username user_1", i, from)
		}
	}
	if names := p.names(); len(names) != 3 || names[0] != "images/000001.png" {
		t.Fatalf("package files = %v, want images/000001.png, manifest.json, records.jsonl", names)
	}
	if got := path(t, p.lines[0], "images"); len(got.([]any)) != 1 || got.([]any)[0] != "images/000001.png" {
		t.Errorf("first line images = %v, want [images/000001.png]", got)
	}
	if !bytes.Equal(p.files["images/000001.png"], plain.files["images/photoUidKx3.png"]) {
		t.Error("the redacted image file differs from the unredacted one")
	}
	if got := path(t, p.manifest, "ids_are_dataset_local"); got != true {
		t.Errorf("manifest ids_are_dataset_local = %v, want true", got)
	}
}

func (e *env) submitAndPack(t *testing.T, body map[string]any) pack {
	t.Helper()
	var ex exportItem
	e.submit(t, e.Owner, body).MustStatus(t, http.StatusCreated).JSON(t, &ex)
	e.runBatch(t)
	p, _ := e.download(t, e.Owner, ex.ID)
	return p
}
