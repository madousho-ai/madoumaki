//go:build integration

package examples_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

const (
	ownerID  = int64(10)
	adminID  = int64(11)
	memberID = int64(42)

	waitFor = 10 * time.Second
)

// The example users download from the docs site; read where it is shipped, so the test follows the file.
var antispamFacts = filepath.Join("..", "..", "..", "docs", "public", "examples", "antispam-facts.madoumaki.json")

type fixture struct {
	*testutil.AppEnv

	LLM   *fakellm.Server
	Group testutil.ServedGroup
	Owner *testutil.Client
	// Jev and OpenAI are the platform upstreams a user picks for the decision nodes of each protocol.
	Jev, JevPreset       int64
	OpenAI, OpenAIPreset int64
}

// start runs an app with a fresh served supergroup (owner 10, admin 11, member 42) and one platform
// upstream of each protocol the example's decision nodes name.
func start(t *testing.T) *fixture {
	t.Helper()
	llm := fakellm.New(t)
	env := testutil.StartApp(t, testutil.AppOptions{LLM: llm})
	f := &fixture{AppEnv: env, LLM: llm}
	f.Jev, f.JevPreset = env.PlatformUpstream(t, "Jev", fakellm.ProtocolJev, llm.JevURL(), fakellm.Key, "jev-latest")
	f.OpenAI, f.OpenAIPreset = env.PlatformUpstream(t, "OpenAI", fakellm.ProtocolOpenAI, llm.OpenAIURL(), fakellm.Key, "gpt-test")
	f.Group = env.ServeGroup(t, testutil.GroupOptions{Owner: ownerID, Admins: []int64{adminID}, Members: []int64{memberID}})
	f.Owner = env.Login(t, ownerID)
	return f
}

func (f *fixture) path(rest ...string) string { return testutil.GroupPath(f.Group.ID, rest...) }

// readBundle reads a bundle file the way the import dialog does, except that a field the server's
// Bundle does not know fails the test: the example must be a file an export could have written.
func readBundle(t *testing.T, path string) blueprint.Bundle {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var b blueprint.Bundle
	if err := dec.Decode(&b); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return b
}

// ---- import, the way web/src/blueprint/import does it ----

type bundleRef struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

type wsBlueprint struct {
	Name        string          `json:"name"`
	Folder      *string         `json:"folder"`
	Description *string         `json:"description,omitempty"`
	Bundle      *bundleRef      `json:"bundle,omitempty"`
	Graph       blueprint.Graph `json:"graph"`
}

type workspace struct {
	Base       *int64                 `json:"base"`
	Blueprints map[string]wsBlueprint `json:"blueprints"`
	Deleted    []string               `json:"deleted"`
	Folders    map[string]string      `json:"folders"`
}

type commitReq struct {
	workspace

	Message string `json:"message"`
}

type previewReq struct {
	BundleID    string   `json:"bundle_id"`
	Keys        []string `json:"keys"`
	KVKeys      []string `json:"kv_keys"`
	KVTemplates []string `json:"kv_templates"`
}

type importedItem struct {
	BundleKey string `json:"bundle_key"`
	ID        int64  `json:"id"`
	Key       string `json:"key"`
	Name      string `json:"name"`
}

type previewAnswer struct {
	KVCollisions []string       `json:"kv_collisions"`
	Imported     []importedItem `json:"imported"`
}

// previewBody is session.ts previewBody: the bundle's keys, and the key of every KV node, a key with {{
// as a template.
func previewBody(t *testing.T, b blueprint.Bundle) previewReq {
	t.Helper()
	req := previewReq{BundleID: b.ID, Keys: []string{}, KVKeys: []string{}, KVTemplates: []string{}}
	graphs := []blueprint.Graph{}
	for _, s := range b.Blueprints {
		req.Keys = append(req.Keys, s.Key)
		graphs = append(graphs, s.Graph)
	}
	if b.Fragment != nil {
		graphs = append(graphs, b.Fragment.Graph)
	}
	seen := map[string]bool{}
	for _, g := range graphs {
		for _, n := range g.Nodes {
			if n.Kind != nodes.KindKVRead && n.Kind != nodes.KindKVWrite {
				continue
			}
			var c struct {
				Key string `json:"key"`
			}
			if err := json.Unmarshal(n.Config, &c); err != nil {
				t.Fatalf("node %s config: %v", n.ID, err)
			}
			if c.Key == "" || seen[c.Key] {
				continue
			}
			seen[c.Key] = true
			if strings.Contains(c.Key, "{{") {
				req.KVTemplates = append(req.KVTemplates, c.Key)
			} else {
				req.KVKeys = append(req.KVKeys, c.Key)
			}
		}
	}
	return req
}

