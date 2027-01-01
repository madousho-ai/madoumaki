//go:build integration

package quota_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/runner"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

func arrived() chan struct{} { return make(chan struct{}, 1) }

func waitArrival(t *testing.T, ch chan struct{}, what string) time.Time {
	t.Helper()
	select {
	case <-ch:
		return time.Now()
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not reach fakellm", what)
	}
	return time.Time{}
}

// QUO-4: a 429 with Retry-After pauses the whole platform LLM upstream for every group; a 503 only delays
// its own retry; group LLM upstreams never pause each other. Real time, so the bounds are loose.
func TestQUO4_RateLimitPause(t *testing.T) {
	t.Parallel()
	t.Run("429 pauses the other group", func(t *testing.T) {
		t.Parallel()
		f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
		up := f.platform(t, "plat", fakellm.ProtocolJev)
		b := f.serve(t, 11)
		bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(up))
		bp.CommitMain(t, f.env, b.ID, f.env.Login(t, 11).TelegramID, spamChain(up))
		a1, b1 := arrived(), arrived()
		f.llm.Script(fakellm.Step{Status: 429, Header: http.Header{"Retry-After": {"2"}}, Body: busy, Arrived: a1},
			fakellm.Step{Status: 400, Body: busy, Arrived: b1})

		f.pushMessage(t, 5001, "a")
		ta := waitArrival(t, a1, "group A's request")
		f.env.Settle(t)
		f.pushTo(t, b, 6001, "b")
		select {
		case <-b1:
			t.Fatalf("group B's request came %v after group A's 429, want at least 1.5s", time.Since(ta))
		case <-time.After(time.Until(ta.Add(1500 * time.Millisecond))):
		}
		// miniredis only expires keys on FastForward, so the pause would never end on its own; a real Valkey
		// expires it after the 2 seconds.
		if f.env.Miniredis != nil {
			f.env.Miniredis.FastForward(2 * time.Second)
		}
		tb := waitArrival(t, b1, "group B's request")
		if d := tb.Sub(ta); d < 1500*time.Millisecond {
			t.Fatalf("group B's request came %v after group A's 429, want at least 1.5s", d)
		}
	})
	t.Run("503 only delays its own retry", func(t *testing.T) {
		t.Parallel()
		f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
		up := f.platform(t, "plat", fakellm.ProtocolJev)
		f.patchUpstream(t, up.ID, map[string]any{"retry": map[string]any{"timeout_ms": nil, "max_retries": 1, "retry_backoff_ms": nil}})
		b := f.serve(t, 11)
		bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(up))
		bp.CommitMain(t, f.env, b.ID, f.env.Login(t, 11).TelegramID, spamChain(up))
		a1, b1, a2 := arrived(), arrived(), arrived()
		f.llm.Script(fakellm.Step{Status: 503, Header: http.Header{"Retry-After": {"2"}}, Body: busy, Arrived: a1},
			fakellm.Step{Status: 400, Body: busy, Arrived: b1},
			fakellm.Step{Status: 400, Body: busy, Arrived: a2})

		f.pushMessage(t, 5001, "a")
		ta := waitArrival(t, a1, "group A's request")
		f.pushTo(t, b, 6001, "b")
		tb := waitArrival(t, b1, "group B's request")
		ta2 := waitArrival(t, a2, "group A's retry")
		if d := tb.Sub(ta); d >= 1500*time.Millisecond {
			t.Fatalf("group B's request came %v after group A's 503, want under 1.5s", d)
		}
		if d := ta2.Sub(ta); d < 1500*time.Millisecond {
			t.Fatalf("group A's retry came %v after its 503 with Retry-After 2, want at least 1.5s", d)
		}
	})
	t.Run("group upstreams do not pause each other", func(t *testing.T) {
		t.Parallel()
		f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
		tpl := f.template(t, "tpl", fakellm.ProtocolJev)
		ownA := f.groupUpstream(t, tpl, "own", fakellm.Key)
		b := f.serve(t, 11)
		ownerB := f.env.Login(t, 11)
		ownB := ownerB.Post(t, testutil.GroupPath(b.ID, "llm-upstreams"), map[string]any{"template_id": tpl, "name": "own", "key": fakellm.Key}).
			MustStatus(t, http.StatusCreated).ID(t)
		bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(bp.Upstream{Group: true, ID: ownA, ModelID: "jev-latest"}))
		bp.CommitMain(t, f.env, b.ID, ownerB.TelegramID, spamChain(bp.Upstream{Group: true, ID: ownB, ModelID: "jev-latest"}))
		a1, b1 := arrived(), arrived()
		f.llm.Script(fakellm.Step{Status: 429, Header: http.Header{"Retry-After": {"2"}}, Body: busy, Arrived: a1},
			fakellm.Step{Status: 400, Body: busy, Arrived: b1})

		f.pushMessage(t, 5001, "a")
		ta := waitArrival(t, a1, "group A's request")
		f.env.Settle(t)
		f.pushTo(t, b, 6001, "b")
		tb := waitArrival(t, b1, "group B's request")
		if d := tb.Sub(ta); d >= 1500*time.Millisecond {
			t.Fatalf("group B's request came %v after group A's 429, want under 1.5s", d)
		}
	})
}

