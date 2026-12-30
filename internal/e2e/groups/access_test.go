//go:build integration

package groups_test

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/groups"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

// GRP-5 (P1)
func TestGRP5_OnlyAdminsSeeTheGroup(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	g := env.ServeGroup(t, testutil.GroupOptions{Owner: 10, Admins: []int64{11}, Members: []int64{12}})
	owner, admin, member, stranger := env.Login(t, 10), env.Login(t, 11), env.Login(t, 12), env.Login(t, 13)

	for _, c := range []struct {
		who  string
		cl   *testutil.Client
		want string
	}{{"owner", owner, "owner"}, {"admin", admin, "admin"}} {
		l := myGroups(t, c.cl)
		if len(l) != 1 || l[0].ID != g.ID || l[0].ChatID != g.ChatID || l[0].AdminType != c.want || !l[0].Serving || l[0].BotStatus != "present" {
			t.Fatalf("%s's groups = %+v", c.who, l)
		}
		b := testutil.Do[groupBody](t, c.cl, http.MethodGet, path(g.ID), nil, http.StatusOK)
		if b.AdminType == nil || *b.AdminType != c.want {
			t.Fatalf("%s's group page admin_type = %v", c.who, b.AdminType)
		}
	}
	for _, c := range []struct {
		who string
		cl  *testutil.Client
	}{{"member", member}, {"stranger", stranger}} {
		if l := myGroups(t, c.cl); len(l) != 0 {
			t.Fatalf("%s's groups = %+v, want none", c.who, l)
		}
		c.cl.Get(t, path(g.ID)).MustStatus(t, http.StatusNotFound)
		c.cl.Get(t, path(g.ID+1000)).MustStatus(t, http.StatusNotFound)
		c.cl.Get(t, "/api/root/groups").MustStatus(t, http.StatusNotFound)
	}
	owner.Get(t, "/api/root/groups").MustStatus(t, http.StatusNotFound)
}

// GRP-6 (P1)
func TestGRP6_DemotedAdminLosesAccess(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	g := env.ServeGroup(t, testutil.GroupOptions{Owner: 10, Admins: []int64{11}})
	admin, owner := env.Login(t, 11), env.Login(t, 10)
	admin.Get(t, path(g.ID)).MustStatus(t, http.StatusOK)

	env.TG.SetMemberStatus(g.ChatID, 11, models.ChatMemberTypeMember)
	env.Settle(t)
	admin.Get(t, path(g.ID)).MustStatus(t, http.StatusNotFound)
	if l := myGroups(t, admin); len(l) != 0 {
		t.Fatalf("demoted admin's groups = %+v", l)
	}
	owner.Get(t, path(g.ID)).MustStatus(t, http.StatusOK)
}

// GRP-7 (P1): in allowlist mode only admins of allowlisted groups may stay logged in.
func TestGRP7_LostEligibility(t *testing.T) {
	t.Parallel()
	t.Run("not eligible", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		g := env.ServeGroup(t, testutil.GroupOptions{Allowlist: true, Owner: 10, Admins: []int64{11}})
		admin := env.Login(t, 11)
		admin.Get(t, "/api/me").MustStatus(t, http.StatusOK)

		env.TG.SetMemberStatus(g.ChatID, 11, models.ChatMemberTypeMember)
		env.Settle(t)
		r := admin.Get(t, "/api/me").MustReason(t, http.StatusUnauthorized, "not_eligible")
		if got := r.Header.Values("Set-Cookie"); len(got) != 1 || got[0] != "mdm_session=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax" {
			t.Fatalf("Set-Cookie = %q, want mdm_session cleared", got)
		}
		if n := sessionsOf(t, env, 11); n != 0 {
			t.Fatalf("user 11 still has %d sessions", n)
		}
		env.Login(t, 10).Get(t, "/api/me").MustStatus(t, http.StatusOK)
	})
	t.Run("telegram unavailable", func(t *testing.T) {
		t.Parallel()
		clk := testutil.NewClock()
		env := testutil.StartApp(t, testutil.AppOptions{Clock: clk})
		g := env.ServeGroup(t, testutil.GroupOptions{Allowlist: true, Owner: 10, Admins: []int64{11}})
		admin := env.Login(t, 11)
		env.TG.FailNext("getChatAdministrators", g.ChatID, 100, http.StatusInternalServerError, 0)
		clk.Advance(3*adminRefresh + time.Minute)

		r := admin.Get(t, "/api/me").MustStatus(t, http.StatusServiceUnavailable)
		// The session was idle for over a minute, so the sliding refresh re-sends it; it must not be cleared.
		cs := (&http.Response{Header: r.Header}).Cookies()
		if r.Reason != "" || len(cs) != 1 || cs[0].Name != "mdm_session" || cs[0].MaxAge != 2592000 {
			t.Fatalf("503 carries reason %q and Set-Cookie %q, want no reason and the session kept", r.Reason, r.Header.Values("Set-Cookie"))
		}
		if n := sessionsOf(t, env, 11); n != 1 {
			t.Fatalf("user 11 has %d sessions, want the session kept", n)
		}
	})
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

