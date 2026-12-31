//go:build integration

package kv_test

import (
	"errors"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// group-kvdb: a read KV node accepts only read ops, and only the listed ones; KEYS-style scans do
// not exist.
func TestKV11_ReadNodeRejectsWriteAndUnknownOps(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	g := env.ServeGroup(t, testutil.GroupOptions{})
	owner := env.Login(t, g.Owner)

	for _, op := range []string{"set", "keys"} {
		t.Run(op, func(t *testing.T) {
			t.Parallel()
			_, err := bp.TryCommit(t.Context(), env, bp.Set{Group: g.ID, By: owner.TelegramID, Main: bp.Chain(bp.Message, bp.KVRead(op, "k"))})
			var oe *blueprint.OpError
			if !errors.As(err, &oe) {
				t.Fatalf("commit with kv_read op=%s: err %v, want a graph_invalid OpError", op, err)
			}
			if oe.Reason != blueprint.ReasonGraphInvalid || oe.Issues == nil {
				t.Fatalf("commit with kv_read op=%s: reason %q issues %v, want graph_invalid with issues", op, oe.Reason, oe.Issues)
			}
			if got, want := mustJSON(t, oe.Issues.Blueprints[blueprint.MainKey].Errors), `[{"Field":"nodes/kvdb1/config/op","Code":"unknown_value"}]`; got != want {
				t.Fatalf("kv_read op=%s errors %s, want %s", op, got, want)
			}
		})
	}
	// The same op is fine on a write node, so the rejection is about the node kind.
	bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, bp.KVWrite("set", "k").Set("value", "v")))
}