// inflight sits in front of fakellm, holds every request for hold and records how many were in flight at once.
type inflight struct {
	*httptest.Server

	mu       sync.Mutex
	now, max int
}

func newInflight(t *testing.T, target string, hold time.Duration) *inflight {
	t.Helper()
	u, _ := url.Parse(target)
	rp := httputil.NewSingleHostReverseProxy(u)
	s := &inflight{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.now++
		s.max = max(s.max, s.now)
		s.mu.Unlock()
		select {
		case <-time.After(hold):
		case <-r.Context().Done():
		}
		rp.ServeHTTP(w, r)
		s.mu.Lock()
		s.now--
		s.mu.Unlock()
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *inflight) peak() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.max
}

// QUO-5: max_concurrency 1 keeps one request in flight; waiting too long for the slot fails with
// timeout/limit_wait without a request; a Valkey error fails the call instead of letting it through.
func TestQUO5_ConcurrencyLimit(t *testing.T) {
	t.Parallel()
	limits := func(conc int, perMinute any) map[string]any {
		return map[string]any{"limits": map[string]any{"max_concurrency": conc, "per_minute": perMinute}}
	}
	t.Run("one in flight", func(t *testing.T) {
		t.Parallel()
		llm := fakellm.New(t)
		front := newInflight(t, llm.URL, 300*time.Millisecond)
		f := start(t, testutil.AppOptions{LLM: llm, ExtraLLMHosts: []string{front.Listener.Addr().String()}}, testutil.GroupOptions{})
		id, preset := f.env.PlatformUpstream(t, "plat", fakellm.ProtocolJev, front.URL+"/jev", fakellm.Key, "jev-latest")
		f.patchUpstream(t, id, limits(1, nil))
		bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(bp.Platform(id, preset)))

		f.pushMessage(t, 5001, "one")
		f.pushMessage(t, 5002, "two")
		f.env.WaitRecords(t, f.g.ID, 2, 10*time.Second)
		if n := len(decisionRequests(f.llm)); n != 2 {
			t.Fatalf("decision requests = %d, want 2", n)
		}
		if p := front.peak(); p != 1 {
			t.Fatalf("at most %d requests were in flight, want 1", p)
		}
	})
	t.Run("limit wait", func(t *testing.T) {
		t.Parallel()
		f := start(t, testutil.AppOptions{TuneRunner: func(o *runner.Options) { o.TaskTimeout = time.Second }}, testutil.GroupOptions{})
		up := f.platform(t, "plat", fakellm.ProtocolJev)
		f.patchUpstream(t, up.ID, limits(1, nil))
		bpID := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(up)).Main
		if err := f.env.Valkey.Set(context.Background(), kv.LLMSlotKey(up.ID, 1), "held by the test", time.Minute).Err(); err != nil {
			t.Fatal(err)
		}

		f.pushMessage(t, 5001, "one")
		f.env.Settle(t)
		failedWith(t, f.onlyTrace(t, bpID), "d1", records.StepError{Category: "timeout", Reason: "limit_wait"})
		if n := len(f.llm.Requests()); n != 0 {
			t.Fatalf("fakellm requests = %d, want 0", n)
		}
		if n := len(f.usage(t)); n != 0 {
			t.Fatalf("usage rows = %d, want 0", n)
		}
	})
	t.Run("valkey error does not bypass", func(t *testing.T) {
		t.Parallel()
		f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
		up := f.platform(t, "plat", fakellm.ProtocolJev)
		f.patchUpstream(t, up.ID, limits(1, 100))
		bpID := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(up)).Main
		// A rate counter of the wrong type makes the gate script fail the way an unreachable Valkey does, while
		// the task queue on the same Valkey keeps working.
		if err := f.env.Valkey.HSet(context.Background(), kv.LLMRateKey(up.ID), "x", "y").Err(); err != nil {
			t.Fatal(err)
		}

		f.pushMessage(t, 5001, "one")
		f.env.Settle(t)
		failedWith(t, f.onlyTrace(t, bpID), "d1", records.StepError{Category: "internal", Reason: "internal"})
		if n := len(f.llm.Requests()); n != 0 {
			t.Fatalf("fakellm requests = %d, want 0", n)
		}
		if n := len(f.env.TG.Calls("deleteMessage")); n != 0 {
			t.Fatalf("deleteMessage calls = %d, want 0", n)
		}
	})
}
