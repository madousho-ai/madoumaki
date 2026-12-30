//go:build integration

package auth_test

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/app"
	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

type sessionList struct {
	Sessions []struct {
		ID      string `json:"id"`
		Current bool   `json:"current"`
	} `json:"sessions"`
}

func otherSession(t *testing.T, c *testutil.Client) string {
	t.Helper()
	l := testutil.Do[sessionList](t, c, http.MethodGet, "/api/sessions", nil, http.StatusOK)
	if len(l.Sessions) != 2 {
		t.Fatalf("sessions = %+v, want 2", l)
	}
	for _, s := range l.Sessions {
		if !s.Current {
			return s.ID
		}
	}
	t.Fatalf("no non-current session in %+v", l)
	return ""
}

func sessionsOf(t *testing.T, env *testutil.AppEnv, tgID int64) int64 {
	t.Helper()
	var n int64
	err := env.DB.Model(&store.Session{}).Joins("JOIN users ON users.id = sessions.user_id").Where("users.telegram_id = ?", tgID).Count(&n).Error
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// AUTH-7 (P2, 双库)
func TestAUTH7_LogoutAndRevoke(t *testing.T) {
	t.Parallel()
	t.Run("logout", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		c := env.Login(t, 2)
		base, _ := url.Parse(env.BaseURL)
		old := c.HTTP.Jar.Cookies(base)
		r := c.Post(t, "/api/auth/logout", nil).MustStatus(t, http.StatusNoContent)
		if sc := cookie(r, "mdm_session"); sc == nil || sc.MaxAge != -1 {
			t.Fatalf("logout did not clear mdm_session: %v", r.Header.Values("Set-Cookie"))
		}
		replay := env.NewClient()
		replay.HTTP.Jar.SetCookies(base, old)
		replay.Get(t, "/api/me").MustStatus(t, http.StatusUnauthorized)
		if n := sessionsOf(t, env, 2); n != 0 {
			t.Fatalf("user 2 still has %d sessions after logout", n)
		}
	})
	t.Run("revoke", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		a, b := env.Login(t, 2), env.Login(t, 2)
		stranger := env.Login(t, 3)

		id := otherSession(t, a)
		a.Delete(t, "/api/sessions/"+id).MustStatus(t, http.StatusNoContent)
		b.Get(t, "/api/me").MustStatus(t, http.StatusUnauthorized)
		a.Get(t, "/api/me").MustStatus(t, http.StatusOK)

		var foreign store.Session
		if err := env.DB.Joins("JOIN users ON users.id = sessions.user_id").Where("users.telegram_id = ?", 3).Take(&foreign).Error; err != nil {
			t.Fatal(err)
		}
		a.Delete(t, "/api/sessions/"+foreign.ID).MustStatus(t, http.StatusNotFound)
		a.Delete(t, "/api/sessions/"+id).MustStatus(t, http.StatusNotFound)
		stranger.Get(t, "/api/me").MustStatus(t, http.StatusOK)
	})
}

// AUTH-8 (P2): sessions slide, but one unused for 30 days is gone.
func TestAUTH8_SessionExpiresAfter30Days(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	env := testutil.StartApp(t, testutil.AppOptions{Clock: clk})
	c := env.Login(t, 2)
	clk.Advance(30*24*time.Hour - time.Minute)
	c.Get(t, "/api/me").MustStatus(t, http.StatusOK)
	clk.Advance(30*24*time.Hour - time.Minute)
	c.Get(t, "/api/me").MustStatus(t, http.StatusOK)
	clk.Advance(30*24*time.Hour + time.Minute)
	c.Get(t, "/api/me").MustStatus(t, http.StatusUnauthorized)
}

// AUTH-9 (P2, 按代码 8a6a275)
func TestAUTH9_BotLogoutEndsEveryBrowser(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	a, b := env.Login(t, 2), env.Login(t, 2)
	other := env.Login(t, 3)

	n := len(env.TG.Calls("sendMessage"))
	env.TG.PushMessage(models.ChatTypePrivate, 2, lang, "/logout")
	reply := nextCall(t, env.TG, "sendMessage", n)
	if reply.Params["chat_id"] != "2" || reply.Params["text"] != textLoggedOutAll {
		t.Fatalf("/logout reply = %v", reply.Params)
	}
	a.Get(t, "/api/me").MustStatus(t, http.StatusUnauthorized)
	b.Get(t, "/api/me").MustStatus(t, http.StatusUnauthorized)
	other.Get(t, "/api/me").MustStatus(t, http.StatusOK)
}

type health struct {
	Status string   `json:"status"`
	Failed []string `json:"failed"`
}

