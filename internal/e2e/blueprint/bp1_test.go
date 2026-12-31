//go:build integration

package blueprint_test

import (
	"reflect"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// BP-1 主链路：消息源 → Jev 决策（money）→ 记录。
func TestBP1_MainChain(t *testing.T) {
	t.Parallel()
	f := start(t, func(s *setup) { s.group.ChatID = -1001234567890 })
	commitID := bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, f.money().Name("金钱"), bp.Record().Name("记录"))).Commit

	msgID := f.say(user(memberID, "Dee"), "加我赚钱")
	f.WaitRecords(t, f.Group.ID, 1, waitFor)
	f.Settle(t)

	page := f.records(t)
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("records total %d items %d, want 1 and 1", page.Total, len(page.Items))
	}
	it := page.Items[0]
	link := "https://t.me/c/1234567890/" + itoa(msgID)
	if it.Event != "message" || it.Trigger != "auto" || it.Edited || it.CommitID != commitID {
		t.Fatalf("record item %+v", it)
	}
	if it.Summary.Excerpt != "加我赚钱" || it.Summary.Link == nil || *it.Summary.Link != link {
		t.Fatalf("summary excerpt %q link %v, want %q and %q", it.Summary.Excerpt, deref(it.Summary.Link), "加我赚钱", link)
	}
	wantAnswers := []records.AnswerSummary{{Node: "金钱", Question: "money", Answer: "yes", Probability: new(0.9)}}
	if !reflect.DeepEqual(it.Summary.Answers, wantAnswers) {
		t.Fatalf("summary answers %+v, want %+v", it.Summary.Answers, wantAnswers)
	}

	d := f.record(t, it.ID)
	if d.Trace.Commit == nil || *d.Trace.Commit != commitID || d.Trace.Main.Blueprint.Key != "main" {
		t.Fatalf("trace commit %v main blueprint key %q, want %d and main", deref(d.Trace.Commit), d.Trace.Main.Blueprint.Key, commitID)
	}
	if got, want := stepKinds(d.Trace), []string{"event_source", "decision", "record_sink"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("step kinds %v, want %v", got, want)
	}
	if got, want := stepStatuses(d.Trace), []string{"ok", "ok", "ok"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("step statuses %v, want %v", got, want)
	}

	var usage []store.UsageRecord
	if err := f.DB.Where("group_id = ?", f.Group.ID).Find(&usage).Error; err != nil {
		t.Fatal(err)
	}
	if len(usage) != 1 || usage[0].TaskRef == nil || *usage[0].TaskRef != d.Trace.Task || d.Trace.Task == "" {
		t.Fatalf("usage rows %+v, want one with task_ref %q", usage, d.Trace.Task)
	}
}