// GRP-8 (P2)
func TestGRP8_AdminListFreshness(t *testing.T) {
	t.Parallel()
	t.Run("never fetched", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		const chat = int64(-1002000008001)
		newGroup(env, chat, "Never", 10)
		env.TG.FailNext("getChatAdministrators", chat, 100, http.StatusInternalServerError, 0)
		env.TG.AddBot(chat, 10)
		g := env.WaitGroup(t, chat, func(g *store.Group) bool { return g.BotStatus == store.BotStatusPresent })
		env.Settle(t)
		if g.AdminsSyncedAt != nil {
			t.Fatalf("admins_synced_at = %v, want never synced", g.AdminsSyncedAt)
		}
		env.Login(t, 10).Get(t, path(g.ID)).MustStatus(t, http.StatusServiceUnavailable)
	})
	t.Run("stale list", func(t *testing.T) {
		t.Parallel()
		clk := testutil.NewClock()
		env := testutil.StartApp(t, testutil.AppOptions{Clock: clk})
		g := env.ServeGroup(t, testutil.GroupOptions{Owner: 10})
		owner := env.Login(t, 10)
		env.TG.FailNext("getChatAdministrators", g.ChatID, 100, http.StatusInternalServerError, 0)

		clk.Advance(adminRefresh + time.Minute)
		b := testutil.Do[groupBody](t, owner, http.MethodGet, path(g.ID), nil, http.StatusOK)
		if !b.AdminsStale {
			t.Fatalf("group with a 6-minute-old list = %+v, want admins_stale", b)
		}
		clk.Advance(2*adminRefresh - 2*time.Minute)
		if b := testutil.Do[groupBody](t, owner, http.MethodGet, path(g.ID), nil, http.StatusOK); !b.AdminsStale {
			t.Fatalf("group with a 14-minute-old list = %+v, want admins_stale", b)
		}
		clk.Advance(2 * time.Minute)
		owner.Get(t, path(g.ID)).MustStatus(t, http.StatusServiceUnavailable)
	})
}

// GRP-9 (P2, 3dcb959)
func TestGRP9_ConcurrentRequestsShareOneRefresh(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	hold := &holdTG{}
	env := testutil.StartApp(t, testutil.AppOptions{Clock: clk, TuneGroups: func(o *groups.Options) {
		hold.Telegram = o.TG
		o.TG = hold
	}})
	g := env.ServeGroup(t, testutil.GroupOptions{Owner: 10, Admins: []int64{11}})
	owner, admin := env.Login(t, 10), env.Login(t, 11)
	before := len(calls(env, "getChatAdministrators", g.ChatID))
	clk.Advance(adminRefresh + time.Minute)

	const n = 10
	release := hold.Hold(g.ChatID, n)
	defer release()
	var wg sync.WaitGroup
	codes := make([]int, n)
	for i := range n {
		c := owner
		if i%2 == 1 {
			c = admin
		}
		wg.Go(func() { codes[i] = c.Get(t, path(g.ID)).Status })
	}
	select {
	case <-hold.entered:
	case <-time.After(waitTimeout):
		t.Fatal("no request started a refresh")
	}
	// A broken flight would let the other requests reach Telegram too; give them time to arrive.
	select {
	case <-hold.entered:
		t.Fatal("a second request started its own getChatAdministrators")
	case <-time.After(300 * time.Millisecond):
	}
	release()
	wg.Wait()
	for i, code := range codes {
		if code != http.StatusOK {
			t.Fatalf("request %d: status %d, want 200", i, code)
		}
	}
	if got := len(calls(env, "getChatAdministrators", g.ChatID)); got != before+1 {
		t.Fatalf("getChatAdministrators calls %d → %d, want exactly one more", before, got)
	}
}

