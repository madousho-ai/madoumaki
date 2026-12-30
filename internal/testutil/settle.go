//go:build integration

package testutil

import (
	"context"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/store"
)

// Settle waits until the app handled every update faketg has pushed so far and the task queues are
// idle, so an assertion that something did not happen is sound.
//
// A getUpdates offset past an update only means the bot queued it for its chat, so for each group
// the main bot handles (present and admitted) Settle also sends a title marker and waits for the
// title to land, then restores it the same way: updates of one chat are handled in order. Groups the
// main bot does not handle, and user bots, only get the offset check.
func (e *AppEnv) Settle(t *testing.T) {
	t.Helper()
	for _, tok := range e.TG.Polling() {
		if !e.TG.WaitAcked(tok, waitTimeout) {
			t.Fatalf("bot %s did not fetch every pushed update within %v", tok, waitTimeout)
		}
	}
	ctx := context.Background()
	for _, chatID := range e.TG.GroupIDs() {
		g, ok, err := e.Groups.GroupByChatID(ctx, chatID)
		if err != nil {
			t.Fatal(err)
		}
		if !ok || g.BotStatus != store.BotStatusPresent {
			continue
		}
		st, err := e.Groups.ServiceState(ctx, g)
		if err != nil {
			t.Fatal(err)
		}
		if !st.Admitted {
			continue
		}
		fg, _ := e.TG.Group(chatID)
		marker := fg.Title + " ·settle"
		e.TG.PushTitleMarker(chatID, marker)
		e.WaitGroup(t, chatID, func(g *store.Group) bool { return g.Title == marker })
		e.TG.PushTitleMarker(chatID, fg.Title)
		e.WaitGroup(t, chatID, func(g *store.Group) bool { return g.Title == fg.Title })
	}
	e.WaitIdle(t)
}
