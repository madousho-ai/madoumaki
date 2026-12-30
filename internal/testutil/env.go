//go:build integration

package testutil

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/actions"
	"github.com/madousho-ai/madoumaki/internal/app"
	"github.com/madousho-ai/madoumaki/internal/auth"
	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/bot"
	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/enrich"
	"github.com/madousho-ai/madoumaki/internal/groupkv"
	"github.com/madousho-ai/madoumaki/internal/groups"
	"github.com/madousho-ai/madoumaki/internal/imagestore"
	"github.com/madousho-ai/madoumaki/internal/intake"
	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/llmupstreams"
	"github.com/madousho-ai/madoumaki/internal/profiles"
	"github.com/madousho-ai/madoumaki/internal/queue"
	"github.com/madousho-ai/madoumaki/internal/recordexports"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/retention"
	"github.com/madousho-ai/madoumaki/internal/runner"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketme"
	"github.com/madousho-ai/madoumaki/internal/testutil/testvalkey"
	"github.com/madousho-ai/madoumaki/internal/userbots"
)

type AppOptions struct {
	// UseMiniredis forces miniredis even when MADOUMAKI_TEST_VALKEY_URL names a real Valkey.
	UseMiniredis bool
	// Clock, when set, becomes the clock of every service that takes one; a Tune* function can still
	// replace it for its service. It does not reach asynq's scheduling, Valkey TTLs and server TIME,
	// the bot's poll manager, the dry-run service, the LLM client, or the session cleanup job, which
	// use real time (miniredis FastForward only expires keys).
	Clock     *Clock
	Configure func(*config.Config)
	// TuneGroups sets groups.Options fields such as Clock or shorter cooldowns.
	TuneGroups func(*groups.Options)
	// TuneUserBots sets userbots.Options fields such as Clock.
	TuneUserBots    func(*userbots.Options)
	TuneAuth        func(*auth.Options)
	UserBotSettings *userbots.Settings
	TuneBot         func(*bot.Config)
	// SecretsKey is the base64 secrets.key; empty means a fresh random key per app.
	SecretsKey        string
	LLM               *fakellm.Server
	TuneLLMUpstreams  func(*llmupstreams.Options)
	TuneBlueprint     func(*blueprint.Options)
	TuneIntake        func(*intake.Options)
	TuneRunner        func(*runner.Options)
	TuneRecords       func(*records.Options)
	TuneProfiles      func(*profiles.Options)
	TuneEnrich        func(*enrich.Options)
	TuneActions       func(*actions.Options)
	TuneImages        func(*imagestore.Options)
	TuneRetention     func(*retention.Options)
	TuneRecordExports func(*recordexports.Options)
	TuneGroupKV       func(*groupkv.Options)
	NoRecordExports   bool
	TuneTG            func(*faketg.Server)
	// ExtraLLMHosts are host:port pairs besides LLM that the LLM transport may dial,
	// e.g. a second fakellm or a closed port. A request through a proxy dials the proxy, so list
	// the proxy here, not the upstream behind it.
	ExtraLLMHosts []string
	// LogWriter receives the app's log output; nil discards it.
	LogWriter io.Writer
}

type AppEnv struct {
	BaseURL    string
	TG         *faketg.Server
	TME        *faketme.Server
	Client     *http.Client
	Miniredis  *miniredis.Miniredis
	DB         *gorm.DB
	Valkey     *redis.Client
	NewBrowser func() *http.Client
	// Groups is the running app's groups service, for calling SweepOnce directly.
	Groups        *groups.Service
	LLMUpstreams  *llmupstreams.Service
	Blueprints    *blueprint.Service
	Records       *records.Service
	Images        *imagestore.Store
	Retention     *retention.Service
	RecordExports *recordexports.Service
	Runner        *runner.Runner
	GroupKV       *groupkv.Service
	UserBots      *userbots.Service
	Clock         *Clock
	ImagesDir     string
	StartRoles    func(t *testing.T, roles ...string)
	StartPeer     func(t *testing.T, roles ...string) *PeerApp

	sessions *auth.Service
	root     *Client
}

type PeerApp struct {
	Started app.Started
	Stop    func()
}

