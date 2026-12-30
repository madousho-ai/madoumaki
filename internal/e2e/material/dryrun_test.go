//go:build integration

package material

import (
	"bytes"
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

func (f *fixture) emptyBlueprint(t *testing.T, c *testutil.Client, event string) int64 {
	t.Helper()
	return c.Post(t, testutil.GroupPath(f.g.ID, "blueprints"), map[string]any{"name": "dry" + event, "event": event}).
		MustStatus(t, http.StatusCreated).ID(t)
}

// MAT-8: a dry run calls the LLM upstream for real and only plans the rest: no Telegram action, no
// record, temporary execution log, action log, group KV write or pool image; one usage row from dry_run.
func TestMAT8_DryRunHasNoSideEffects(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	id := f.emptyBlueprint(t, f.owner, "message")
	g := bp.Chain(bp.Message,
		f.decision(),
		bp.Condition("d1.spam.prob >= 0.5"),
		bp.Delete().Ref("del"),
		bp.Ban().Ref("ban"),
		bp.DMAdmins(nodes.DMToAdmins, "看看").Ref("dm"),
		bp.KVWrite("incr", "warn:1").Ref("kvdb1"),
		bp.Record())
	before := f.sideEffects(t)
	if n := f.usage(t, "dry_run"); n != 0 {
		t.Fatalf("usage rows from dry_run before the dry run: %d", n)
	}

	r := f.dryRun(t, f.owner, id, g, formMessage("加我赚钱"), nil)
	r.MustStatus(t, http.StatusOK)
	tr := r.trace
	if tr.Trigger != records.TriggerDryRun || !strings.HasPrefix(tr.TaskID, "dry-") {
		t.Fatalf("trigger %q task %q, want dry_run and a dry- task", tr.Trigger, tr.TaskID)
	}
	if c := step(t, tr, "c1").Condition; c == nil || c.Result == nil || !*c.Result {
		t.Fatalf("condition %+v, want true", c)
	}
	for _, n := range []string{"del", "ban", "dm"} {
		st := step(t, tr, n)
		if st.Status != records.StatusOK || st.Action == nil || st.Action.Result != "dry_run" {
			t.Fatalf("%s: status %s action %+v, want ok dry_run", n, st.Status, st.Action)
		}
	}
	if dm := step(t, tr, "dm").Action; len(dm.Recipients) != 1 || dm.Recipients[0].ID != f.g.Owner || dm.Recipients[0].Result != "dry_run" {
		t.Fatalf("dm recipients %+v, want the owner with dry_run", dm.Recipients)
	}
	if k := step(t, tr, "kvdb1").KV; k == nil || !k.DryRun || k.Result == nil || !numberIs(k.Result.Value, 1) {
		t.Fatalf("kv step %+v, want a dry run incr to 1", k)
	}
	if rec := step(t, tr, "r1").Record; rec == nil || !rec.WouldRecord {
		t.Fatalf("record step %+v, want would_record", rec)
	}
	if tr.Outcome != records.OutcomeEnded {
		t.Fatalf("outcome %s, want ended", tr.Outcome)
	}

	f.Settle(t)
	if after := f.sideEffects(t); !sameEffects(before, after) {
		t.Fatalf("side effects changed: before %+v, after %+v", before, after)
	}
	if n := f.usage(t, "dry_run"); n != 1 {
		t.Fatalf("usage rows from dry_run: %d, want 1", n)
	}
	if n := len(f.decisionBodies()); n != 1 {
		t.Fatalf("fakellm got %d decision requests, want 1", n)
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "kv", "entry")+"?name=warn:1").MustStatus(t, http.StatusNotFound)
}

func numberIs(v any, want float64) bool {
	switch n := v.(type) {
	case float64:
		return n == want
	case string:
		f, err := strconv.ParseFloat(n, 64)
		return err == nil && f == want
	}
	return false
}

func sameEffects(a, b sideEffects) bool {
	if a.records != b.records || a.actionLogs != b.actionLogs || a.kvKeys != b.kvKeys || a.kvItems != b.kvItems ||
		a.poolImages != b.poolImages || a.imageRefs != b.imageRefs || a.oversize != b.oversize || a.traces != b.traces {
		return false
	}
	for m, n := range a.calls {
		if b.calls[m] != n {
			return false
		}
	}
	return true
}

