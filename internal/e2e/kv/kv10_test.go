//go:build integration

package kv_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/groupkv"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

type problem struct {
	Location string `json:"location"`
	Code     string `json:"code"`
}

// group-kvdb: Root can switch a group's KV store off. KV nodes then fail with group_kv_disabled,
// checking a graph warns but saving is not blocked, and switching it back on finds the old data.
func TestKV10_DisabledStore(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	env := testutil.StartApp(t, testutil.AppOptions{TuneGroupKV: func(o *groupkv.Options) { o.Clock = clk.Now }})
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{42}})
	owner := env.Login(t, g.Owner)
	setString(t, owner, g.ID, "warn:42", "2")
	setLimits(t, env, g.ID, nil, nil, nil, true)

	graph := bp.Chain(bp.Message, bp.Record(), bp.KVWrite("incr", "warn:{{ evt.sender.id }}"))
	var check struct {
		Blueprints map[string]struct {
			Errors   []problem `json:"errors"`
			Warnings []problem `json:"warnings"`
		} `json:"blueprints"`
	}
	owner.Post(t, testutil.GroupPath(g.ID, "blueprint-check"), bp.HeadBody(t, env, g.ID).WithMain(graph)).MustStatus(t, http.StatusOK).JSON(t, &check)
	if got, want := mustJSON(t, check), `{"blueprints":{"main":{"errors":[],"warnings":[{"location":"nodes/kvdb1/config/key","code":"group_kv_disabled"}]}}}`; got != want {
		t.Fatalf("blueprint-check %s, want %s", got, want)
	}
	bp.CommitMain(t, env, g.ID, owner.TelegramID, graph)

	tr := pushAndRecord(t, env, owner, g, text(42, "hi"), 1)
	if got, want := stepError(t, tr, "kvdb1"), `failed {"category":"group_kv","reason":"group_kv_disabled"}`; got != want {
		t.Fatalf("KV node on a disabled store: %s, want %s", got, want)
	}

	setLimits(t, env, g.ID, nil, nil, nil, false)
	// The runner caches the group's KV settings for 500ms by the group KV clock.
	clk.Advance(time.Second)
	tr = pushAndRecord(t, env, owner, g, text(42, "hi"), 2)
	if got, want := kvResult(t, tr, "kvdb1"), `{"value":3,"full":false}`; got != want {
		t.Fatalf("incr after switching the store back on: %s, want %s", got, want)
	}
}