func StartApp(t *testing.T, opts AppOptions) *AppEnv {
	t.Helper()
	env := &AppEnv{TG: faketg.New(t), TME: faketme.New(t)}
	if opts.TuneTG != nil {
		opts.TuneTG(env.TG)
	}

	if !testvalkey.Real() {
		opts.UseMiniredis = true
	}
	var valkeyURL string
	if opts.UseMiniredis {
		env.Miniredis = miniredis.RunT(t)
		valkeyURL = "redis://" + env.Miniredis.Addr()
	} else {
		valkeyURL = testvalkey.Claim(t)
	}
	rdb, err := kv.New(valkeyURL)
	if err != nil {
		t.Fatalf("valkey url: %v", err)
	}
	t.Cleanup(func() { _ = rdb.Close() })
	if !opts.UseMiniredis {
		if err := rdb.FlushDB(context.Background()).Err(); err != nil {
			t.Fatalf("flush valkey at %s: %v", valkeyURL, err)
		}
	}
	env.Valkey = rdb

	db := OpenTestDB(t)
	env.DB = db

	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	env.BaseURL = "http://" + ln.Addr().String()

	cfg := config.Default()
	cfg.App.PublicURL = env.BaseURL
	cfg.App.Listen = ln.Addr().String()
	cfg.Telegram.Token = faketg.Token
	cfg.Telegram.APIEndpoint = env.TG.URL()
	cfg.Auth.RootIDs = []int64{1}
	cfg.Valkey.URL = valkeyURL
	cfg.Log.Level = "warn"
	if opts.SecretsKey == "" {
		opts.SecretsKey = RandomSecretsKey(t)
	}
	cfg.Secrets.Key = opts.SecretsKey
	cfg.Images.Dir = t.TempDir()
	cfg.LLM.MaxRetries = 0
	if !opts.NoRecordExports {
		cfg.Exports = config.Exports{Backend: "local", TempDir: t.TempDir(),
			Backends: map[string]config.ExportBackend{"local": {Type: "local", Dir: t.TempDir()}}}
	}
	if opts.Configure != nil {
		opts.Configure(cfg)
	}

	tgURL, _ := url.Parse(env.TG.URL())
	tgClient := &http.Client{Transport: onlyHost{t: t, host: tgURL.Host, next: http.DefaultTransport}}

	upHost := ""
	if opts.LLM != nil {
		upHost = opts.LLM.Host()
	}
	upTransport := dialOnly(t, append([]string{upHost}, opts.ExtraLLMHosts...))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	started := make(chan app.Started, 1)
	clk := opts.Clock
	env.Clock = clk
	logW := io.Discard
	if opts.LogWriter != nil {
		logW = opts.LogWriter
	}
	appOpts := func(ln net.Listener, started func(app.Started)) app.Options {
		return app.Options{
			TelegramHTTPClient: tgClient,
			Version:            "test",
			Stderr:             logW,
			DB:                 db,
			Listener:           ln,
			TuneGroups:         clocked(clk, opts.TuneGroups, func(o *groups.Options, f func() time.Time) { o.Clock = f }),
			TuneUserBots:       clocked(clk, opts.TuneUserBots, func(o *userbots.Options, f func() time.Time) { o.Clock = f }),
			TuneAuth:           clocked(clk, opts.TuneAuth, func(o *auth.Options, _ func() time.Time) { o.Clock = clk }),
			TuneBot:            opts.TuneBot,
			LLMTransport:       upTransport,
			TuneLLMUpstreams:   clocked(clk, opts.TuneLLMUpstreams, func(o *llmupstreams.Options, f func() time.Time) { o.Clock = f }),
			TuneBlueprint:      clocked(clk, opts.TuneBlueprint, func(o *blueprint.Options, f func() time.Time) { o.Clock = f }),
			TuneIntake:         clocked(clk, opts.TuneIntake, func(o *intake.Options, f func() time.Time) { o.Clock = f }),
			TuneRunner:         clocked(clk, opts.TuneRunner, func(o *runner.Options, f func() time.Time) { o.Clock = f }),
			TuneRecords:        clocked(clk, opts.TuneRecords, func(o *records.Options, f func() time.Time) { o.Clock = f }),
			TuneProfiles:       clocked(clk, opts.TuneProfiles, func(o *profiles.Options, f func() time.Time) { o.Clock = f }),
			TuneEnrich:         clocked(clk, opts.TuneEnrich, func(o *enrich.Options, f func() time.Time) { o.Clock = f }),
			TuneActions:        clocked(clk, opts.TuneActions, func(o *actions.Options, f func() time.Time) { o.Clock = f }),
			TuneImages:         clocked(clk, opts.TuneImages, func(o *imagestore.Options, f func() time.Time) { o.Clock = f }),
			TuneRetention:      clocked(clk, opts.TuneRetention, func(o *retention.Options, f func() time.Time) { o.Clock = f }),
			TuneGroupKV:        clocked(clk, opts.TuneGroupKV, func(o *groupkv.Options, f func() time.Time) { o.Clock = f }),
			TuneRecordExports: func(o *recordexports.Options) {
				o.ScheduleEvery, o.CleanEvery = 24*time.Hour, 24*time.Hour
				if clk != nil {
					o.Clock = clk.Now
				}
				if opts.TuneRecordExports != nil {
					opts.TuneRecordExports(o)
				}
			},
			TuneQueue:  func(q *queue.Options) { q.TaskCheckInterval = 20 * time.Millisecond },
			TmeBaseURL: env.TME.URL,
			Started:    started,
		}
	}
	go func() {
		done <- app.Run(ctx, cfg, nil, appOpts(ln, func(s app.Started) { started <- s }))
	}()
	t.Cleanup(func() {
		// The client transport can leave a dialed-but-unused connection, which http.Server.Shutdown only
		// gives up on after 5s; closing them here keeps each test's shutdown instant.
		closeIdleConnections()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("app.Run: %v", err)
			}
		case <-time.After(15 * time.Second):
			t.Errorf("app.Run did not stop")
		}
	})
	env.StartRoles = func(t *testing.T, roles ...string) {
		t.Helper()
		c := *cfg
		c.App.Roles = nil
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- app.Run(ctx, &c, roles, appOpts(nil, nil)) }()
		t.Cleanup(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("app.Run %v: %v", roles, err)
				}
			case <-time.After(15 * time.Second):
				t.Errorf("app.Run %v did not stop", roles)
			}
		})
	}
	env.StartPeer = func(t *testing.T, roles ...string) *PeerApp {
		t.Helper()
		c := *cfg
		c.App.Roles = nil
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		started := make(chan app.Started, 1)
		go func() { done <- app.Run(ctx, &c, roles, appOpts(nil, func(s app.Started) { started <- s })) }()
		var once sync.Once
		p := &PeerApp{Stop: func() {
			once.Do(func() {
				closeIdleConnections()
				cancel()
				select {
				case err := <-done:
					if err != nil {
						t.Errorf("app.Run peer %v: %v", roles, err)
					}
				case <-time.After(15 * time.Second):
					t.Errorf("app.Run peer %v did not stop", roles)
				}
			})
		}}
		t.Cleanup(p.Stop)
		select {
		case p.Started = <-started:
		case err := <-done:
			once.Do(func() {})
			cancel()
			t.Fatalf("app.Run peer %v exited before starting: %v", roles, err)
		case <-time.After(20 * time.Second):
			t.Fatalf("app.Run peer %v did not start", roles)
		}
		return p
	}

	if err := waitHealthy(env.BaseURL, done); err != nil {
		t.Fatal(err)
	}
	st := <-started
	env.Groups = st.Groups
	env.LLMUpstreams = st.LLMUpstreams
	env.Blueprints = st.Blueprints
	env.Records = st.Records
	env.Images = st.Images
	env.Retention = st.Retention
	env.RecordExports = st.RecordExports
	env.Runner = st.Runner
	env.GroupKV = st.GroupKV
	env.UserBots = st.UserBots
	if opts.UserBotSettings != nil {
		if err := env.UserBots.SetSettings(context.Background(), 1, *opts.UserBotSettings); err != nil {
			t.Fatalf("user bot settings: %v", err)
		}
	}
	env.ImagesDir = cfg.Images.Dir
	var authClock auth.Clock = auth.SystemClock{}
	if clk != nil {
		authClock = clk
	}
	env.sessions = auth.NewService(auth.Options{DB: db, Redis: rdb, Clock: authClock, RootIDs: cfg.Auth.RootIDs})

	env.NewBrowser = func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar, Timeout: 30 * time.Second}
	}
	env.Client = env.NewBrowser()
	return env
}

