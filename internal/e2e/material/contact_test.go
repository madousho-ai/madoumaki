//go:build integration

package material

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

const contactJSON = `{"type":"contact","name":"Ann Lee","user_id":77,"phone_number":"+15550001"}`

// MAT-11: a contact card reaches the model as name, user ID and phone number without the vCard, and a
// contacts-redacted export replaces the phone number (f335e2b).
func TestMAT11_ContactCard(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.EnableBlueprint(t, f.owner, f.g.ID, "contact", bp.ChainFrom(bp.MessageSource().Set("sender_profile", false), f.decision(), bp.Record()))
	f.pushMessage(models.Message{Contact: &models.Contact{
		PhoneNumber: "+15550001", FirstName: "Ann", LastName: "Lee", UserID: 77,
		VCard: "BEGIN:VCARD\nVERSION:3.0\nFN:Ann Lee\nTEL:+15550001\nNOTE:secret-vcard-note\nEND:VCARD",
	}})
	f.record(t, 1)
	body := string(f.lastDecisionBody(t))
	if !strings.Contains(body, contactJSON) {
		t.Fatalf("LLM request lacks %s: %s", contactJSON, body)
	}
	for _, s := range []string{"VCARD", "secret-vcard-note"} {
		if strings.Contains(body, s) {
			t.Fatalf("LLM request carries the vCard (%q): %s", s, body)
		}
	}

	root := f.Root(t)
	root.Put(t, "/api/root/record-export-settings", map[string]any{
		"window_start": "04:00", "window_end": "04:00", "concurrency": 1, "batch_gap_minutes": 0,
		"limit_count": -1, "limit_period": "day", "ttl_days": 7, "max_bytes": 104857600,
	}).MustStatus(t, http.StatusOK)
	id := f.owner.Post(t, testutil.GroupPath(f.g.ID, "record-exports"), map[string]any{
		"limit": map[string]any{"mode": "all"}, "redaction": []string{"contacts"},
	}).MustStatus(t, http.StatusCreated).ID(t)
	if err := f.RecordExports.RunBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	var page struct {
		Items []struct {
			ID     int64  `json:"id"`
			Status string `json:"status"`
		} `json:"items"`
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "record-exports")).MustStatus(t, http.StatusOK).JSON(t, &page)
	if len(page.Items) != 1 || page.Items[0].ID != id || page.Items[0].Status != "ready" {
		t.Fatalf("exports %+v, want export %d ready", page.Items, id)
	}
	zr := f.owner.Get(t, testutil.GroupPath(f.g.ID, "record-exports", itoa(id), "download")).MustStatus(t, http.StatusOK)
	all := unzipAll(t, zr.Body)
	lines, ok := all["records.jsonl"]
	if !ok {
		t.Fatalf("no records.jsonl in the export, files %v", keys(all))
	}
	if !strings.Contains(lines, `"phone_number":"phone_1"`) {
		t.Fatalf("records.jsonl lacks the redacted phone number: %s", lines)
	}
	for name, content := range all {
		if strings.Contains(content, "+15550001") || strings.Contains(content, "15550001") {
			t.Fatalf("%s still carries the phone number", name)
		}
	}
}

func unzipAll(t *testing.T, b []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	out := map[string]string{}
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}
		c, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[zf.Name] = string(c)
	}
	return out
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
