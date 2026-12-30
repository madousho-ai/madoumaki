//go:build integration

package data_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

// DATA-7: a downloaded blueprint keeps the decision's protocol but not its LLM upstream or model,
// clears the selected DM recipients and keeps only mentions by username. 🔁 (a bundle after the
// blueprint overhaul).
func TestDATA7_BlueprintFileStripsGroupConfig(t *testing.T) {
	t.Parallel()
	llm := fakellm.New(t)
	const admin = int64(7000000123)
	e := start(t, testutil.AppOptions{LLM: llm}, testutil.GroupOptions{Admins: []int64{admin}})
	tplID := e.Root(t).Post(t, "/api/root/llm-upstream-templates", map[string]any{"name": "tpl", "protocol": fakellm.ProtocolJev, "base_url": llm.JevURL()}).
		MustStatus(t, http.StatusCreated).ID(t)
	upID := e.Owner.Post(t, testutil.GroupPath(e.G.ID, "llm-upstreams"), map[string]any{"template_id": tplID, "name": "dl-upstream-Wq5", "key": "byok-key-1234"}).
		MustStatus(t, http.StatusCreated).ID(t)
	g := bp.Chain(bp.Message,
		bp.Decision(bp.Upstream{Group: true, ID: upID, ModelID: "dl-model-Pz8"}, bp.YesNo("spam", "垃圾?")),
		bp.SendMessage("警告", 0).Set("mentions", []any{map[string]any{"id": admin}, map[string]any{"username": "fixeduserx"}}),
		bp.DMAdmins(nodes.DMToSelected, "私聊", admin),
		bp.Record())
	bpID := e.CreateBlueprint(t, e.Owner, e.G.ID, "下载", g)
	stored := e.Owner.Get(t, testutil.GroupPath(e.G.ID, "blueprints", id(bpID))).MustStatus(t, http.StatusOK)
	mustContain(t, "stored blueprint", string(stored.Body), "dl-model-Pz8", "7000000123", `"llm_upstream"`)

	r := e.Owner.Get(t, testutil.GroupPath(e.G.ID, "blueprints", id(bpID), "file")).MustStatus(t, http.StatusOK)
	for _, s := range []string{"dl-upstream-Wq5", "dl-model-Pz8", "7000000123", `"llm_upstream"`} {
		if strings.Contains(string(r.Body), s) {
			t.Errorf("blueprint file contains %q: %s", s, r.Body)
		}
	}
	var f struct {
		Format     string `json:"format"`
		Version    int    `json:"version"`
		Blueprints []struct {
			Name  string `json:"name"`
			Graph struct {
				Nodes []struct {
					Kind   string                     `json:"kind"`
					Config map[string]json.RawMessage `json:"config"`
				} `json:"nodes"`
			} `json:"graph"`
		} `json:"blueprints"`
	}
	r.JSON(t, &f)
	if f.Format != "madoumaki.blueprints" || f.Version != 1 || len(f.Blueprints) != 1 || f.Blueprints[0].Name != "下载" {
		t.Fatalf("file = %s, want format madoumaki.blueprints, version 1, one blueprint 下载", r.Body)
	}
	byKind := map[string]map[string]json.RawMessage{}
	for _, n := range f.Blueprints[0].Graph.Nodes {
		byKind[n.Kind] = n.Config
	}
	dec := byKind[nodes.KindDecision]
	if _, ok := dec["llm_upstream"]; ok {
		t.Errorf("decision config keeps llm_upstream: %v", dec)
	}
	if _, ok := dec["model"]; ok {
		t.Errorf("decision config keeps model: %v", dec)
	}
	if got := string(dec["protocol"]); got != `"jev"` {
		t.Errorf("decision protocol = %s, want \"jev\"", got)
	}
	if got := string(byKind[nodes.KindDMAdmins]["selected"]); got != "[]" {
		t.Errorf("dm_admins selected = %s, want []", got)
	}
	if got := string(byKind[nodes.KindSendMessage]["mentions"]); got != `[{"username":"fixeduserx"}]` {
		t.Errorf("send_message mentions = %s, want only the username one", got)
	}
}

func mustContain(t *testing.T, where, s string, wanted ...string) {
	t.Helper()
	for _, x := range wanted {
		if !strings.Contains(s, x) {
			t.Errorf("%s does not contain %q", where, x)
		}
	}
}
