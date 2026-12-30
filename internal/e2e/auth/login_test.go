//go:build integration

package auth_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

// AUTH-1 (P1, 双库)
func TestAUTH1_DeepLinkLogin(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		user   int64
		isRoot bool
	}{{"root", testutil.RootID, true}, {"plain user", 2, false}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := testutil.StartApp(t, testutil.AppOptions{})
			browser := env.NewClient()

			before := time.Now().UTC()
			lr, created := createLogin(t, browser)
			after := time.Now().UTC()
			const prefix = "https://t.me/" + faketg.BotUsername + "?start="
			if !strings.HasPrefix(lr.DeepLink, prefix) || len(lr.DeepLink) != len(prefix)+43 {
				t.Fatalf("deep_link = %q, want %s<43-char token>", lr.DeepLink, prefix)
			}
			if lr.Digits < 10 || lr.Digits > 99 {
				t.Fatalf("digits = %d, want two digits", lr.Digits)
			}
			// expires_at comes from the server clock; it must be the 5-minute TTL after creation.
			if lr.ExpiresAt.Before(before.Add(5*time.Minute).Truncate(time.Second)) || lr.ExpiresAt.After(after.Add(5*time.Minute)) {
				t.Fatalf("expires_at = %v, want 5m after a time in [%v, %v]", lr.ExpiresAt, before, after)
			}
			lc := cookie(created, "mdm_login")
			if lc == nil || lc.Path != "/api/auth" || lc.MaxAge != 300 || !lc.HttpOnly || lc.Secure {
				t.Fatalf("mdm_login cookie = %+v", lc)
			}

			msg := openLink(t, env, c.user, lr.token(t))
			if msg.Params["chat_id"] != itoa(c.user) {
				t.Fatalf("confirm sent to chat %s, want %d", msg.Params["chat_id"], c.user)
			}
			wantConfirm := "Someone is logging in to the Madoumaki web admin.\nIP: 127.0.0.1\nBrowser: Chrome · Windows\n\nIf this is you, choose the number shown on the web page."
			if msg.Params["text"] != wantConfirm {
				t.Fatalf("confirm text = %q, want %q", msg.Params["text"], wantConfirm)
			}
			kb := keyboard(t, msg)
			if len(kb) != 2 || len(kb[0]) != 3 || len(kb[1]) != 1 || kb[1][0].Text != "Not me" {
				t.Fatalf("keyboard layout = %s", msg.Params["reply_markup"])
			}
			shown := 0
			for _, b := range kb[0] {
				if b.Text == twoDigits(lr.Digits) {
					shown++
				}
			}
			if shown != 1 {
				t.Fatalf("%d buttons show the digits %02d, want 1: %s", shown, lr.Digits, msg.Params["reply_markup"])
			}

			if st, r := poll(t, browser); st != "pending" || cookie(r, "mdm_session") != nil {
				t.Fatalf("poll before choosing = %q, session cookie %v", st, cookie(r, "mdm_session"))
			}

			right, _ := digitButtons(t, msg, lr.Digits)
			edits := len(env.TG.Calls("editMessageText"))
			press(t, env, c.user, msg.MessageID, right)
			edit := nextCall(t, env.TG, "editMessageText", edits)
			if edit.Params["text"] != textSuccessPrefix+env.BaseURL || edit.Params["reply_markup"] != emptyKeyboard ||
				edit.Params["chat_id"] != itoa(c.user) || edit.Params["message_id"] != itoa(int64(msg.MessageID)) {
				t.Fatalf("success edit = %v", edit.Params)
			}

			st, r := poll(t, browser)
			if st != "confirmed" {
				t.Fatalf("poll = %q, want confirmed", st)
			}
			sc := cookie(r, "mdm_session")
			if sc == nil || sc.MaxAge != 2592000 || sc.Path != "/" || !sc.HttpOnly || sc.Value == "" {
				t.Fatalf("mdm_session cookie = %+v", sc)
			}
			if lc := cookie(r, "mdm_login"); lc == nil || lc.MaxAge != -1 {
				t.Fatalf("mdm_login not cleared on confirm: %+v", lc)
			}

			got := testutil.Do[me](t, browser, http.MethodGet, "/api/me", nil, http.StatusOK)
			want := me{TelegramID: c.user, DisplayName: "u" + itoa(c.user), IsRoot: c.isRoot, Scope: "full"}
			if got != want {
				t.Fatalf("GET /api/me = %+v, want %+v", got, want)
			}
		})
	}
}

