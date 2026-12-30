//go:build integration

package actions

import (
	"net/http"
	"slices"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

type savedVersion struct {
	Version struct {
		Version int `json:"version"`
	} `json:"version"`
	PendingSendNodes []string `json:"pending_send_nodes"`
}

func sendGraph(text, name string) blueprint.Graph {
	return bp.Chain(bp.Message, bp.SendMessage(text, 0).Ref("m1").Name(name), bp.Delete().Ref("del"))
}

func checkHeld(t *testing.T, tr records.Trace) {
	t.Helper()
	m1 := step(t, tr, "m1")
	if m1.Status != "ok" || m1.Port == nil || *m1.Port != "out" || m1.Held != "owner_enable" {
		t.Errorf("m1 step %s port %v held %q, want ok, out, owner_enable", m1.Status, deref(m1.Port), m1.Held)
	}
	if del := step(t, tr, "del"); del.Status != "ok" {
		t.Errorf("del step after the held node %s, want ok", del.Status)
	}
}

// ACT-21 (action-nodes; 22cbe8c: send nodes an admin saved wait for the group owner).
func TestACT21_SendNodesWaitForOwner(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const admin = int64(20)
	g := env.ServeGroup(t, testutil.GroupOptions{Admins: []int64{admin}})
	owner := env.Login(t, g.Owner)
	ac := env.Login(t, admin)

	var created struct {
		ID               int64    `json:"id"`
		PendingSendNodes []string `json:"pending_send_nodes"`
	}
	ac.Post(t, testutil.GroupPath(g.ID, "blueprints"), map[string]any{"name": "notice", "graph": sendGraph("注意", "m1")}).
		MustStatus(t, http.StatusCreated).JSON(t, &created)
	if !slices.Equal(created.PendingSendNodes, []string{"m1"}) {
		t.Fatalf("pending_send_nodes %v after an admin saved, want [m1]", created.PendingSendNodes)
	}
	id := created.ID
	ac.Patch(t, bpPath(g.ID, id), map[string]any{"enabled": true}).MustStatus(t, http.StatusOK)
	debug(t, ac, g.ID, id)

	env.TG.PushGroupText(g.ChatID, 500, "x")
	env.Settle(t)
	if n := len(env.TG.Calls("sendMessage", g.ChatID)); n != 0 {
		t.Fatalf("sendMessage calls %d while m1 waits for the owner, want 0", n)
	}
	if n := len(env.TG.Calls("deleteMessage", g.ChatID)); n != 1 {
		t.Errorf("deleteMessage calls %d, want 1: the nodes after a held node run", n)
	}
	trs := traces(t, owner, g.ID, id)
	if len(trs) != 1 || trs[0].Outcome != "ended" {
		t.Fatalf("traces %+v, want one ended", trs)
	}
	checkHeld(t, trs[0])

	save := func(t *testing.T, c *testutil.Client, base int, gr blueprint.Graph) savedVersion {
		t.Helper()
		return testutil.Do[savedVersion](t, c, http.MethodPost, bpPath(g.ID, id, "versions"), map[string]any{"base_version": base, "graph": gr}, http.StatusCreated)
	}
	enable := func(c *testutil.Client, base int) *testutil.Resp {
		return c.Post(t, bpPath(g.ID, id, "send-nodes", "enable"), map[string]any{"base_version": base, "node_ids": []string{"m1"}})
	}

	enable(ac, 1).MustStatus(t, http.StatusForbidden)
	moved := sendGraph("注意", "m1")
	if moved.Nodes[1].ID != "m1" {
		t.Fatalf("node 1 is %s, want m1", moved.Nodes[1].ID)
	}
	moved.Nodes[1].Position.X += 40
	if v := save(t, ac, 1, moved); v.Version.Version != 2 || !slices.Equal(v.PendingSendNodes, []string{"m1"}) {
		t.Fatalf("admin move: version %d pending %v, want 2 [m1]", v.Version.Version, v.PendingSendNodes)
	}
	enable(owner, 1).MustReason(t, http.StatusConflict, "version_conflict")
	var on savedVersion
	enable(owner, 2).MustStatus(t, http.StatusCreated).JSON(t, &on)
	if on.Version.Version != 3 || len(on.PendingSendNodes) != 0 {
		t.Fatalf("owner enable: version %d pending %v, want 3 []", on.Version.Version, on.PendingSendNodes)
	}

	env.TG.PushGroupText(g.ChatID, 500, "y")
	env.Settle(t)
	sent := env.TG.Sent(g.ChatID)
	if len(sent) != 1 || sent[0].Text != "注意" {
		t.Fatalf("sent %+v after the owner enabled m1, want one 注意", sent)
	}

	moved.Nodes[1].Position.Y += 80
	if v := save(t, ac, 3, moved); len(v.PendingSendNodes) != 0 {
		t.Errorf("admin moved m1: pending %v, want []", v.PendingSendNodes)
	}
	renamed := sendGraph("注意", "通知")
	if v := save(t, ac, 4, renamed); len(v.PendingSendNodes) != 0 {
		t.Errorf("admin renamed m1: pending %v, want []", v.PendingSendNodes)
	}
	reworded := sendGraph("注意!!", "通知")
	if v := save(t, ac, 5, reworded); !slices.Equal(v.PendingSendNodes, []string{"m1"}) {
		t.Fatalf("admin changed m1's text: pending %v, want [m1]", v.PendingSendNodes)
	}

	var dry struct {
		Trace records.Trace `json:"trace"`
	}
	ac.Post(t, bpPath(g.ID, id, "dry-run"), map[string]any{"graph": reworded,
		"sample": map[string]any{"form": map[string]any{"event": "message", "message": map[string]any{"text": "z"}, "sender": map[string]any{"name": "Bob"}}}}).
		MustStatus(t, http.StatusOK).JSON(t, &dry)
	checkHeld(t, dry.Trace)
}