// importFragment is what the import dialog leaves in the workspace of a group with no commit yet,
// once the user placed the fragment, picked an LLM upstream and model for every decision node and
// connected the message event source to entry: each sub blueprint under a new key with its bundle
// ref, call nodes pointing at the new keys, fragment nodes on the main canvas under new IDs.
// keys maps bundle keys to the new keys, ids fragment node IDs to the new IDs.
func (f *fixture) importFragment(t *testing.T, b blueprint.Bundle, keys, ids map[string]string, entry string) workspace {
	t.Helper()
	w := workspace{Blueprints: map[string]wsBlueprint{}, Deleted: []string{}, Folders: map[string]string{}}
	for _, s := range b.Blueprints {
		d := s.Description
		w.Blueprints[keys[s.Key]] = wsBlueprint{Name: s.Name, Description: &d, Bundle: &bundleRef{ID: b.ID, Key: s.Key},
			Graph: f.pickUpstreams(t, rekey(t, s.Graph, keys))}
	}
	main := blueprint.NewMainGraph()
	frag := f.pickUpstreams(t, rekey(t, b.Fragment.Graph, keys))
	for _, n := range frag.Nodes {
		n.ID = ids[n.ID]
		main.Nodes = append(main.Nodes, n)
	}
	for _, e := range frag.Edges {
		main.Edges = append(main.Edges, blueprint.Edge{From: ids[e.From], Port: e.Port, To: ids[e.To]})
	}
	main.Edges = append(main.Edges, blueprint.Edge{From: blueprint.SourceNodeID(nodes.EventMessage), Port: nodes.PortOut, To: ids[entry]})
	w.Blueprints[blueprint.MainKey] = wsBlueprint{Name: blueprint.DefaultMainName, Graph: main}
	return w
}

// rekey points call nodes at the new keys of the sub blueprints they call.
func rekey(t *testing.T, g blueprint.Graph, keys map[string]string) blueprint.Graph {
	t.Helper()
	return editConfigs(t, g, func(n blueprint.GraphNode, cfg map[string]any) {
		if n.Kind != nodes.KindCallBlueprint {
			return
		}
		// Like session.ts rekey, a call of a key the bundle does not have is left for the check to report.
		if to, ok := keys[cfg["blueprint"].(string)]; ok {
			cfg["blueprint"] = to
		}
	})
}

// pickUpstreams gives every decision node the platform upstream of the protocol the file names, and
// its model preset.
func (f *fixture) pickUpstreams(t *testing.T, g blueprint.Graph) blueprint.Graph {
	t.Helper()
	return editConfigs(t, g, func(n blueprint.GraphNode, cfg map[string]any) {
		if n.Kind != nodes.KindDecision {
			return
		}
		var id, preset int64
		switch cfg["protocol"] {
		case fakellm.ProtocolJev:
			id, preset = f.Jev, f.JevPreset
		case fakellm.ProtocolOpenAI:
			id, preset = f.OpenAI, f.OpenAIPreset
		default:
			t.Fatalf("decision node %s names protocol %v", n.ID, cfg["protocol"])
		}
		cfg["llm_upstream"] = map[string]any{"kind": nodes.UpstreamPlatform, "id": id}
		cfg["model"] = map[string]any{"preset_id": preset}
	})
}

func editConfigs(t *testing.T, g blueprint.Graph, edit func(blueprint.GraphNode, map[string]any)) blueprint.Graph {
	t.Helper()
	out := g
	out.Nodes = make([]blueprint.GraphNode, len(g.Nodes))
	for i, n := range g.Nodes {
		if len(n.Config) > 0 {
			var cfg map[string]any
			if err := json.Unmarshal(n.Config, &cfg); err != nil {
				t.Fatalf("node %s config: %v", n.ID, err)
			}
			edit(n, cfg)
			raw, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			n.Config = raw
		}
		out.Nodes[i] = n
	}
	return out
}

// ---- check and commit answers ----

type problem struct {
	Location string `json:"location"`
	Code     string `json:"code"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Param    string `json:"param,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type issues struct {
	Errors   []problem `json:"errors"`
	Warnings []problem `json:"warnings"`
}

type turnedOff struct {
	NodeID string `json:"node_id"`
	Field  string `json:"field"`
}

type checkAnswer struct {
	Blueprints map[string]issues `json:"blueprints"`
}

type commitAnswer struct {
	Commit *struct {
		ID int64 `json:"id"`
	} `json:"commit"`
	TurnedOff map[string][]turnedOff `json:"turned_off"`
	Issues    map[string]issues      `json:"issues"`
}

// ---- Telegram ----

var msgSeq atomic.Int64

// say pushes a text message into the group and returns its message ID.
func (f *fixture) say(from int64, text string) int {
	id := int(900000 + msgSeq.Add(1))
	f.TG.PushGroupMessage(f.Group.ChatID, models.Message{ID: id, From: &models.User{ID: from, FirstName: "u" + strconv.FormatInt(from, 10)}, Text: text})
	return id
}

type recordView struct {
	ID      int64    `json:"id"`
	Labels  []string `json:"labels"`
	Summary struct {
		Answers []records.AnswerSummary `json:"answers"`
	} `json:"summary"`
}

func (f *fixture) record(t *testing.T, id int64) recordView {
	t.Helper()
	return testutil.Do[recordView](t, f.Owner, http.MethodGet, f.path("records", strconv.FormatInt(id, 10)), nil, http.StatusOK)
}