type refreshBody struct {
	Result            string    `json:"result"`
	RetryAfterSeconds int       `json:"retry_after_seconds"`
	Group             groupBody `json:"group"`
}

// GRP-10 (P2, a43b5c3)
func TestGRP10_RefreshGroupInfo(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	env := testutil.StartApp(t, testutil.AppOptions{Clock: clk})
	g := env.ServeGroup(t, testutil.GroupOptions{Owner: 10, Admins: []int64{11}})
	owner, admin := env.Login(t, 10), env.Login(t, 11)

	admin.Post(t, path(g.ID)+"/refresh", nil).MustStatus(t, http.StatusForbidden)
	if n := len(calls(env, "getChat", g.ChatID)); n != 0 {
		t.Fatalf("getChat calls after an admin's refresh = %d, want 0", n)
	}

	r := testutil.Do[refreshBody](t, owner, http.MethodPost, path(g.ID)+"/refresh", nil, http.StatusOK)
	if r.Result != "refreshed" || r.RetryAfterSeconds != 60 || r.Group.ID != g.ID {
		t.Fatalf("first refresh = %+v", r)
	}
	if n := len(calls(env, "getChat", g.ChatID)); n != 1 {
		t.Fatalf("getChat calls = %d, want 1", n)
	}

	env.TG.FailNext("getChatAdministrators", g.ChatID, 100, http.StatusInternalServerError, 0)
	clk.Advance(3*adminRefresh + time.Minute)
	admins := len(calls(env, "getChatAdministrators", g.ChatID))
	r = testutil.Do[refreshBody](t, owner, http.MethodPost, path(g.ID)+"/refresh", nil, http.StatusOK)
	if r.Result != "cooldown" || r.RetryAfterSeconds != 60 || r.Group.ID != g.ID {
		t.Fatalf("refresh in cooldown = %+v", r)
	}
	if n := len(calls(env, "getChat", g.ChatID)); n != 1 {
		t.Fatalf("getChat calls after the cooldown refresh = %d, want still 1", n)
	}
	if n := len(calls(env, "getChatAdministrators", g.ChatID)); n != admins {
		t.Fatalf("getChatAdministrators calls %d → %d during the cooldown, want none", admins, n)
	}
}

// GRP-11 (P2, 按代码 c61f472)
func TestGRP11_LeftGroupListedButClosed(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	g := env.ServeGroup(t, testutil.GroupOptions{Owner: 10})
	owner := env.Login(t, 10)
	env.TG.KickBot(g.ChatID, 10)
	row := env.WaitGroup(t, g.ChatID, func(g *store.Group) bool { return g.BotStatus == store.BotStatusLeft })

	l := myGroups(t, owner)
	if len(l) != 1 || l[0].ID != g.ID || l[0].BotStatus != "left" || l[0].Serving || l[0].LeftAt == nil || !l[0].LeftAt.Equal(*row.LeftAt) {
		t.Fatalf("owner's groups = %+v, want the group as left at %v", l, row.LeftAt)
	}
	owner.Get(t, path(g.ID)).MustStatus(t, http.StatusNotFound)
	env.Root(t).Get(t, path(g.ID)).MustStatus(t, http.StatusOK)
}