// AUTH-11 (P3)
func TestAUTH11_HealthAndStartupChecks(t *testing.T) {
	t.Parallel()
	t.Run("healthz follows valkey", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{UseMiniredis: true})
		c := env.NewClient()
		if got := testutil.Do[health](t, c, http.MethodGet, "/healthz", nil, http.StatusOK); got.Status != "ok" || got.Failed != nil {
			t.Fatalf("healthz = %+v", got)
		}
		env.Miniredis.Close()
		got := testutil.Do[health](t, c, http.MethodGet, "/healthz", nil, http.StatusServiceUnavailable)
		if got.Status != "unavailable" || len(got.Failed) != 1 || got.Failed[0] != "valkey" {
			t.Fatalf("healthz with valkey down = %+v", got)
		}
	})
	for _, c := range []struct {
		name, wantErr string
		mutate        func(*config.Config)
	}{
		{"no root_ids", "root_ids", func(c *config.Config) { c.Auth.RootIDs = nil }},
		{"valkey unreachable", "startup error: cannot reach Valkey at", func(c *config.Config) { c.Valkey.URL = "redis://" + closedAddr(t) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tg := faketg.New(t)
			cfg := config.Default()
			cfg.App.PublicURL = "http://127.0.0.1:1"
			cfg.App.Listen = "127.0.0.1:0"
			cfg.Telegram.Token = faketg.Token
			cfg.Telegram.APIEndpoint = tg.URL()
			cfg.Auth.RootIDs = []int64{1}
			cfg.Valkey.URL = "redis://" + closedAddr(t)
			cfg.Secrets.Key = testutil.RandomSecretsKey(t)
			cfg.Images.Dir = t.TempDir()
			c.mutate(cfg)
			var stderr bytes.Buffer
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := app.Run(ctx, cfg, nil, app.Options{Stderr: &stderr, DB: testutil.OpenTestDB(t)})
			exit, ok := errors.AsType[*app.ExitError](err)
			if !ok || exit.Code != 2 {
				t.Fatalf("app.Run = %v, want exit code 2", err)
			}
			if !strings.Contains(stderr.String(), c.wantErr) {
				t.Fatalf("stderr = %q, want it to name %q", stderr.String(), c.wantErr)
			}
		})
	}
}

func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

type myBots struct {
	Items []struct {
		BotID int64 `json:"bot_id"`
	} `json:"items"`
	CanRegister    bool    `json:"can_register"`
	CannotRegister *string `json:"cannot_register"`
}

// AUTH-12 (P2, 按代码 9fb23e0、5945f7e)
func TestAUTH12_BotsOnlyLogin(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const user, botID = int64(20), int64(7700001)
	token := "7700001:" + strings.Repeat("A", 35)
	env.TG.RegisterBot(faketg.BotSpec{Token: token, ID: botID, Username: "user_helper_bot"})

	env.Login(t, user)
	n := len(env.TG.Calls("sendMessage"))
	env.TG.PushBotFatherForward(user, faketg.BotFatherNewBotText("user_helper_bot", token))
	if reply := nextCall(t, env.TG, "sendMessage", n); reply.Params["text"] != "✅ Registered @user_helper_bot. We suggest you delete the forwarded message." {
		t.Fatalf("registration reply = %q", reply.Params["text"])
	}
	env.Root(t).Put(t, "/api/root/access-mode", map[string]any{"mode": "allowlist"}).MustStatus(t, http.StatusOK)

	browser := env.NewClient()
	session := login(t, env, browser, user)
	if got := testutil.Do[me](t, browser, http.MethodGet, "/api/me", nil, http.StatusOK); got.Scope != "bots" || got.IsRoot {
		t.Fatalf("GET /api/me = %+v, want scope bots", got)
	}
	bots := testutil.Do[myBots](t, browser, http.MethodGet, "/api/my/bots", nil, http.StatusOK)
	if len(bots.Items) != 1 || bots.Items[0].BotID != botID || bots.CanRegister || bots.CannotRegister == nil || *bots.CannotRegister != "bots_only" {
		t.Fatalf("GET /api/my/bots = %+v", bots)
	}
	browser.Get(t, "/api/groups").MustReason(t, http.StatusForbidden, "bots_only")

	browser.Delete(t, "/api/my/bots/7700001").MustStatus(t, http.StatusNoContent)
	r := browser.Get(t, "/api/me").MustReason(t, http.StatusUnauthorized, "not_eligible")
	if sc := cookie(r, "mdm_session"); sc == nil || sc.MaxAge != -1 {
		t.Fatalf("not_eligible did not clear mdm_session: %v", r.Header.Values("Set-Cookie"))
	}
	replay := raw(t, env.NewClient(), http.MethodGet, "/api/me", map[string]string{"Cookie": "mdm_session=" + session})
	replay.MustReason(t, http.StatusUnauthorized, "")
}
