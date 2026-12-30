//go:build integration

package export_test

import (
	"net/http"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

func chainRecord() blueprint.Graph { return bp.Chain(bp.Message, bp.Record()) }

// adLabeller records every message, labelling those that contain 广告. A graph has at most one record
// node, so the two branches are two blueprints with complementary conditions.
func (e *env) adLabeller(t *testing.T) {
	t.Helper()
	e.EnableBlueprint(t, e.Owner, e.G.ID, "ads", bp.Chain(bp.Message,
		bp.Condition(`src.message.text contains "广告"`), bp.AddLabels("广告"), bp.Record()))
	e.EnableBlueprint(t, e.Owner, e.G.ID, "rest", bp.Chain(bp.Message,
		bp.Condition(`not (src.message.text contains "广告")`), bp.Record()))
}

// EXP-1: filter by label plus newest-n; matched stores the count to export (§16, decided).
func TestEXP1_SubmitPackNewestLabelled(t *testing.T) {
	t.Parallel()
	e := start(t, testutil.AppOptions{}, testutil.GroupOptions{Members: []int64{20}})
	e.setSettings(t, settings{})
	e.adLabeller(t)
	texts := []string{"普通 1", "广告 2", "普通 3", "广告 4", "普通 5", "广告 6", "普通 7", "广告 8", "普通 9", "普通 10"}
	for i, s := range texts {
		e.send(t, 20, s, i+1)
	}
	ids := e.recordIDs(t)

	var created exportItem
	e.submit(t, e.Owner, map[string]any{
		"filter": map[string]any{"labels": []string{"广告"}},
		"limit":  map[string]any{"mode": "newest", "n": 3},
	}).MustStatus(t, http.StatusCreated).JSON(t, &created)
	if created.Status != "queued" || created.Matched != 3 || created.Records != nil {
		t.Fatalf("submitted export = %+v, want queued, matched 3, records null", created)
	}

	e.send(t, 20, "广告 11", 11)
	e.runBatch(t)

	got := e.item(t, e.Owner, created.ID)
	if got.Status != "ready" || got.Records == nil || *got.Records != 3 || got.Matched != 3 {
		t.Fatalf("after RunBatch export = %+v, want ready with 3 records, matched 3", got)
	}
	p, _ := e.download(t, e.Owner, created.ID)
	if names := p.names(); len(names) != 2 || names[0] != "manifest.json" || names[1] != "records.jsonl" {
		t.Fatalf("package files = %v, want [manifest.json records.jsonl]", names)
	}
	want := []int64{ids["广告 4"], ids["广告 6"], ids["广告 8"]}
	if gotIDs := p.ids(); len(gotIDs) != 3 || gotIDs[0] != want[0] || gotIDs[1] != want[1] || gotIDs[2] != want[2] {
		t.Fatalf("package record ids = %v, want %v (广告 4, 6, 8 in id order)", gotIDs, want)
	}
	if want[0] >= want[1] || want[1] >= want[2] {
		t.Fatalf("records were not written in message order: %v", want)
	}
	for i, text := range []string{"广告 4", "广告 6", "广告 8"} {
		if got := path(t, p.lines[i], "trace", "snapshot", "message", "text"); got != text {
			t.Errorf("line %d text = %v, want %q", i, got, text)
		}
		if got := path(t, p.lines[i], "labels"); len(got.([]any)) != 1 || got.([]any)[0] != "广告" {
			t.Errorf("line %d labels = %v, want [广告]", i, got)
		}
	}
	if got := path(t, p.manifest, "records"); got != float64(3) {
		t.Errorf("manifest records = %v, want 3", got)
	}
	if got := path(t, p.manifest, "limit"); got.(map[string]any)["mode"] != "newest" || got.(map[string]any)["n"] != float64(3) {
		t.Errorf("manifest limit = %v, want newest 3", got)
	}
	if got := path(t, p.manifest, "format"); got != "madoumaki.record-export" {
		t.Errorf("manifest format = %v", got)
	}
}
