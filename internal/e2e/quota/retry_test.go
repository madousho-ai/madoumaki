//go:build integration

package quota_test

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

func retrying(c *config.Config) {
	c.LLM.MaxRetries = 2
	c.LLM.RetryBackoff = 100 * time.Millisecond
}

const busy = `{"error":{"message":"busy"}}`

// QUO-1: with 2 retries, 503, 503, 200 is 3 requests and one success; the quota counts only the success.
func TestQUO1_RetryThenSucceed(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{Configure: retrying}, testutil.GroupOptions{})
	up := f.platform(t, "plat", fakellm.ProtocolJev)
	f.patchUpstream(t, up.ID, map[string]any{"quota": callsQuota("week", 10)})
	bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(up))
	f.llm.Script(fakellm.Step{Status: 503, Body: busy}, fakellm.Step{Status: 503, Body: busy})

	f.pushMessage(t, 5001, "加我赚钱")
	rs := f.env.WaitRecords(t, f.g.ID, 1, 5*time.Second)
	f.env.Settle(t)

	if n := len(decisionRequests(f.llm)); n != 3 {
		t.Fatalf("decision requests = %d, want 3", n)
	}
	d := stepOf(t, f.recordTrace(t, rs[0].ID), "d1").Decision
	if got, want := attemptsOf(d), []string{"upstream_error", "upstream_error", "ok"}; !slices.Equal(got, want) {
		t.Fatalf("attempts = %q, want %q", got, want)
	}
	if d.Requests != 3 {
		t.Fatalf("decision requests in trace = %d, want 3", d.Requests)
	}
	if dels := f.env.TG.Calls("deleteMessage"); len(dels) != 1 || dels[0].Params["message_id"] != "5001" {
		t.Fatalf("deleteMessage calls = %+v, want one for 5001", dels)
	}
	if got, want := outcomes(f.usage(t)), []string{"upstream_error", "upstream_error", "ok"}; !slices.Equal(got, want) {
		t.Fatalf("usage outcomes = %q, want %q", got, want)
	}
	var v struct {
		Platform []struct {
			Quota *struct {
				Limit *int64 `json:"limit"`
				Used  int64  `json:"used"`
			} `json:"quota"`
		} `json:"platform_llm_upstreams"`
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "llm-upstreams")).MustStatus(t, http.StatusOK).JSON(t, &v)
	if len(v.Platform) != 1 || v.Platform[0].Quota == nil || v.Platform[0].Quota.Used != 1 || deref64(v.Platform[0].Quota.Limit) != 10 {
		t.Fatalf("group quota view = %+v, want used 1 of 10", v.Platform)
	}
}

func deref64(p *int64) int64 {
	if p == nil {
		return -999
	}
	return *p
}

// QUO-2: 401 and 400 are not retried; the following actions do not run.
func TestQUO2_NoRetryOnClientErrors(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		status int
		reason string
	}{{401, "invalid_key"}, {400, "bad_request"}} {
		t.Run(c.reason, func(t *testing.T) {
			t.Parallel()
			f := start(t, testutil.AppOptions{Configure: retrying}, testutil.GroupOptions{})
			bpID := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(f.platform(t, "plat", fakellm.ProtocolJev))).Main
			f.llm.Script(fakellm.Step{Status: c.status, Body: busy})

			f.pushMessage(t, 5001, "加我赚钱")
			f.env.Settle(t)

			if n := len(decisionRequests(f.llm)); n != 1 {
				t.Fatalf("decision requests = %d, want 1", n)
			}
			st := failedWith(t, f.onlyTrace(t, bpID), "d1", records.StepError{Category: "upstream", Reason: c.reason})
			if got, want := attemptsOf(st.Decision), []string{c.reason}; !slices.Equal(got, want) {
				t.Fatalf("attempts = %q, want %q", got, want)
			}
			if n := len(f.env.TG.Calls("deleteMessage")); n != 0 {
				t.Fatalf("deleteMessage calls = %d, want 0", n)
			}
			if n := f.countRecords(t); n != 0 {
				t.Fatalf("execution records = %d, want 0", n)
			}
		})
	}
}

// QUO-3: three 503s stop as retries_exhausted; a first 429 asking for an hour stops as wait_exceeds_deadline.
func TestQUO3_RetryStops(t *testing.T) {
	t.Parallel()
	t.Run("retries exhausted", func(t *testing.T) {
		t.Parallel()
		f := start(t, testutil.AppOptions{Configure: retrying}, testutil.GroupOptions{})
		bpID := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(f.platform(t, "plat", fakellm.ProtocolJev))).Main
		f.llm.Script(fakellm.Step{Status: 503, Body: busy}, fakellm.Step{Status: 503, Body: busy}, fakellm.Step{Status: 503, Body: busy})

		f.pushMessage(t, 5001, "加我赚钱")
		f.env.Settle(t)

		if n := len(decisionRequests(f.llm)); n != 3 {
			t.Fatalf("decision requests = %d, want 3", n)
		}
		st := failedWith(t, f.onlyTrace(t, bpID), "d1", records.StepError{Category: "upstream", Reason: "upstream_error"})
		if got, want := attemptsOf(st.Decision), []string{"upstream_error", "upstream_error", "upstream_error/retries_exhausted"}; !slices.Equal(got, want) {
			t.Fatalf("attempts = %q, want %q", got, want)
		}
		if n := len(f.env.TG.Calls("deleteMessage")); n != 0 {
			t.Fatalf("deleteMessage calls = %d, want 0", n)
		}
	})
	t.Run("wait exceeds deadline", func(t *testing.T) {
		t.Parallel()
		f := start(t, testutil.AppOptions{Configure: retrying}, testutil.GroupOptions{})
		bpID := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(f.platform(t, "plat", fakellm.ProtocolJev))).Main
		f.llm.Script(fakellm.Step{Status: 429, Header: http.Header{"Retry-After": {"3600"}}, Body: busy})

		f.pushMessage(t, 5001, "加我赚钱")
		f.env.Settle(t)

		if n := len(decisionRequests(f.llm)); n != 1 {
			t.Fatalf("decision requests = %d, want 1", n)
		}
		st := failedWith(t, f.onlyTrace(t, bpID), "d1", records.StepError{Category: "upstream", Reason: "rate_limited"})
		if got, want := attemptsOf(st.Decision), []string{"rate_limited/wait_exceeds_deadline"}; !slices.Equal(got, want) {
			t.Fatalf("attempts = %q, want %q", got, want)
		}
		if ra := st.Decision.Attempts[0].RetryAfterMS; ra == nil || *ra != 3600000 {
			t.Fatalf("retry_after_ms = %v, want 3600000", ra)
		}
		if n := len(f.env.TG.Calls("deleteMessage")); n != 0 {
			t.Fatalf("deleteMessage calls = %d, want 0", n)
		}
	})
}
