package telegram

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// apiError builds the error go-telegram returns for a non-2xx answer: the sentinel wrapped with
// Telegram's description (bot@v1.32.0 raw_request.go).
func apiError(sentinel error, description string) error {
	return fmt.Errorf("%w, %s", sentinel, description)
}

func TestClassifyActionReason(t *testing.T) {
	cases := []struct {
		name       string
		call       Call
		err        error
		wantReason string
		wantRaw    string
	}{
		{
			name:       "an undeletable message counts as a missing delete right",
			call:       CallDelete,
			err:        apiError(bot.ErrorBadRequest, "Bad Request: message can't be deleted"),
			wantReason: ReasonNoDeleteRight,
		},
		{
			name:       "kicking an administrator is refused as target_is_admin",
			call:       CallRemove,
			err:        apiError(bot.ErrorBadRequest, "Bad Request: user is an administrator of the chat"),
			wantReason: ReasonTargetIsAdmin,
		},
		{
			name:       "chat not found on a DM means the user never started the bot",
			call:       CallSendPrivate,
			err:        apiError(bot.ErrorBadRequest, "Bad Request: chat not found"),
			wantReason: ReasonNotStarted,
		},
		{
			name:       "chat not found on a group send means the bot is not in the chat",
			call:       CallSendGroup,
			err:        apiError(bot.ErrorBadRequest, "Bad Request: chat not found"),
			wantReason: ReasonBotNotInChat,
		},
		{
			name:       "unknown text is other and raw keeps only Telegram's words",
			call:       CallDelete,
			err:        apiError(bot.ErrorBadRequest, "Bad Request: something Telegram never said before"),
			wantReason: ReasonOther,
			wantRaw:    "Bad Request: something Telegram never said before",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason, raw := ClassifyAction(tc.call, tc.err)
			if reason != tc.wantReason || raw != tc.wantRaw {
				t.Errorf("ClassifyAction(%v, %q) = (%q, %q), want (%q, %q)", tc.call, tc.err, reason, raw, tc.wantReason, tc.wantRaw)
			}
		})
	}
}

func TestClassifyPresence(t *testing.T) {
	cases := []struct {
		name          string
		err           error
		wantKind      ErrKind
		wantMigrateTo int64
	}{
		{
			name:     "403 means the bot is gone",
			err:      apiError(bot.ErrorForbidden, "Forbidden: bot was kicked from the supergroup chat"),
			wantKind: KindGone,
		},
		{
			name:     "400 chat not found means the bot is gone",
			err:      apiError(bot.ErrorBadRequest, "Bad Request: chat not found"),
			wantKind: KindGone,
		},
		{
			name:     "other 400s are transient so a malformed request does not mark the bot absent",
			err:      apiError(bot.ErrorBadRequest, "Bad Request: message text is empty"),
			wantKind: KindTransient,
		},
		{
			name:          "a migration carries the new supergroup id",
			err:           &bot.MigrateError{Message: "bad request: Bad Request: group chat was upgraded to a supergroup chat", MigrateToChatID: -1001234567890},
			wantKind:      KindMigrated,
			wantMigrateTo: -1001234567890,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kind, migrateTo, retryAfter := Classify(tc.err)
			if kind != tc.wantKind || migrateTo != tc.wantMigrateTo || retryAfter != time.Duration(0) {
				t.Errorf("Classify(%q) = (%v, %d, %v), want (%v, %d, 0s)", tc.err, kind, migrateTo, retryAfter, tc.wantKind, tc.wantMigrateTo)
			}
		})
	}
}

func TestMemberPresentRestricted(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		want    bool
	}{
		{
			name:    "a restricted member who is still in the chat is present",
			payload: `{"status":"restricted","user":{"id":5,"is_bot":false,"first_name":"a"},"is_member":true}`,
			want:    true,
		},
		{
			name:    "a restricted user who has left is not present",
			payload: `{"status":"restricted","user":{"id":5,"is_bot":false,"first_name":"a"},"is_member":false}`,
			want:    false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var m models.ChatMember
			if err := json.Unmarshal([]byte(tc.payload), &m); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got := MemberPresent(m); got != tc.want {
				t.Errorf("MemberPresent(%s) = %v, want %v", tc.payload, got, tc.want)
			}
		})
	}
}

func TestRedactHidesBotTokens(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "a bot token is replaced",
			in:   "x 123:" + strings.Repeat("A", 30) + " y",
			want: "x *** y",
		},
		{
			name: "a clock time is not a token",
			in:   "12:34",
			want: "12:34",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Redact(tc.in); got != tc.want {
				t.Errorf("Redact(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