// clocked puts clk into a service's options before the test's own Tune function runs.
func clocked[T any](clk *Clock, user func(*T), set func(*T, func() time.Time)) func(*T) {
	if clk == nil {
		return user
	}
	return func(o *T) {
		set(o, clk.Now)
		if user != nil {
			user(o)
		}
	}
}

func RandomSecretsKey(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func waitHealthy(base string, done <-chan error) error {
	deadline := time.Now().Add(20 * time.Second)
	client := &http.Client{Timeout: time.Second}
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			return fmt.Errorf("app.Run exited before becoming healthy: %w", err)
		default:
		}
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, base+"/healthz", nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("%s/healthz did not return 200 in time", base)
}

type onlyHost struct {
	t     *testing.T
	host  string
	extra []string
	next  http.RoundTripper
}

func (o onlyHost) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host != o.host && !slices.Contains(o.extra, req.URL.Host) {
		o.t.Errorf("unexpected outbound request to %s", req.URL)
		return nil, fmt.Errorf("outbound request to %s blocked in tests", req.URL.Host)
	}
	return o.next.RoundTrip(req)
}

// The LLM client only applies the Root group proxy to an *http.Transport, so the allowlist sits in
// DialContext instead of a RoundTripper wrapper; otherwise the proxy path would go untested.
func dialOnly(t *testing.T, hosts []string) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	var d net.Dialer
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if !slices.Contains(hosts, addr) {
			t.Errorf("unexpected outbound dial to %s", addr)
			return nil, fmt.Errorf("outbound dial to %s blocked in tests", addr)
		}
		return d.DialContext(ctx, network, addr)
	}
	t.Cleanup(tr.CloseIdleConnections)
	return tr
}