// AUTH-2 (P1)
func TestAUTH2_WrongChoiceCancels(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		notMe    bool
		wantText string
	}{{"wrong digits", false, textWrongDigits}, {"not me", true, textNotMe}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := testutil.StartApp(t, testutil.AppOptions{})
			browser := env.NewClient()
			lr, _ := createLogin(t, browser)
			msg := openLink(t, env, 2, lr.token(t))
			_, data := digitButtons(t, msg, lr.Digits)
			if c.notMe {
				data = keyboard(t, msg)[1][0].CallbackData
			}
			edits := len(env.TG.Calls("editMessageText"))
			press(t, env, 2, msg.MessageID, data)
			edit := nextCall(t, env.TG, "editMessageText", edits)
			if edit.Params["text"] != c.wantText || edit.Params["reply_markup"] != emptyKeyboard {
				t.Fatalf("edit = %v, want text %q and no buttons", edit.Params, c.wantText)
			}
			st, r := poll(t, browser)
			if st != "cancelled" || cookie(r, "mdm_session") != nil {
				t.Fatalf("poll = %q, session cookie %v; want cancelled without a session", st, cookie(r, "mdm_session"))
			}
			browser.Get(t, "/api/me").MustStatus(t, http.StatusUnauthorized)
		})
	}
}

// AUTH-3 (P1, 安全)
func TestAUTH3_SecondOpenerCancelsLogin(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	browser := env.NewClient()
	const alice, bob = int64(2), int64(3)
	lr, _ := createLogin(t, browser)
	msg := openLink(t, env, alice, lr.token(t))

	edits := len(env.TG.Calls("editMessageText"))
	reply := openLink(t, env, bob, lr.token(t))
	if reply.Params["chat_id"] != itoa(bob) || reply.Params["text"] != textInvalidatedOthr || reply.Params["reply_markup"] != "" {
		t.Fatalf("reply to the second opener = %v", reply.Params)
	}
	edit := nextCall(t, env.TG, "editMessageText", edits)
	if edit.Params["chat_id"] != itoa(alice) || edit.Params["message_id"] != itoa(int64(msg.MessageID)) ||
		edit.Params["text"] != textCancelledByOthr || edit.Params["reply_markup"] != emptyKeyboard {
		t.Fatalf("edit of the first opener's message = %v", edit.Params)
	}
	if st, _ := poll(t, browser); st != "cancelled" {
		t.Fatalf("poll after the second opener = %q, want cancelled", st)
	}

	right, _ := digitButtons(t, msg, lr.Digits)
	press(t, env, alice, msg.MessageID, right)
	st, r := poll(t, browser)
	if st != "cancelled" || cookie(r, "mdm_session") != nil {
		t.Fatalf("poll after the first opener chose the right digits = %q, session cookie %v", st, cookie(r, "mdm_session"))
	}
	if n := len(env.TG.Calls("editMessageText")); n != edits+1 {
		t.Fatalf("editMessageText calls = %d, want %d: the cancelled message must not turn into a success", n, edits+1)
	}
	browser.Get(t, "/api/me").MustStatus(t, http.StatusUnauthorized)
}

