//go:build integration

package servicebot

import (
	"strconv"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

// SVC-3: a user bot's token appears in no log line and no API response.
func TestSVC3_TokenNeverLeaks(t *testing.T) {
	t.Parallel()
	logs := &syncBuffer{}
	env := testutil.StartApp(t, testutil.AppOptions{
		Configure: func(c *config.Config) { c.Log.Level = "trace" },
		LogWriter: logs,
	})
	s := serveWithUserBot(t, env, 7003, testutil.GroupOptions{Members: []int64{500}})
	g, x := s.G, s.X
	_, secret, _ := strings.Cut(x.Token, ":")

	// A group message carrying the token reaches both bots and is trace-logged by each.
	env.TG.PushGroupText(g.ChatID, 500, "leak "+x.Token+" here")
	polls := len(env.TG.Calls("getUpdates"))
	env.TG.FailNextWith("getUpdates", 0, 1, 502, "Bad Gateway: upstream echoed "+x.Token)
	env.TG.WaitFor("getUpdates", polls+2, wait)
	if !testutil.Poll(wait, 5*e2eTick, func() bool { return strings.Contains(logs.String(), "upstream echoed") }) {
		t.Fatalf("the injected getUpdates error was never logged; log:\n%s", logs.String())
	}
	env.Settle(t)

	if !strings.Contains(logs.String(), "telegram update received") {
		t.Fatal("trace log has no update lines; the scenario would pass vacuously")
	}
	if strings.Contains(logs.String(), secret) {
		t.Fatalf("log contains the token secret %q", secret)
	}
	if !strings.Contains(logs.String(), "upstream echoed ***") {
		t.Fatal("the getUpdates error was not logged with the token masked as ***")
	}

	owner := s.Owner
	root := env.Root(t)
	for _, r := range []*testutil.Resp{
		owner.Get(t, "/api/my/bots"),
		owner.Get(t, "/api/my/bots/"+strconv.FormatInt(x.ID, 10)),
		root.Get(t, "/api/root/bots"),
		root.Get(t, "/api/root/bot-registrants/"+strconv.FormatInt(g.Owner, 10)),
	} {
		r.MustStatus(t, 200)
		if !strings.Contains(string(r.Body), `"bot_id":`+strconv.FormatInt(x.ID, 10)) {
			t.Fatalf("%s does not list bot %d: %s", r.Path, x.ID, r.Body)
		}
		if strings.Contains(string(r.Body), secret) {
			t.Fatalf("%s leaks the token: %s", r.Path, r.Body)
		}
	}
}
