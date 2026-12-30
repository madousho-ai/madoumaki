//go:build integration

package material

import (
	"net/http"
	"slices"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// MAT-7: an execution keeps its first 10 labels and reports the rest as dropped; the record list
// filters by any of several labels.
func TestMAT7_LabelsCapAndFilter(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.EnableBlueprint(t, f.owner, f.g.ID, "many", bp.Chain(bp.Message,
		bp.Condition(`src.message.text == "many"`),
		bp.AddLabels("l01", "l02", "l03", "l04", "l05", "l06").Ref("la"),
		bp.AddLabels("l07", "l08", "l09", "l10", "l11", "l12").Ref("lb"),
		bp.Record()))
	f.EnableBlueprint(t, f.owner, f.g.ID, "onlyb", bp.Chain(bp.Message, bp.Condition(`src.message.text == "b"`), bp.AddLabels("b"), bp.Record()))
	f.EnableBlueprint(t, f.owner, f.g.ID, "onlyc", bp.Chain(bp.Message, bp.Condition(`src.message.text == "c"`), bp.AddLabels("c"), bp.Record()))

	f.pushText("many")
	rec := f.record(t, 1)
	want := []string{"l01", "l02", "l03", "l04", "l05", "l06", "l07", "l08", "l09", "l10"}
	if !slices.Equal(rec.Labels, want) || !slices.Equal(rec.Trace.Labels, want) {
		t.Fatalf("record labels %v, trace labels %v, want %v", rec.Labels, rec.Trace.Labels, want)
	}
	lb := step(t, rec.Trace, "lb").Labels
	if lb == nil || !slices.Equal(lb.Added, []string{"l07", "l08", "l09", "l10"}) || !slices.Equal(lb.Dropped, []string{"l11", "l12"}) {
		t.Fatalf("second labels step %+v, want added l07-l10, dropped l11 l12", lb)
	}
	f.pushText("b")
	f.record(t, 2)
	f.pushText("c")
	f.record(t, 3)

	var page struct {
		Total int64 `json:"total"`
		Items []struct {
			Labels []string `json:"labels"`
		} `json:"items"`
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "records")+"?label=l01&label=b").MustStatus(t, http.StatusOK).JSON(t, &page)
	if page.Total != 2 || len(page.Items) != 2 || !slices.Equal(page.Items[0].Labels, []string{"b"}) || !slices.Equal(page.Items[1].Labels, want) {
		t.Fatalf("records with l01 or b: %+v, want the b record then the many record", page)
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "records")+"?label=l11").MustStatus(t, http.StatusOK).JSON(t, &page)
	if page.Total != 0 {
		t.Fatalf("records with the dropped label l11: %d, want 0", page.Total)
	}
}