// AUTH-4 (P1, 安全)
func TestAUTH4_PollNeedsTheLoginCookie(t *testing.T) {
	t.Parallel()
	t.Run("no mdm_login", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		owner := env.NewClient()
		lr, _ := createLogin(t, owner)
		msg := openLink(t, env, 2, lr.token(t))
		right, _ := digitButtons(t, msg, lr.Digits)
		press(t, env, 2, msg.MessageID, right)

		other := env.NewClient()
		st, r := poll(t, other)
		if st != "expired" || cookie(r, "mdm_session") != nil {
			t.Fatalf("poll from a browser without mdm_login = %q, session cookie %v", st, cookie(r, "mdm_session"))
		}
	})
	t.Run("old cookie after success", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		browser := env.NewClient()
		lr, created := createLogin(t, browser)
		old := cookie(created, "mdm_login").Value
		msg := openLink(t, env, 2, lr.token(t))
		right, _ := digitButtons(t, msg, lr.Digits)
		press(t, env, 2, msg.MessageID, right)
		if st, _ := poll(t, browser); st != "confirmed" {
			t.Fatalf("first poll = %q, want confirmed", st)
		}

		replay := env.NewClient()
		r := raw(t, replay, http.MethodPost, "/api/auth/login-requests/current/poll", map[string]string{"Origin": replay.BaseURL, "Cookie": "mdm_login=" + old})
		r.MustStatus(t, http.StatusOK)
		var out struct {
			Status string `json:"status"`
		}
		r.JSON(t, &out)
		if out.Status != "expired" || cookie(r, "mdm_session") != nil {
			t.Fatalf("replayed poll = %s, session cookie %v", r.Body, cookie(r, "mdm_session"))
		}
	})
}

// AUTH-5 (P2, 安全): a /start <token> in a group must get no answer at all (bot/login.go).
func TestAUTH5_GroupStartIsIgnored(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	g := env.ServeGroup(t, testutil.GroupOptions{})
	browser := env.NewClient()
	lr, _ := createLogin(t, browser)

	sent := len(env.TG.Calls("sendMessage"))
	env.TG.PushGroupText(g.ChatID, g.Owner, "/start "+lr.token(t))
	env.TG.PushGroupText(g.ChatID, g.Owner, "/start@"+faketg.BotUsername+" "+lr.token(t))
	env.Settle(t)
	if n := len(env.TG.Calls("sendMessage")); n != sent {
		t.Fatalf("sendMessage calls %d → %d after /start in a group, want none", sent, n)
	}
	if st, _ := poll(t, browser); st != "pending" {
		t.Fatalf("poll = %q, want pending: a group /start must not open the link", st)
	}
}

// AUTH-6 (P2)
func TestAUTH6_LoginRateLimitPerIP(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	for range 5 {
		createLogin(t, env.NewClient())
	}
	r := raw(t, env.NewClient(), http.MethodPost, "/api/auth/login-requests", nil)
	r.MustStatus(t, http.StatusTooManyRequests)
	if got := r.Header.Get("Retry-After"); got != "60" {
		t.Fatalf("Retry-After = %q, want 60", got)
	}
	if cookie(r, "mdm_login") != nil {
		t.Fatal("a rate-limited request still set mdm_login")
	}
}

// AUTH-10 (P2)
func TestAUTH10_OriginAndSecureCookie(t *testing.T) {
	t.Parallel()
	t.Run("foreign origin", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		c := env.Login(t, 2)
		for _, origin := range []string{"https://evil.example", strings.Replace(env.BaseURL, "127.0.0.1", "localhost", 1)} {
			r := raw(t, c, http.MethodPost, "/api/auth/logout", map[string]string{"Origin": origin})
			r.MustStatus(t, http.StatusForbidden)
			if !strings.Contains(string(r.Body), `"detail":"origin not allowed"`) {
				t.Fatalf("403 body = %s", r.Body)
			}
		}
		c.Get(t, "/api/me").MustStatus(t, http.StatusOK)
		raw(t, c, http.MethodPost, "/api/auth/logout", map[string]string{"Origin": strings.ToUpper(env.BaseURL)}).MustStatus(t, http.StatusNoContent)
	})
	t.Run("https public_url", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{Configure: func(c *config.Config) { c.App.PublicURL = "https://madoumaki.example" }})
		r := raw(t, env.NewClient(), http.MethodPost, "/api/auth/login-requests", nil)
		r.MustStatus(t, http.StatusCreated)
		lc := cookie(r, "mdm_login")
		if lc == nil || !lc.Secure {
			t.Fatalf("mdm_login with an https public_url = %+v, want Secure", lc)
		}
		sets := r.Header.Values("Set-Cookie")
		if !slices.ContainsFunc(sets, func(s string) bool { return strings.HasPrefix(s, "mdm_login=") && strings.Contains(s, "; Secure") }) {
			t.Fatalf("Set-Cookie = %q", sets)
		}
	})
}
