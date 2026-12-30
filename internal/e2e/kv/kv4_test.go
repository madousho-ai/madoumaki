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

// group-kvdb: a cooldown is "set if absent with an expiry"; it reopens once the key expired.
func TestKV4_CooldownReopensAfterExpiry(t *testing.T) {
	t.Parallel()
	// Only the group KV store gets the moved clock: the runner's clock would also expire the queued
	// message after 10 minutes.
	clk := testutil.NewClock()
	env := testutil.StartApp(t, testutil.AppOptions{TuneGroupKV: func(o *groupkv.Options) { o.Clock = clk.Now }})
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{42}})
	owner := env.Login(t, g.Owner)
	env.EnableBlueprint(t, owner, g.ID, "cooldown", bp.Chain(bp.Message,
		bp.Record(),
		bp.KVWrite("set", "cool:{{ src.sender.id }}").Set("value", "1").Set("if", "absent").Set("expiry", "seconds").Set("expires_in", "600"),
	))

	steps := []struct {
		advance time.Duration
		want    string
	}{
		{0, `{"ok":true,"full":false}`},
		{0, `{"ok":false,"full":false}`},
		{599 * time.Second, `{"ok":false,"full":false}`},
		{2 * time.Second, `{"ok":true,"full":false}`},
	}
	for i, s := range steps {
		clk.Advance(s.advance)
		tr := pushAndRecord(t, env, owner, g, text(42, "hi"), i+1)
		if got := kvResult(t, tr, "kvdb1"); got != s.want {
			t.Fatalf("message %d (clock +%v): kv result %s, want %s", i+1, s.advance, got, s.want)
		}
	}

	var e entry
	getEntry(t, owner, g.ID, "cool:42").MustStatus(t, http.StatusOK).JSON(t, &e)
	if e.ExpiresAt == nil {
		t.Fatalf("cool:42 has no expiry: %s", mustJSON(t, e))
	}
	// The last set happened at clock+601s and expires 600s later; allow for the test's own run time.
	left := e.ExpiresAt.Sub(clk.Now())
	if left <= 595*time.Second || left > 600*time.Second {
		t.Fatalf("cool:42 expires in %v, want just under 600s", left)
	}
}