// MAT-9: who may dry-run, how often, and which samples are rejected; rejected requests do not count.
func TestMAT9_DryRunLimitsAndBadInput(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	recBP := f.EnableBlueprint(t, f.owner, f.g.ID, "rec", bp.Chain(bp.Message, bp.Record()))
	f.pushText("本群")
	own := f.record(t, 1).ID

	other := f.ServeGroup(t, testutil.GroupOptions{Owner: 11, Members: []int64{memberID}})
	f.EnableBlueprint(t, f.Login(t, other.Owner), other.ID, "rec", bp.Chain(bp.Message, bp.Record()))
	f.TG.PushGroupText(other.ChatID, memberID, "别的群")
	otherRec := f.WaitRecords(t, other.ID, 1, waitFor)[0].ID

	id := f.emptyBlueprint(t, f.owner, "message")
	g := bp.Chain(bp.Message, bp.Record())
	bad := bp.Chain(bp.Message, bp.Decision(bp.Platform(f.up+999, f.preset), bp.YesNo("spam", "x")), bp.Record())
	join := bp.Chain(bp.MemberJoin, bp.Record())
	before := f.sideEffects(t)

	f.dryRun(t, f.Login(t, memberID), id, g, formMessage("x"), nil).MustStatus(t, http.StatusNotFound)
	f.dryRun(t, f.owner, recBP, g, recordSample(otherRec), nil).MustReason(t, http.StatusNotFound, "sample_not_found")
	f.dryRun(t, f.owner, recBP, join, recordSample(own), nil).MustReason(t, http.StatusUnprocessableEntity, "sample_event_mismatch")
	f.dryRun(t, f.owner, id, g, formMessage(strings.Repeat("长", 4097)), nil).MustReason(t, http.StatusUnprocessableEntity, "sample_invalid")
	f.dryRun(t, f.owner, id, g, formMessage("x"), [][]byte{bytes.Repeat([]byte{1}, 4<<20+1)}).MustReason(t, http.StatusUnprocessableEntity, "sample_invalid")
	f.dryRun(t, f.owner, id, bad, formMessage("x"), nil).MustReason(t, http.StatusUnprocessableEntity, "graph_invalid")
	huge := append([]byte(`{"graph":{},"sample":{"trace_id":"`), bytes.Repeat([]byte("a"), 24<<20)...)
	huge = append(huge, `"}}`...)
	f.owner.Post(t, testutil.GroupPath(f.g.ID, "blueprints", itoa(id), "dry-run"), huge).MustStatus(t, http.StatusRequestEntityTooLarge)
	if n, err := f.Valkey.Exists(context.Background(), kv.DryRateKey(f.g.ID)).Result(); err != nil || n != 0 {
		t.Fatalf("rejected dry runs counted: key exists %d, %v", n, err)
	}

	f.dryRun(t, f.owner, id, g, formMessage(strings.Repeat("长", 4096)), nil).MustStatus(t, http.StatusOK)
	for i := 2; i <= 10; i++ {
		f.dryRun(t, f.owner, id, g, formMessage("x"), nil).MustStatus(t, http.StatusOK)
	}
	r := f.dryRun(t, f.owner, id, g, formMessage("x"), nil).MustReason(t, http.StatusTooManyRequests, "dry_run_rate_limited")
	if s, err := strconv.Atoi(r.Header.Get("Retry-After")); err != nil || s < 1 || s > 60 {
		t.Fatalf("Retry-After %q, want 1-60 seconds", r.Header.Get("Retry-After"))
	}

	f.Settle(t)
	if after := f.sideEffects(t); !sameEffects(before, after) {
		t.Fatalf("side effects changed: before %+v, after %+v", before, after)
	}
}

// MAT-9: with Valkey unreachable a dry run is refused instead of skipping the rate limit.
func TestMAT9_DryRunValkeyDown(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	if f.Miniredis == nil {
		t.Skip("needs miniredis to make Valkey fail")
	}
	id := f.emptyBlueprint(t, f.owner, "message")
	f.Miniredis.SetError("ERR injected")
	r := f.dryRun(t, f.owner, id, bp.Chain(bp.Message, bp.Record()), formMessage("x"), nil)
	f.Miniredis.SetError("")
	r.MustReason(t, http.StatusServiceUnavailable, "dry_run_unavailable")
}
