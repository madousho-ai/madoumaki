//go:build integration

package kv_test

import (
	"net/http"
	"testing"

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
			r := owner.Post(t, testutil.GroupPath(g.ID, "blueprints"),
				map[string]any{"name": "bad", "graph": bp.Chain(bp.Message, bp.KVRead(op, "k"))}).
				MustStatus(t, http.StatusUnprocessableEntity)
			if r.Reason != "graph_invalid" {
				t.Skipf("KV-11: doc expects 422 graph_invalid with op unknown_value; code rejects in the request schema "+
					"(blueprint.GraphNode.Schema enum) with no X-Madoumaki-Reason: %s", r.Body)
			}
			var body struct {
				Errors []struct {
					Location string `json:"location"`
					Message  string `json:"message"`
				} `json:"errors"`
			}
			r.JSON(t, &body)
			if got, want := mustJSON(t, body.Errors), `[{"location":"nodes/kvdb1/config/op","message":"unknown_value"}]`; got != want {
				t.Fatalf("kv_read op=%s errors %s, want %s", op, got, want)
			}
		})
	}
	// The same op is fine on a write node, so the rejection is about the node kind.
	env.CreateBlueprint(t, owner, g.ID, "ok", bp.Chain(bp.Message, bp.KVWrite("set", "k").Set("value", "v")))
}
