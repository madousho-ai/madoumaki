//go:build integration

package llm_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/app"
	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
	"github.com/madousho-ai/madoumaki/internal/testutil/testvalkey"
)

const (
	groupKey    = "group-own-secret-key-7777"
	badGroupKey = "group-wrong-secret-key-4242"
)

// dbContains reports the tables of the database that hold needle in any column.
func dbContains(t *testing.T, f *fixture, needle string) []string {
	t.Helper()
	ctx := context.Background()
	tables, err := f.env.DB.WithContext(ctx).Migrator().GetTables()
	if err != nil {
		t.Fatal(err)
	}
	var hits []string
	for _, tb := range tables {
		if tableContains(t, f, tb, needle) {
			hits = append(hits, tb)
		}
	}
	return hits
}

func tableContains(t *testing.T, f *fixture, table, needle string) bool {
	t.Helper()
	rows, err := f.env.DB.WithContext(context.Background()).Table(table).Rows()
	if err != nil {
		t.Fatalf("scan %s: %v", table, err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for rows.Next() {
		vals := make([]sql.RawBytes, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatalf("scan %s: %v", table, err)
		}
		for _, v := range vals {
			found = found || bytes.Contains(v, []byte(needle))
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return found
}

// LLM-1: keys are only ever shown as key_last4; neither the database nor the logs hold the plaintext.
func TestLLM1_KeysOnlyShowLast4(t *testing.T) {
	t.Parallel()
	logs := &syncBuffer{}
	f := start(t, testutil.AppOptions{LogWriter: logs, Configure: func(c *config.Config) { c.Log.Level = "trace" }}, testutil.GroupOptions{})
	f.llm.SetKeys(fakellm.Key, groupKey)

	create := f.root.Post(t, "/api/root/llm-upstreams", map[string]any{"name": "plat", "protocol": fakellm.ProtocolJev, "base_url": f.llm.JevURL(), "key": fakellm.Key}).
		MustStatus(t, http.StatusCreated)
	platID := create.ID(t)
	preset := f.root.Post(t, "/api/root/llm-upstreams/"+strconv.FormatInt(platID, 10)+"/presets", map[string]any{"display_name": "jev", "model_id": "jev-latest"}).
		MustStatus(t, http.StatusCreated).ID(t)
	tpl := f.template(t, "tpl", fakellm.ProtocolJev)
	gcreate := f.owner.Post(t, testutil.GroupPath(f.g.ID, "llm-upstreams"), map[string]any{"template_id": tpl, "name": "own", "key": groupKey}).
		MustStatus(t, http.StatusCreated)
	ownID := gcreate.ID(t)
	badID := f.groupUpstream(t, tpl, "bad", badGroupKey)

	// One main blueprint per group: the three decisions that were three blueprints run one after
	// another, the one with the bad key last so it fails only itself.
	mainID := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, bp.Chain(bp.Message,
		bp.Decision(bp.Platform(platID, preset), bp.YesNo("money", "Is it a money scam?")),
		bp.Decision(bp.Upstream{Group: true, ID: ownID, ModelID: "jev-latest"}, bp.YesNo("money", "Is it a money scam?")),
		bp.Decision(bp.Upstream{Group: true, ID: badID, ModelID: "jev-latest"}, bp.YesNo("money", "Is it a money scam?")),
		bp.Record(),
	)).Main
	f.push(t, "加我赚钱")
	f.env.Settle(t)
	tr := f.onlyTrace(t, mainID)
	if got := []string{stepOf(t, tr, "d1").Status, stepOf(t, tr, "d2").Status, stepOf(t, tr, "d3").Status}; !slices.Equal(got, []string{"ok", "ok", "failed"}) {
		t.Fatalf("decision step statuses (plat, own, bad) = %q, want [ok ok failed]", got)
	}

	var auths []string
	for _, r := range decisionRequests(f.llm) {
		auths = append(auths, r.Header.Get("Authorization"))
	}
	slices.Sort(auths)
	if want := []string{"Bearer " + fakellm.Key, "Bearer " + groupKey, "Bearer " + badGroupKey}; !slices.Equal(auths, want) {
		t.Fatalf("decision requests carried %q, want %q", auths, want)
	}

	type keyed struct {
		KeyLast4 *string `json:"key_last4"`
	}
	responses := []*testutil.Resp{
		create, gcreate,
		f.root.Get(t, "/api/root/llm-upstreams").MustStatus(t, http.StatusOK),
		f.root.Get(t, "/api/root/llm-upstreams/"+strconv.FormatInt(platID, 10)).MustStatus(t, http.StatusOK),
		f.owner.Get(t, testutil.GroupPath(f.g.ID, "llm-upstreams")).MustStatus(t, http.StatusOK),
	}
	for _, r := range responses {
		for _, k := range []string{fakellm.Key, groupKey, badGroupKey} {
			if bytes.Contains(r.Body, []byte(k)) {
				t.Errorf("%s %s returns the plaintext key %q: %s", r.Method, r.Path, k, r.Body)
			}
		}
	}
	var p keyed
	create.JSON(t, &p)
	if p.KeyLast4 == nil || *p.KeyLast4 != "0001" {
		t.Errorf("platform key_last4 = %v, want 0001", p.KeyLast4)
	}
	var list struct {
		Items []keyed `json:"items"`
	}
	responses[2].JSON(t, &list)
	if len(list.Items) != 1 || list.Items[0].KeyLast4 == nil || *list.Items[0].KeyLast4 != "0001" {
		t.Errorf("platform list key_last4 = %+v, want [0001]", list.Items)
	}
	var gl struct {
		GroupLLMUpstreams []struct {
			Name     string  `json:"name"`
			KeyLast4 *string `json:"key_last4"`
		} `json:"group_llm_upstreams"`
	}
	responses[4].JSON(t, &gl)
	var got []string
	for _, g := range gl.GroupLLMUpstreams {
		got = append(got, g.Name+":"+deref(g.KeyLast4))
	}
	slices.Sort(got)
	if want := []string{"bad:4242", "own:7777"}; !slices.Equal(got, want) {
		t.Errorf("group key_last4 = %q, want %q", got, want)
	}

	for _, k := range []string{fakellm.Key, groupKey, badGroupKey} {
		if hits := dbContains(t, f, k); len(hits) != 0 {
			t.Errorf("database tables %q hold the plaintext key %q", hits, k)
		}
		if strings.Contains(logs.String(), k) {
			t.Errorf("logs hold the plaintext key %q", k)
		}
	}
	if logs.String() == "" {
		t.Fatal("no log output at trace level; the log check is vacuous")
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// LLM-2: a key's ciphertext is bound to its LLM upstream; moved to another row it does not decrypt.
func TestLLM2_CiphertextBoundToUpstream(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
	a := f.platform(t, "a", fakellm.ProtocolJev)
	b := f.platform(t, "b", fakellm.ProtocolJev)
	bpID := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(b)).Main

	f.push(t, "first")
	f.env.WaitRecords(t, f.g.ID, 1, 5*time.Second)
	if n := len(decisionRequests(f.llm)); n != 1 {
		t.Fatalf("before the swap: %d decision requests, want 1", n)
	}

	ctx := context.Background()
	var rowA store.LLMUpstream
	if err := f.env.DB.WithContext(ctx).Take(&rowA, a.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.env.DB.WithContext(ctx).Model(&store.LLMUpstream{}).Where("id = ?", b.ID).Update("key_ciphertext", rowA.KeyCiphertext).Error; err != nil {
		t.Fatal(err)
	}

	f.push(t, "second")
	f.env.Settle(t)
	if n := len(decisionRequests(f.llm)); n != 1 {
		t.Fatalf("after the swap: %d decision requests, want still 1", n)
	}
	if n := f.countRecords(t); n != 1 {
		t.Fatalf("execution records = %d, want 1", n)
	}
	tr := f.onlyTrace(t, bpID)
	if tr.Outcome != records.OutcomeFailed {
		t.Fatalf("outcome = %q, want failed", tr.Outcome)
	}
	st := stepOf(t, tr, "d1")
	if st.Status != records.StatusFailed || st.Error == nil || *st.Error != (records.StepError{Category: "internal", Reason: "internal"}) {
		t.Fatalf("decision step = %s %+v, want failed internal/internal", st.Status, st.Error)
	}
}

// LLM-3: changing the base URL's host clears the key only when confirmed.
func TestLLM3_HostChangeNeedsConfirmToClearKey(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
	up := f.platform(t, "plat", fakellm.ProtocolJev)
	path := "/api/root/llm-upstreams/" + strconv.FormatInt(up.ID, 10)
	type view struct {
		BaseURL  string  `json:"base_url"`
		HasKey   bool    `json:"has_key"`
		KeyLast4 *string `json:"key_last4"`
	}
	orig := f.llm.JevURL()
	moved := strings.Replace(orig, "127.0.0.1", "localhost", 1)

	f.root.Patch(t, path, map[string]any{"base_url": moved}).MustReason(t, http.StatusConflict, "key_will_be_cleared")
	v := testutil.Do[view](t, f.root, http.MethodGet, path, nil, http.StatusOK)
	if v.BaseURL != orig || !v.HasKey || deref(v.KeyLast4) != "0001" {
		t.Fatalf("after the refused change: %+v, want base_url %s with key 0001", v, orig)
	}

	samePath := orig + "/v2"
	v = testutil.Do[view](t, f.root, http.MethodPatch, path, map[string]any{"base_url": samePath}, http.StatusOK)
	if v.BaseURL != samePath || !v.HasKey || deref(v.KeyLast4) != "0001" {
		t.Fatalf("after a same-host change: %+v, want base_url %s with key 0001", v, samePath)
	}

	v = testutil.Do[view](t, f.root, http.MethodPatch, path, map[string]any{"base_url": moved, "confirm_clear_key": true}, http.StatusOK)
	if v.BaseURL != moved || v.HasKey || v.KeyLast4 != nil {
		t.Fatalf("after the confirmed change: %+v, want base_url %s without key", v, moved)
	}
}

// LLM-4: an invalid group key fails the call with invalid_key and never falls back to the platform key.
func TestLLM4_InvalidGroupKeyDoesNotUsePlatformKey(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
	f.platform(t, "plat", fakellm.ProtocolJev)
	tpl := f.template(t, "tpl", fakellm.ProtocolJev)
	own := f.groupUpstream(t, tpl, "own", badGroupKey)
	bpID := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(bp.Upstream{Group: true, ID: own, ModelID: "jev-latest"})).Main

	f.pushMessage(t, 5001, "加我赚钱")
	f.env.Settle(t)

	reqs := decisionRequests(f.llm)
	if len(reqs) != 1 || reqs[0].Header.Get("Authorization") != "Bearer "+badGroupKey {
		t.Fatalf("decision requests = %d, want 1 with the group key", len(reqs))
	}
	for _, r := range f.llm.Requests() {
		if r.Header.Get("Authorization") == "Bearer "+fakellm.Key {
			t.Fatalf("a request to %s used the platform key", r.Path)
		}
	}
	tr := f.onlyTrace(t, bpID)
	st := stepOf(t, tr, "d1")
	if st.Error == nil || *st.Error != (records.StepError{Category: "upstream", Reason: "invalid_key"}) {
		t.Fatalf("decision step error = %+v, want upstream/invalid_key", st.Error)
	}
	if n := len(f.env.TG.Calls("deleteMessage")); n != 0 {
		t.Fatalf("deleteMessage called %d times, want 0", n)
	}
}

// startupConfig is a valid config for a second app.Run against f's database.
func startupConfig(t *testing.T, f *fixture, key string) *config.Config {
	t.Helper()
	cfg := config.Default()
	cfg.App.PublicURL = f.env.BaseURL
	cfg.App.Listen = "127.0.0.1:0"
	cfg.Telegram.Token = faketg.Token
	cfg.Telegram.APIEndpoint = f.env.TG.URL()
	cfg.Auth.RootIDs = []int64{1}
	if f.env.Miniredis != nil {
		cfg.Valkey.URL = "redis://" + f.env.Miniredis.Addr()
	} else {
		cfg.Valkey.URL = testvalkey.Claim(t)
	}
	cfg.Secrets.Key = key
	cfg.Images.Dir = t.TempDir()
	return cfg
}

const mismatchMsg = `startup error: secrets.key (MADOUMAKI_SECRETS_KEY) does not match the keys stored in the database; restore the original key, or run "madoumaki secrets reset" to clear all stored keys and user bot tokens` + "\n"

// LLM-5: a wrong secrets.key, or ciphertext without the check value, refuses to start with exit code 2.
func TestLLM5_WrongSecretsKeyExits2(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*fixture, string) {
		t.Helper()
		key := testutil.RandomSecretsKey(t)
		f := start(t, testutil.AppOptions{SecretsKey: key}, testutil.GroupOptions{})
		f.platform(t, "plat", fakellm.ProtocolJev)
		return f, key
	}
	run := func(t *testing.T, f *fixture, key string) (int, string) {
		t.Helper()
		var stderr syncBuffer
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := app.Run(ctx, startupConfig(t, f, key), nil, app.Options{DB: f.env.DB, Stderr: &stderr})
		exit, ok := errors.AsType[*app.ExitError](err)
		if !ok {
			t.Fatalf("app.Run = %v, want an ExitError", err)
		}
		return exit.Code, stderr.String()
	}

	t.Run("wrong key", func(t *testing.T) {
		t.Parallel()
		f, _ := setup(t)
		code, stderr := run(t, f, testutil.RandomSecretsKey(t))
		if code != 2 || stderr != mismatchMsg {
			t.Fatalf("exit %d, stderr %q; want 2, %q", code, stderr, mismatchMsg)
		}
	})
	t.Run("ciphertext without check value", func(t *testing.T) {
		t.Parallel()
		f, key := setup(t)
		if err := store.DeleteSetting(context.Background(), f.env.DB, store.SettingSecretsCheck); err != nil {
			t.Fatal(err)
		}
		code, stderr := run(t, f, key)
		if code != 2 || stderr != mismatchMsg {
			t.Fatalf("exit %d, stderr %q; want 2, %q", code, stderr, mismatchMsg)
		}
	})
}

// LLM-6: secrets reset changes nothing without --yes; with it, platform keys, group LLM upstreams and user
// bot tokens are gone and the bot's token is marked invalid (2a322a0).
func TestLLM6_SecretsReset(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
	up := f.platform(t, "plat", fakellm.ProtocolJev)
	tpl := f.template(t, "tpl", fakellm.ProtocolJev)
	f.groupUpstream(t, tpl, "own", groupKey)

	const botToken = "777001:AAuserbottokenuserbottokenuserbot01"
	f.env.TG.RegisterBot(faketg.BotSpec{Token: botToken, ID: 777001, Username: "own_test_bot"})
	f.env.TG.PushBotFatherForward(f.g.Owner, faketg.BotFatherTokenText(botToken))
	if !testutil.Poll(10*time.Second, 20*time.Millisecond, func() bool {
		var n int64
		f.env.DB.Model(&store.UserBot{}).Where("bot_id = ? AND token_ciphertext IS NOT NULL", 777001).Count(&n)
		return n == 1
	}) {
		t.Fatal("user bot was not registered")
	}

	type state struct {
		platformHasKey bool
		groupUpstreams int
		botState       string
	}
	read := func(t *testing.T) state {
		t.Helper()
		var p struct {
			HasKey bool `json:"has_key"`
		}
		f.root.Get(t, "/api/root/llm-upstreams/"+strconv.FormatInt(up.ID, 10)).MustStatus(t, http.StatusOK).JSON(t, &p)
		var g struct {
			GroupLLMUpstreams []struct{} `json:"group_llm_upstreams"`
		}
		f.owner.Get(t, testutil.GroupPath(f.g.ID, "llm-upstreams")).MustStatus(t, http.StatusOK).JSON(t, &g)
		var b struct {
			Items []struct {
				State string `json:"state"`
			} `json:"items"`
		}
		f.owner.Get(t, "/api/my/bots").MustStatus(t, http.StatusOK).JSON(t, &b)
		if len(b.Items) != 1 {
			t.Fatalf("my bots = %d, want 1", len(b.Items))
		}
		return state{p.HasKey, len(g.GroupLLMUpstreams), b.Items[0].State}
	}
	reset := func(t *testing.T, yes bool) string {
		t.Helper()
		var out, errOut syncBuffer
		if err := app.ResetSecrets(context.Background(), config.Default(), yes, app.Options{DB: f.env.DB, Stdout: &out, Stderr: &errOut}); err != nil {
			t.Fatalf("ResetSecrets(yes=%v) = %v; stderr %s", yes, err, errOut.String())
		}
		return out.String()
	}

	if got, want := read(t), (state{true, 1, "ok"}); got != want {
		t.Fatalf("before reset: %+v, want %+v", got, want)
	}
	out := reset(t, false)
	if want := "would clear 1 platform LLM upstream keys, delete 1 group LLM upstreams with their keys, and clear 1 user bot tokens\nnothing changed; run again with --yes to proceed\n"; out != want {
		t.Fatalf("dry reset printed %q, want %q", out, want)
	}
	if got, want := read(t), (state{true, 1, "ok"}); got != want {
		t.Fatalf("after reset without --yes: %+v, want %+v", got, want)
	}
	out = reset(t, true)
	if want := "cleared 1 platform LLM upstream keys, deleted 1 group LLM upstreams with their keys, and cleared 1 user bot tokens\n"; out != want {
		t.Fatalf("reset printed %q, want %q", out, want)
	}
	if got, want := read(t), (state{false, 0, "token_invalid"}); got != want {
		t.Fatalf("after reset --yes: %+v, want %+v", got, want)
	}
	if s, err := store.GetSetting(context.Background(), f.env.DB, store.SettingSecretsCheck); err != nil || s != nil {
		t.Fatalf("secrets check value after reset = %v, %v; want removed", s, err)
	}
}
