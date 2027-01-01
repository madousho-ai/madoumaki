//go:build integration

package kv_test

import (
	"context"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// group-kvdb US1: a warning counter in the group KV store bans on the third message. The store is
// the database, so losing Valkey loses no counts.
func TestKV1_WarnCounterBansOnThird(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	a := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{42}})
	b := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{42}})
	owner := env.Login(t, a.Owner)
	graph := bp.Chain(bp.Message,
		bp.Record(),
		bp.KVWrite("incr", "warn:{{ evt.sender.id }}"),
		bp.Condition("kvdb1.value >= 3"),
		bp.Ban(),
	)
	bp.CommitMain(t, env, a.ID, owner.TelegramID, graph)
	bp.CommitMain(t, env, b.ID, owner.TelegramID, graph)

	for i, want := range []string{`{"value":1,"full":false}`, `{"value":2,"full":false}`} {
		tr := pushAndRecord(t, env, owner, a, text(42, "spam"), i+1)
		if got := kvResult(t, tr, "kvdb1"); got != want {
			t.Fatalf("message %d: kv result %s, want %s", i+1, got, want)
		}
	}
	env.Settle(t)
	if calls := env.TG.Calls("banChatMember", a.ChatID); len(calls) != 0 {
		t.Fatalf("banChatMember after two messages: %d calls, want 0", len(calls))
	}

	tr := pushAndRecord(t, env, owner, a, text(42, "spam"), 3)
	if got, want := kvResult(t, tr, "kvdb1"), `{"value":3,"full":false}`; got != want {
		t.Fatalf("message 3: kv result %s, want %s", got, want)
	}
	env.Settle(t)
	calls := env.TG.Calls("banChatMember", a.ChatID)
	if len(calls) != 1 {
		t.Fatalf("banChatMember after the third message: %d calls, want 1", len(calls))
	}
	if got := calls[0].Params["user_id"]; got != "42" {
		t.Fatalf("banChatMember user_id %q, want 42", got)
	}

	tr = pushAndRecord(t, env, owner, b, text(42, "spam"), 1)
	if got, want := kvResult(t, tr, "kvdb1"), `{"value":1,"full":false}`; got != want {
		t.Fatalf("group B first message: kv result %s, want %s", got, want)
	}

	if err := env.Valkey.FlushDB(context.Background()).Err(); err != nil {
		t.Fatal(err)
	}
	tr = pushAndRecord(t, env, owner, a, text(42, "spam"), 4)
	if got, want := kvResult(t, tr, "kvdb1"), `{"value":4,"full":false}`; got != want {
		t.Fatalf("after FLUSHDB: kv result %s, want %s", got, want)
	}
}
