//go:build integration

package llm_test

import (
	"net/http"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

const admin = int64(20)

// LLM-7: group admins manage group LLM upstreams only after the owner turns delegation on.
func TestLLM7_DelegationGatesAdmins(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{}, testutil.GroupOptions{Admins: []int64{admin}})
	tpl := f.template(t, "tpl", fakellm.ProtocolJev)
	own := f.groupUpstream(t, tpl, "own", groupKey)
	ad := f.env.Login(t, admin)
	base := testutil.GroupPath(f.g.ID, "llm-upstreams")
	item := base + "/" + strconv.FormatInt(own, 10)

	ad.Get(t, base).MustStatus(t, http.StatusOK)
	ad.Post(t, base, map[string]any{"template_id": tpl, "name": "by-admin", "key": groupKey}).MustStatus(t, http.StatusForbidden)
	ad.Patch(t, item, map[string]any{"name": "renamed"}).MustStatus(t, http.StatusForbidden)
	ad.Post(t, item+"/test", nil).MustStatus(t, http.StatusForbidden)
	ad.Delete(t, item).MustStatus(t, http.StatusForbidden)
	ad.Put(t, testutil.GroupPath(f.g.ID, "llm-upstream-delegation"), map[string]any{"enabled": true}).MustStatus(t, http.StatusForbidden)

	var d struct {
		Enabled bool `json:"enabled"`
	}
	f.owner.Put(t, testutil.GroupPath(f.g.ID, "llm-upstream-delegation"), map[string]any{"enabled": true}).MustStatus(t, http.StatusOK).JSON(t, &d)
	if !d.Enabled {
		t.Fatal("delegation response enabled=false, want true")
	}
	ad.Post(t, base, map[string]any{"template_id": tpl, "name": "by-admin", "key": groupKey}).MustStatus(t, http.StatusCreated)
	ad.Patch(t, item, map[string]any{"name": "renamed"}).MustStatus(t, http.StatusOK)
	ad.Delete(t, item).MustStatus(t, http.StatusNoContent)

	f.owner.Put(t, testutil.GroupPath(f.g.ID, "llm-upstream-delegation"), map[string]any{"enabled": false}).MustStatus(t, http.StatusOK)
	ad.Post(t, base, map[string]any{"template_id": tpl, "name": "again", "key": groupKey}).MustStatus(t, http.StatusForbidden)
}

func groupUpstreamCount(t *testing.T, f *fixture) int {
	t.Helper()
	var v struct {
		GroupLLMUpstreams     []struct{} `json:"group_llm_upstreams"`
		GroupLLMUpstreamCount int        `json:"group_llm_upstream_count"`
		GroupLLMUpstreamLimit int        `json:"group_llm_upstream_limit"`
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "llm-upstreams")).MustStatus(t, http.StatusOK).JSON(t, &v)
	if v.GroupLLMUpstreamLimit != 10 || v.GroupLLMUpstreamCount != len(v.GroupLLMUpstreams) {
		t.Fatalf("limit %d, count %d for %d items; want limit 10 and a matching count", v.GroupLLMUpstreamLimit, v.GroupLLMUpstreamCount, len(v.GroupLLMUpstreams))
	}
	return v.GroupLLMUpstreamCount
}

// LLM-8: at most 10 group LLM upstreams, also under concurrent creates (must run on PostgreSQL too).
func TestLLM8_GroupUpstreamLimit(t *testing.T) {
	t.Parallel()
	t.Run("sequential", func(t *testing.T) {
		t.Parallel()
		f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
		tpl := f.template(t, "tpl", fakellm.ProtocolJev)
		for i := range 10 {
			f.groupUpstream(t, tpl, "u"+strconv.Itoa(i), groupKey)
		}
		f.owner.Post(t, testutil.GroupPath(f.g.ID, "llm-upstreams"), map[string]any{"template_id": tpl, "name": "u10", "key": groupKey}).
			MustReason(t, http.StatusConflict, "limit_reached")
		if n := groupUpstreamCount(t, f); n != 10 {
			t.Fatalf("group LLM upstreams = %d, want 10", n)
		}
	})
	t.Run("concurrent", func(t *testing.T) {
		t.Parallel()
		f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
		tpl := f.template(t, "tpl", fakellm.ProtocolJev)
		for i := range 8 {
			f.groupUpstream(t, tpl, "u"+strconv.Itoa(i), groupKey)
		}
		const n = 6
		results := make([]string, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				r := f.owner.Post(t, testutil.GroupPath(f.g.ID, "llm-upstreams"), map[string]any{"template_id": tpl, "name": "c" + strconv.Itoa(i), "key": groupKey})
				results[i] = strconv.Itoa(r.Status) + " " + r.Reason
			})
		}
		wg.Wait()
		slices.Sort(results)
		want := []string{"201 ", "201 ", "409 limit_reached", "409 limit_reached", "409 limit_reached", "409 limit_reached"}
		if !slices.Equal(results, want) {
			t.Fatalf("concurrent creates = %q, want %q", results, want)
		}
		if n := groupUpstreamCount(t, f); n != 10 {
			t.Fatalf("group LLM upstreams = %d, want 10", n)
		}
	})
}

