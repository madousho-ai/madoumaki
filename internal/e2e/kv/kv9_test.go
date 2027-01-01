//go:build integration

package kv_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

func edit(t *testing.T, c *testutil.Client, groupID int64, body map[string]any) *testutil.Resp {
	t.Helper()
	return c.Post(t, testutil.GroupPath(groupID, "kv", "edit"), body)
}

// group-kvdb: the group KV page edits the same store blueprints use, with its own limits and
// permissions.
func TestKV9_GroupKVPage(t *testing.T) {
	t.Parallel()

	t.Run("DeleteResetsCounter", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{42}})
		owner := env.Login(t, g.Owner)
		bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, bp.Record(), bp.KVWrite("incr", "warn:{{ evt.sender.id }}")))
		setString(t, owner, g.ID, "warn:42", "5")

		var out struct {
			Result map[string]any `json:"result"`
			Status kvStatus       `json:"status"`
		}
		edit(t, owner, g.ID, map[string]any{"op": "delete", "name": "warn:42"}).MustStatus(t, http.StatusOK).JSON(t, &out)
		if got, want := mustJSON(t, out), `{"result":{"full":false,"value":1},"status":{"used":0,"limit":2000,"full":false,"disabled":false}}`; got != want {
			t.Fatalf("delete response %s, want %s", got, want)
		}
		tr := pushAndRecord(t, env, owner, g, text(42, "hi"), 1)
		if got, want := kvResult(t, tr, "kvdb1"), `{"value":1,"full":false}`; got != want {
			t.Fatalf("incr after the page deleted the key: %s, want %s", got, want)
		}
	})

	t.Run("AddMemberSeenByBlueprint", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{42, 43}})
		owner := env.Login(t, g.Owner)
		bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, bp.Record(),
			bp.KVRead("set_has", "vip").Set("member", "{{ evt.sender.id }}")))
		edit(t, owner, g.ID, map[string]any{"op": "add_member", "name": "vip", "member": "42"}).MustStatus(t, http.StatusOK)

		tr := pushAndRecord(t, env, owner, g, text(42, "hi"), 1)
		if got, want := kvResult(t, tr, "kvdb1"), `{"value":true,"full":false}`; got != want {
			t.Fatalf("set_has for the added member: %s, want %s", got, want)
		}
		tr = pushAndRecord(t, env, owner, g, text(43, "hi"), 2)
		if got, want := kvResult(t, tr, "kvdb1"), `{"value":false,"full":false}`; got != want {
			t.Fatalf("set_has for another member: %s, want %s", got, want)
		}
	})

	t.Run("CreateOnFullStore", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		g := env.ServeGroup(t, testutil.GroupOptions{})
		owner := env.Login(t, g.Owner)
		setLimits(t, env, g.ID, new(1), nil, nil, false)
		setString(t, owner, g.ID, "a", "1")
		edit(t, owner, g.ID, map[string]any{"op": "set_string", "name": "b", "value": "1"}).
			MustReason(t, http.StatusConflict, "group_kv_full")
		getEntry(t, owner, g.ID, "b").MustStatus(t, http.StatusNotFound)
		// Overwriting the existing key needs no new item.
		setString(t, owner, g.ID, "a", "2")
	})

	t.Run("WriteRateLimit", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		g := env.ServeGroup(t, testutil.GroupOptions{})
		owner := env.Login(t, g.Owner)
		for i := range 30 {
			setString(t, owner, g.ID, "k"+strconv.Itoa(i), "v")
		}
		edit(t, owner, g.ID, map[string]any{"op": "set_string", "name": "k30", "value": "v"}).
			MustReason(t, http.StatusTooManyRequests, "group_kv_rate_limited")
		getEntry(t, owner, g.ID, "k30").MustStatus(t, http.StatusNotFound)
	})

	t.Run("OnlyAdmins", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		g := env.ServeGroup(t, testutil.GroupOptions{Admins: []int64{20}, Members: []int64{42}})
		owner := env.Login(t, g.Owner)
		setString(t, owner, g.ID, "a", "1")
		member := env.Login(t, 42)
		// A member who is not an admin does not see the group at all (authz.Authorize: no admin row).
		edit(t, member, g.ID, map[string]any{"op": "set_string", "name": "a", "value": "2"}).MustStatus(t, http.StatusNotFound)
		member.Post(t, testutil.GroupPath(g.ID, "kv", "clear"), map[string]any{}).MustStatus(t, http.StatusNotFound)
		getEntry(t, member, g.ID, "a").MustStatus(t, http.StatusNotFound)

		admin := env.Login(t, 20)
		var e entry
		getEntry(t, admin, g.ID, "a").MustStatus(t, http.StatusOK).JSON(t, &e)
		if e.Value == nil || *e.Value != "1" {
			t.Fatalf("a after the member's attempt = %s, want value \"1\"", mustJSON(t, e))
		}
		setString(t, admin, g.ID, "a", "3")
	})

	t.Run("ClearOnlyThisGroup", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		a := env.ServeGroup(t, testutil.GroupOptions{})
		b := env.ServeGroup(t, testutil.GroupOptions{})
		owner := env.Login(t, a.Owner)
		setString(t, owner, a.ID, "x", "1")
		edit(t, owner, a.ID, map[string]any{"op": "add_member", "name": "s", "member": "m1"}).MustStatus(t, http.StatusOK)
		edit(t, owner, a.ID, map[string]any{"op": "add_member", "name": "s", "member": "m2"}).MustStatus(t, http.StatusOK)
		setString(t, owner, b.ID, "x", "1")

		var out struct {
			DeletedItems int64    `json:"deleted_items"`
			Status       kvStatus `json:"status"`
		}
		owner.Post(t, testutil.GroupPath(a.ID, "kv", "clear"), map[string]any{}).MustStatus(t, http.StatusOK).JSON(t, &out)
		if got, want := mustJSON(t, out), `{"deleted_items":3,"status":{"used":0,"limit":2000,"full":false,"disabled":false}}`; got != want {
			t.Fatalf("clear response %s, want %s", got, want)
		}
		getEntry(t, owner, a.ID, "x").MustStatus(t, http.StatusNotFound)
		getEntry(t, owner, a.ID, "s").MustStatus(t, http.StatusNotFound)
		var e entry
		getEntry(t, owner, b.ID, "x").MustStatus(t, http.StatusOK).JSON(t, &e)
		if e.Value == nil || *e.Value != "1" {
			t.Fatalf("group B x after clearing A = %s, want value \"1\"", mustJSON(t, e))
		}
		if got, want := status(t, owner, b.ID), `{"used":1,"limit":2000,"full":false,"disabled":false}`; got != want {
			t.Fatalf("group B status %s, want %s", got, want)
		}
	})
}
