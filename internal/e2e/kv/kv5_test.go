//go:build integration

package kv_test

import (
	"net/http"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// group-kvdb: an interpolated value is one argument; text that reads like Valkey options stays text
// (the command-line syntax is gone since c5616ac, this guards it from coming back).
func TestKV5_InterpolatedNameIsNotParsed(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{42}})
	owner := env.Login(t, g.Owner)
	bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message,
		bp.Record(),
		bp.KVWrite("set", "note:{{ evt.sender.id }}").Set("value", "{{ evt.sender.name }}"),
	))

	tr := pushAndRecord(t, env, owner, g, models.Message{Text: "hi", From: &models.User{ID: 42, FirstName: "x EX 1"}}, 1)
	if got, want := mustJSON(t, step(t, tr, "kvdb1").KV.Args), `{"key":"note:42","value":"x EX 1"}`; got != want {
		t.Fatalf("kv args %s, want %s", got, want)
	}

	var e entry
	getEntry(t, owner, g.ID, "note:42").MustStatus(t, http.StatusOK).JSON(t, &e)
	if got, want := mustJSON(t, e), `{"name":"note:42","type":"string","items":1,"expires_at":null,"value":"x EX 1"}`; got != want {
		t.Fatalf("entry %s, want %s", got, want)
	}
}
