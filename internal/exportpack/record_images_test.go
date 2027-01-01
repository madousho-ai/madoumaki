package exportpack

import (
	"testing"

	"github.com/madousho-ai/madoumaki/internal/records"
)

func TestExportLineKeepsTheImagesOfARecordStep(t *testing.T) {
	r1 := step("r1", "record_sink")
	r1.Record = &records.StepRecord{Images: []string{"img_1"}}
	tr := records.Trace{V: 4, Task: "t", GroupID: 12, Commit: new(int64(42)), Event: "message", Snapshot: aliceSnapshot(),
		Images: []records.ImageEntry{{ID: "img_1", Kind: "photo", Owner: "message", Media: new(0), FileID: "AgACfile", FileUniqueID: "AQADuniq",
			Width: new(100), Height: new(80), Bytes: new(int64(2048)), Key: new("AQADuniq"), Status: "ok", Stored: true}},
		Main: records.Frame{Blueprint: records.FrameBlueprint{ID: 7, Key: "main", Name: "主", Version: 3}, Steps: []records.Step{r1}}}

	got := mainFrameJSON(t, exportTrace(t, noGraphs(t), []string{"profiles"}, tr))

	want := `{"blueprint":{"id":7,"key":"main","name":"主","version":3},"steps":[` +
		`{"node_id":"r1","kind":"record_sink","name":"r1","started_at":"0001-01-01T00:00:00Z","duration_ms":0,"status":"ok","port":null,"record":{"images":["img_1"]}}]}`
	if got != want {
		t.Fatalf("trace.main differs\n got: %s\nwant: %s", got, want)
	}
}