func (e *AppEnv) WaitRecords(t *testing.T, groupID int64, n int, timeout time.Duration) []store.ExecutionRecord {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		var rs []store.ExecutionRecord
		if err := e.DB.Where("group_id = ?", groupID).Order("id").Find(&rs).Error; err != nil {
			t.Fatal(err)
		}
		if len(rs) >= n {
			return rs
		}
		if time.Now().After(deadline) {
			t.Fatalf("group %d has %d execution records after %v, want %d", groupID, len(rs), timeout, n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (e *AppEnv) RunImageCleanup(ctx context.Context) (refs, files int, err error) {
	return e.Images.Cleanup(ctx)
}

func (e *AppEnv) WaitIdle(t *testing.T) {
	t.Helper()
	e.waitQueues(t, false)
}

func (e *AppEnv) WaitIdleScheduled(t *testing.T) {
	t.Helper()
	e.waitQueues(t, true)
}

func (e *AppEnv) waitQueues(t *testing.T, scheduled bool) {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var pending, active, delayed int64
		for _, q := range []string{"default", "delete"} {
			p, err := e.Valkey.LLen(ctx, "asynq:{"+q+"}:pending").Result()
			if err != nil {
				t.Fatal(err)
			}
			a, err := e.Valkey.LLen(ctx, "asynq:{"+q+"}:active").Result()
			if err != nil {
				t.Fatal(err)
			}
			pending, active = pending+p, active+a
			if scheduled {
				d, err := e.Valkey.ZCard(ctx, "asynq:{"+q+"}:scheduled").Result()
				if err != nil {
					t.Fatal(err)
				}
				delayed += d
			}
		}
		running := 0
		if e.Runner != nil {
			running = e.Runner.Active()
		}
		if pending == 0 && active == 0 && delayed == 0 && running == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("asynq still has %d pending, %d active and %d delayed tasks; %d executions still running", pending, active, delayed, running)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func closeIdleConnections() {
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
}
