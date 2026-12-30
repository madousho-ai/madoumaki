package faketg

import (
	"slices"
	"time"

	"github.com/go-telegram/bot/models"
)

// Polling reports the tokens of the bots that are polling right now.
func (s *Server) Polling() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for tok, b := range s.bots {
		if b.polls > 0 && !b.revoked {
			out = append(out, tok)
		}
	}
	slices.Sort(out)
	return out
}

// WaitAcked waits until the bot asked getUpdates for an offset past every update pushed to it, i.e.
// handed each one to its handler. The handler may still be running.
func (s *Server) WaitAcked(token string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		s.mu.Lock()
		b := s.bots[token]
		done := b == nil || b.revoked || b.acked >= b.nextUpd
		ch := s.changed
		s.mu.Unlock()
		if done {
			return true
		}
		left := time.Until(deadline)
		if left <= 0 {
			return false
		}
		select {
		case <-ch:
		case <-time.After(left):
		}
	}
}

// GroupIDs lists the chat IDs of every group, in order.
func (s *Server) GroupIDs() []int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]int64, 0, len(s.groups))
	for id := range s.groups {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// PushTitleMarker sends the main bot a chat_member update about another bot that never was in the
// chat, carrying the chat under title. Its only effect in the app is to store title as the group's
// title, which tells when every earlier update of that chat was handled. The group's own title in
// faketg is left as it was. It reaches the main bot even when it is no admin, unlike real Telegram.
func (s *Server) PushTitleMarker(chatID int64, title string) {
	s.withLock(func() {
		g := s.groupLocked(chatID)
		chat := g.chat()
		chat.Title = title
		ghost := Member{ID: settleGhostID, FirstName: "settle", IsBot: true, Status: models.ChatMemberTypeLeft}
		s.pushLocked(models.Update{ChatMember: &models.ChatMemberUpdated{
			Chat:          chat,
			From:          *ghost.user(),
			Date:          int(time.Now().Unix()),
			OldChatMember: ghost.chatMember(),
			NewChatMember: ghost.chatMember(),
		}})
	})
}

const settleGhostID = int64(999_999_001)
