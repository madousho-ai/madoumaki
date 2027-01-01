//go:build integration

package servicebot

import (
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

// SVC-4: a bot whose registrant does not administer the group is not selectable there until the
// registrant lends it.
func TestSVC4_OthersBotNeedsLoan(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const registrant = int64(20)
	b := presentGroup(t, env, 10, nil, []int64{500})
	x := newUserBot(env, 7004)
	register(t, env, registrant, x)
	joinGroup(t, env, x, b.ChatID, b.Owner)
	waitGrant(t, env, x.ID, b.ID, false)
	owner := env.Login(t, b.Owner)
	bp.CommitMain(t, env, b.ID, owner.TelegramID, bp.Chain(bp.Message, bp.Record()))

	sb := getServiceBot(t, owner, b.ID)
	if len(sb.Candidates) != 2 || i64(sb.Candidates[1].BotID) != x.ID {
		t.Fatalf("candidates %+v, want instance then bot %d", sb.Candidates, x.ID)
	}
	if c := sb.Candidates[1]; c.Selectable || str(c.Why) != "not_allowed" {
		t.Fatalf("candidate X selectable=%v why=%s, want false/not_allowed", c.Selectable, str(c.Why))
	}
	owner.Put(t, testutil.GroupPath(b.ID, "service-bot"), map[string]any{"kind": "user", "bot_id": x.ID}).
		MustReason(t, http.StatusConflict, "not_allowed")

	env.TG.PushGroupText(b.ChatID, 500, "before loan")
	env.Settle(t)
	if rs := recordsOf(t, env, b.ID); len(rs) != 0 {
		t.Fatalf("records before the loan = %d, want 0", len(rs))
	}

	env.Login(t, registrant).Put(t, "/api/my/bots/"+strconv.FormatInt(x.ID, 10)+"/grant",
		map[string]any{"group_id": b.ID, "allowed": true}).MustStatus(t, http.StatusNoContent)
	chooseUser(t, owner, b.ID, x)
	env.TG.PushGroupText(b.ChatID, 500, "after loan")
	env.WaitRecords(t, b.ID, 1, wait)
	env.Settle(t)
	rs := recordsOf(t, env, b.ID)
	if len(rs) != 1 || i64(rs[0].BotID) != x.ID || i64(rs[0].BotOwnerTgID) != registrant {
		t.Fatalf("records after the loan %s, want 1 by bot %d of %d", brief(rs), x.ID, registrant)
	}
}

const jevYes = `{"model":"jev-latest","answers":{"q1":{"type":"noul","noul":0.9}}}`

// SVC-7: the registrant closes the grant while a decision is in flight; the next action is dropped
// and the task stops.
func TestSVC7_GrantClosedDuringDecision(t *testing.T) {
	t.Parallel()
	llm := fakellm.New(t)
	env := testutil.StartApp(t, testutil.AppOptions{LLM: llm})
	s := serveWithUserBot(t, env, 7007, testutil.GroupOptions{Members: []int64{500}})
	g, x := s.G, s.X
	up, preset := env.PlatformUpstream(t, "p", fakellm.ProtocolJev, llm.JevURL(), fakellm.Key, "jev-latest")
	// What was a second blueprint running after the first is the rest of the line after del.
	bp.CommitMain(t, env, g.ID, s.Owner.TelegramID, bp.Chain(bp.Message,
		bp.Decision(bp.Platform(up, preset), bp.YesNo("spam", "is it spam")), bp.Delete().Ref("del"), bp.Record(),
		bp.AddLabels("after").Ref("after"), bp.Record()))
	mainID := bp.MainID(t, env, g.ID)

	arrived := make(chan struct{}, 1)
	llm.Script(fakellm.Step{Delay: 300 * time.Millisecond, Arrived: arrived, Body: jevYes})
	env.TG.PushGroupText(g.ChatID, 500, "spam")
	select {
	case <-arrived:
	case <-time.After(wait):
		t.Fatal("decision never reached the LLM upstream")
	}
	s.Owner.Put(t, "/api/my/bots/"+strconv.FormatInt(x.ID, 10)+"/grant",
		map[string]any{"group_id": g.ID, "allowed": false}).MustStatus(t, http.StatusNoContent)
	env.WaitIdle(t)

	if n := len(env.TG.CallsFor(x.Token, "deleteMessage")); n != 0 {
		t.Fatalf("deleteMessage with X = %d, want 0", n)
	}
	if n := len(env.TG.Calls("deleteMessage")); n != 0 {
		t.Fatalf("deleteMessage with the main bot = %d, want 0", n)
	}
	if rs := recordsOf(t, env, g.ID); len(rs) != 0 {
		t.Fatalf("records = %s, want none", brief(rs))
	}
	traces, _, err := env.Records.ListTraces(ctx(), mainID, "", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	// A service bot changed mid-execution aborts it (contracts/execution.md §3, E12); it was failed
	// before the overhaul.
	if len(traces) != 1 || traces[0].Outcome != records.OutcomeAborted || traces[0].FailedNode == nil || *traces[0].FailedNode != "del" ||
		traces[0].Error == nil || *traces[0].Error != (records.StepError{Category: "service_bot_changed", Reason: "service_bot_changed"}) {
		t.Fatalf("main blueprint traces %+v, want one aborted at del with service_bot_changed", traces)
	}
	tr, err := env.Records.GetTrace(ctx(), mainID, traces[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var ran []string
	for _, st := range tr.Main.Steps {
		ran = append(ran, st.NodeID)
	}
	if want := []string{"message", "d1", "del"}; !slices.Equal(ran, want) {
		t.Fatalf("steps run %q, want %q: the task must stop at del", ran, want)
	}
}