// LLM-9: duplicate names, deleting what is in use, and protected extra params.
func TestLLM9_ConflictsAndProtectedParams(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
	f.platform(t, "plat", fakellm.ProtocolJev)
	f.root.Post(t, "/api/root/llm-upstreams", map[string]any{"name": "plat", "protocol": fakellm.ProtocolJev, "base_url": f.llm.JevURL()}).
		MustReason(t, http.StatusConflict, "name_taken")

	tpl := f.template(t, "tpl", fakellm.ProtocolJev)
	f.root.Post(t, "/api/root/llm-upstream-templates", map[string]any{"name": "tpl", "protocol": fakellm.ProtocolJev, "base_url": f.llm.JevURL()}).
		MustReason(t, http.StatusConflict, "name_taken")
	own := f.groupUpstream(t, tpl, "own", groupKey)
	f.owner.Post(t, testutil.GroupPath(f.g.ID, "llm-upstreams"), map[string]any{"template_id": tpl, "name": "own", "key": groupKey}).
		MustReason(t, http.StatusConflict, "name_taken")

	f.root.Delete(t, "/api/root/llm-upstream-templates/"+strconv.FormatInt(tpl, 10)).MustReason(t, http.StatusConflict, "template_in_use")

	bpID := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(bp.Upstream{Group: true, ID: own, ModelID: "jev-latest"})).Main
	r := f.owner.Delete(t, testutil.GroupPath(f.g.ID, "llm-upstreams", strconv.FormatInt(own, 10))).MustReason(t, http.StatusConflict, "in_use")
	if got, want := fieldErrors(t, r), []string{"blueprints/" + strconv.FormatInt(bpID, 10) + "/nodes/d1=主蓝图 / d1"}; !slices.Equal(got, want) {
		t.Fatalf("in_use errors = %q, want %q", got, want)
	}
	if n := groupUpstreamCount(t, f); n != 1 {
		t.Fatalf("group LLM upstreams after refused delete = %d, want 1", n)
	}

	oai := f.platform(t, "oai", fakellm.ProtocolOpenAI)
	r = f.root.Post(t, "/api/root/llm-upstreams/"+strconv.FormatInt(oai.ID, 10)+"/presets",
		map[string]any{"display_name": "x", "model_id": "gpt-test", "extra_params": `{"model":"other"}`}).
		MustReason(t, http.StatusUnprocessableEntity, "invalid_input")
	if got, want := fieldErrors(t, r), []string{"body.extra_params.model=protected_field"}; !slices.Equal(got, want) {
		t.Fatalf("extra_params errors = %q, want %q", got, want)
	}
}

// LLM-10: Root's group_custom_base_url switch gates creating, and using, group LLM upstreams with their own
// base URL (84858b4).
func TestLLM10_CustomBaseURLSwitch(t *testing.T) {
	t.Parallel()
	f := start(t, testutil.AppOptions{}, testutil.GroupOptions{})
	f.llm.SetKeys(fakellm.Key, groupKey)
	body := map[string]any{"protocol": fakellm.ProtocolJev, "base_url": f.llm.JevURL(), "name": "own", "key": groupKey}
	base := testutil.GroupPath(f.g.ID, "llm-upstreams")

	r := f.owner.Post(t, base, body).MustReason(t, http.StatusUnprocessableEntity, "invalid_input")
	if got, want := fieldErrors(t, r), []string{"body.base_url=custom_not_allowed"}; !slices.Equal(got, want) {
		t.Fatalf("errors = %q, want %q", got, want)
	}

	f.root.Put(t, "/api/root/llm-upstream-settings", map[string]any{"group_custom_base_url": true}).MustStatus(t, http.StatusOK)
	own := f.owner.Post(t, base, body).MustStatus(t, http.StatusCreated).ID(t)
	bpID := bp.CommitMain(t, f.env, f.g.ID, f.owner.TelegramID, spamChain(bp.Upstream{Group: true, ID: own, ModelID: "jev-latest"})).Main
	f.push(t, "first")
	f.env.WaitRecords(t, f.g.ID, 1, 5*time.Second)
	reqs := decisionRequests(f.llm)
	if len(reqs) != 1 || reqs[0].Header.Get("Authorization") != "Bearer "+groupKey {
		t.Fatalf("decision requests = %d, want 1 with the group key", len(reqs))
	}

	f.root.Put(t, "/api/root/llm-upstream-settings", map[string]any{"group_custom_base_url": false}).MustStatus(t, http.StatusOK)
	var list struct {
		GroupLLMUpstreams []struct {
			ID             int64   `json:"id"`
			Usable         bool    `json:"usable"`
			UnusableReason *string `json:"unusable_reason"`
		} `json:"group_llm_upstreams"`
	}
	f.owner.Get(t, base).MustStatus(t, http.StatusOK).JSON(t, &list)
	if len(list.GroupLLMUpstreams) != 1 || list.GroupLLMUpstreams[0].ID != own || list.GroupLLMUpstreams[0].Usable ||
		deref(list.GroupLLMUpstreams[0].UnusableReason) != "custom_base_url_disabled" {
		t.Fatalf("group LLM upstreams = %+v, want %d listed, unusable custom_base_url_disabled", list.GroupLLMUpstreams, own)
	}
	f.push(t, "second")
	f.env.Settle(t)
	if n := len(decisionRequests(f.llm)); n != 1 {
		t.Fatalf("decision requests after switching off = %d, want still 1", n)
	}
	st := stepOf(t, f.onlyTrace(t, bpID), "d1")
	if st.Error == nil || *st.Error != (records.StepError{Category: "unavailable", Reason: "custom_base_url_disabled"}) {
		t.Fatalf("decision step error = %+v, want unavailable/custom_base_url_disabled", st.Error)
	}
}
