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

type kvStatus struct {
	Used     int64 `json:"used"`
	Limit    int   `json:"limit"`
	Full     bool  `json:"full"`
	Disabled bool  `json:"disabled"`
}

func status(t *testing.T, c *testutil.Client, groupID int64) string {
	t.Helper()
	var st kvStatus
	c.Get(t, testutil.GroupPath(groupID, "kv")).MustStatus(t, http.StatusOK).JSON(t, &st)
	return mustJSON(t, st)
}

// group-kvdb: a full store answers full=true to writes that need a new item and lets the
// execution go on; writes to existing keys still work; an expired key frees its item before the
// sweep removes it.
func TestKV6_FullStore(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	env := testutil.StartApp(t, testutil.AppOptions{TuneGroupKV: func(o *groupkv.Options) { o.Clock = clk.Now }})
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{42}})
	owner := env.Login(t, g.Owner)
	setLimits(t, env, g.ID, new(2), nil, nil, false)
	setString(t, owner, g.ID, "a", "5")
	setString(t, owner, g.ID, "b", "x")
	env.EnableBlueprint(t, owner, g.ID, "fill", bp.Chain(bp.Message,
		bp.Record(),
		bp.KVWrite("set", "c").Set("value", "v"),
		bp.KVWrite("incr", "a"),
	))

	tr := pushAndRecord(t, env, owner, g, text(42, "hi"), 1)
	if got, want := kvResult(t, tr, "kvdb1"), `{"ok":false,"full":true}`; got != want {
		t.Fatalf("new key on a full store: %s, want %s", got, want)
	}
	if got, want := kvResult(t, tr, "kvdb2"), `{"value":6,"full":false}`; got != want {
		t.Fatalf("incr of an existing key on a full store: %s, want %s", got, want)
	}
	if tr.Outcome != "ended" {
		t.Fatalf("outcome %q, want ended", tr.Outcome)
	}
	if got, want := status(t, owner, g.ID), `{"used":2,"limit":2,"full":true,"disabled":false}`; got != want {
		t.Fatalf("GET /kv %s, want %s", got, want)
	}

	owner.Post(t, testutil.GroupPath(g.ID, "kv", "edit"), map[string]any{"op": "set_expiry", "name": "b", "expires_in": 1}).
		MustStatus(t, http.StatusOK)
	clk.Advance(2 * time.Second)
	tr = pushAndRecord(t, env, owner, g, text(42, "hi"), 2)
	if got, want := kvResult(t, tr, "kvdb1"), `{"ok":true,"full":false}`; got != want {
		t.Fatalf("new key after b expired: %s, want %s", got, want)
	}
	if got, want := kvResult(t, tr, "kvdb2"), `{"value":7,"full":false}`; got != want {
		t.Fatalf("incr after b expired: %s, want %s", got, want)
	}
	if got, want := status(t, owner, g.ID), `{"used":2,"limit":2,"full":true,"disabled":false}`; got != want {
		t.Fatalf("GET /kv after b expired %s, want %s", got, want)
	}
	getEntry(t, owner, g.ID, "b").MustStatus(t, http.StatusNotFound)
}
