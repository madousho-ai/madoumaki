//go:build integration

package material

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// rawRecordKeys is, for each main blueprint step, its record field exactly as the API sends it (absent → nil),
// by node ID; the trace is the "trace" field of body.
func rawRecordKeys(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var d struct {
		Trace struct {
			Main struct {
				Steps []map[string]any `json:"steps"`
			} `json:"main"`
		} `json:"trace"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	for _, s := range d.Trace.Main.Steps {
		if s["kind"] == "record_sink" {
			out[s["node_id"].(string)] = s["record"]
		}
	}
	return out
}

// execution.md §2.2、§7：StepRecord 的字段都是 omitempty。正式执行的记录步骤不带 record（主体为空时只有
// subject_missing）；试跑的记录步骤带 would_record:true、走到这一步时的图片存储，标签为空时没有 labels 键。
func TestRecordStepCarriesWouldRecordOnlyInADryRun(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	g := bp.Chain(bp.Message, bp.Record(), bp.AddLabels("广告"), bp.Record(), bp.Record().Input("subject", "evt.reply_message"))
	bp.CommitMain(t, f, f.g.ID, f.owner.TelegramID, g)

	f.pushText("没回复")
	rs := f.WaitRecords(t, f.g.ID, 1, waitFor)
	body := f.owner.Get(t, testutil.GroupPath(f.g.ID, "records", strconv.FormatInt(rs[0].ID, 10))).MustStatus(t, http.StatusOK).Body
	testutil.Eq(t, "record fields in an execution", rawRecordKeys(t, body), map[string]any{
		"r1": nil,
		"r2": nil,
		"r3": map[string]any{"subject_missing": true},
	})

	r := f.dryRun(t, f.owner, g, formMessage("没回复"), nil)
	r.MustStatus(t, http.StatusOK)
	testutil.Eq(t, "record fields in a dry run", rawRecordKeys(t, r.Body), map[string]any{
		"r1": map[string]any{"would_record": true, "image_storage": "metadata"},
		"r2": map[string]any{"would_record": true, "labels": []any{"广告"}, "image_storage": "metadata"},
		"r3": map[string]any{"would_record": true, "labels": []any{"广告"}, "image_storage": "metadata", "subject_missing": true},
	})
}

// US6 场景 2：图片存储按最后走过的那个记录节点定。两个记录节点设置不同，两种顺序各跑一次：执行记录的
// image_store 跟着后一个；试跑里每个记录步骤给的是走到它时的设置。
func TestImageStorageFollowsTheLastRecordNodeWalked(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name          string
		first, second string
		want          records.ImageStorage
	}{
		{"stored then metadata", "stored", "metadata", records.ImageStorage{Wanted: "metadata", Actual: "metadata"}},
		{"metadata then stored", "metadata", "stored", records.ImageStorage{Wanted: "stored", Actual: "stored"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := start(t, nil)
			f.setGrants(t, grantSet{ImageStorage: true})
			g := bp.Chain(bp.Message, bp.Record().Set("image_storage", c.first), bp.Record().Set("image_storage", c.second))
			bp.CommitMain(t, f, f.g.ID, f.owner.TelegramID, g)

			f.pushText("两个记录节点")
			got := f.record(t, 1).Trace.ImageStore
			if got == nil {
				t.Fatal("trace has no image_store")
			}
			testutil.Eq(t, "image store", *got, c.want)

			r := f.dryRun(t, f.owner, g, formMessage("两个记录节点"), nil)
			r.MustStatus(t, http.StatusOK)
			testutil.Eq(t, "dry run image store", *r.trace.ImageStore, c.want)
			testutil.Eq(t, "dry run record steps", rawRecordKeys(t, r.Body), map[string]any{
				"r1": map[string]any{"would_record": true, "image_storage": c.first},
				"r2": map[string]any{"would_record": true, "image_storage": c.second},
			})
		})
	}
}
