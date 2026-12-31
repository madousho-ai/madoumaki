//go:build integration

package bundle_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// US8 (T140, T141): bundles (research R24, contracts/http-ui.md POST /blueprint-export and
// /blueprint-import-preview, H9–H12). Export reads one commit; import happens in the browser and reaches
// the server as an ordinary commit whose new blueprints carry {bundle: {id, key}}.

const (
	ownerID  = int64(10)
	adminID  = int64(11)
	memberID = int64(42)

	recordWait = 10 * time.Second
)

// t0 is where the blueprint service's clock starts in every test.
var t0 = time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)

type fixture struct {
	*testutil.AppEnv

	Clock  *testutil.FrozenClock
	Group  testutil.ServedGroup
	Owner  *testutil.Client
	Admin  *testutil.Client
	Member *testutil.Client
}

// start runs an app with a served supergroup (owner 10, admin 11, member 42) whose blueprint service
// runs on a frozen clock at t0; tune may change the app options before the app starts.
func start(t *testing.T, tune func(*testutil.AppOptions)) *fixture {
	t.Helper()
	clk := testutil.NewFrozenClock(t0)
	opts := testutil.AppOptions{}
	if tune != nil {
		tune(&opts)
	}
	prev := opts.TuneBlueprint
	opts.TuneBlueprint = func(o *blueprint.Options) {
		if prev != nil {
			prev(o)
		}
		o.Clock = clk.Now
	}
	env := testutil.StartApp(t, opts)
	g := env.ServeGroup(t, testutil.GroupOptions{Owner: ownerID, Admins: []int64{adminID}, Members: []int64{memberID}})
	return &fixture{
		AppEnv: env, Clock: clk, Group: g,
		Owner: env.Login(t, ownerID), Admin: env.Login(t, adminID), Member: env.Login(t, memberID),
	}
}

func (f *fixture) path(rest ...string) string { return testutil.GroupPath(f.Group.ID, rest...) }

func idStr(n int64) string { return strconv.FormatInt(n, 10) }

func ptr[T any](v T) *T { return &v }

// ---- commits ----

// bundleRef is where an imported blueprint came from: data-model §3 `bundle?` of a workspace blueprint.
type bundleRef struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

// commitBody is w as a commit request with an empty message, each blueprint in bundles carrying its
// bundle ref (bp.Workspace has no such field).
func commitBody(t *testing.T, w bp.Workspace, bundles map[string]bundleRef) map[string]any {
	t.Helper()
	raw, err := json.Marshal(w.WithMessage(""))
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	bs, _ := body["blueprints"].(map[string]any)
	for k, ref := range bundles {
		b, ok := bs[k].(map[string]any)
		if !ok {
			t.Fatalf("commitBody: blueprint %s is not in the workspace", k)
		}
		b["bundle"] = ref
	}
	return body
}

// commitIn commits body to group gid as c, requires 201 and returns the new commit's ID.
func commitIn(t *testing.T, c *testutil.Client, gid int64, body any) int64 {
	t.Helper()
	var r struct {
		Commit *struct {
			ID int64 `json:"id"`
		} `json:"commit"`
	}
	c.Post(t, testutil.GroupPath(gid, "blueprint-commits"), body).MustStatus(t, http.StatusCreated).JSON(t, &r)
	if r.Commit == nil {
		t.Fatalf("201 without a commit")
	}
	return r.Commit.ID
}

func (f *fixture) commit(t *testing.T, c *testutil.Client, w bp.Workspace) int64 {
	t.Helper()
	return commitIn(t, c, f.Group.ID, commitBody(t, w, nil))
}

// bundleRow is the database's record of where a blueprint came from.
type bundleRow struct {
	Key       string
	BundleID  string
	BundleKey string
}

func bundleRows(t *testing.T, env *testutil.AppEnv, gid int64) []bundleRow {
	t.Helper()
	var rows []store.Blueprint
	if err := env.DB.Where("group_id = ?", gid).Order("key").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	out := []bundleRow{}
	for _, r := range rows {
		out = append(out, bundleRow{Key: r.Key, BundleID: deref(r.BundleID), BundleKey: deref(r.BundleKey)})
	}
	return out
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ---- export ----

// exportReq is the body of POST /blueprint-export; empty lists and prefix are left out.
type exportReq struct {
	Commit     int64    `json:"commit"`
	Kind       string   `json:"kind"`
	Blueprints []string `json:"blueprints,omitempty"`
	Nodes      []string `json:"nodes,omitempty"`
	KVPrefix   string   `json:"kv_prefix,omitempty"`
}

func exportIn(t *testing.T, c *testutil.Client, gid int64, req exportReq) *testutil.Resp {
	t.Helper()
	return c.Post(t, testutil.GroupPath(gid, "blueprint-export"), req)
}

// bundleFile is a version 2 bundle. It is decoded with unknown fields refused, so anything the file
// carries beyond these (commit history, bypasses, debug, the disabled switch...) fails the test.
type bundleFile struct {
	Format     string            `json:"format"`
	Version    int               `json:"version"`
	ID         string            `json:"id"`
	Kind       string            `json:"kind"`
	KVPrefix   *string           `json:"kv_prefix"`
	Blueprints []bundleBlueprint `json:"blueprints"`
	Fragment   *bundleFragment   `json:"fragment"`
	Main       *bundleMain       `json:"main"`
	Folders    []folderItem      `json:"folders"`
}

type bundleBlueprint struct {
	Key         string          `json:"key"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Graph       json.RawMessage `json:"graph"`
	Folder      *string         `json:"folder"`
}

type bundleFragment struct {
	Event *string         `json:"event"`
	Graph json.RawMessage `json:"graph"`
}

type bundleMain struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Graph       json.RawMessage `json:"graph"`
}

type folderItem struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// fileView is a bundle without its random ID and with every graph as canonical JSON, to compare whole.
type fileView struct {
	Format     string
	Version    int
	Kind       string
	KVPrefix   string
	Blueprints []blueprintView
	Fragment   *fragmentView
	Main       *mainView
	Folders    []folderItem
}

type blueprintView struct {
	Key, Name, Description, Folder, Graph string
}

type fragmentView struct {
	// Event is "-" when the file says null.
	Event string
	Graph string
}

type mainView struct {
	Name, Description, Graph string
}

func strict(t *testing.T, what string, raw []byte, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("%s: decode %s: %v", what, raw, err)
	}
}

// mustExport exports as c from the fixture's group, requires 200 and returns the file and its view.
func (f *fixture) mustExport(t *testing.T, c *testutil.Client, req exportReq) (bundleFile, fileView, []byte) {
	t.Helper()
	r := exportIn(t, c, f.Group.ID, req).MustStatus(t, http.StatusOK)
	var file bundleFile
	strict(t, "bundle", r.Body, &file)
	// The ID is random (data-model: bundle_id is at most 64 characters); only its bounds are known.
	if n := len(file.ID); n < 1 || n > 64 {
		t.Fatalf("bundle id %q: length %d, want 1 to 64", file.ID, n)
	}
	v := fileView{Format: file.Format, Version: file.Version, Kind: file.Kind, KVPrefix: deref(file.KVPrefix), Folders: file.Folders}
	for _, b := range file.Blueprints {
		v.Blueprints = append(v.Blueprints, blueprintView{Key: b.Key, Name: b.Name, Description: b.Description, Folder: deref(b.Folder), Graph: canon(t, b.Graph)})
	}
	if file.Fragment != nil {
		ev := "-"
		if file.Fragment.Event != nil {
			ev = *file.Fragment.Event
		}
		v.Fragment = &fragmentView{Event: ev, Graph: canon(t, file.Fragment.Graph)}
	}
	if file.Main != nil {
		v.Main = &mainView{Name: file.Main.Name, Description: file.Main.Description, Graph: canon(t, file.Main.Graph)}
	}
	return file, v, r.Body
}

// canon re-encodes JSON with sorted keys, so two encodings of the same value compare equal.
func canon(t *testing.T, raw []byte) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("canon %s: %v", raw, err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// configEdit changes the config of one node of an expected graph, as the export is meant to.
type configEdit func(cfg map[string]any)

func graphMap(t *testing.T, g blueprint.Graph) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(bp.JSON(g), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func editNodes(t *testing.T, nodes []any, edits map[string]configEdit) {
	t.Helper()
	seen := map[string]bool{}
	for _, n := range nodes {
		node := n.(map[string]any)
		id := node["id"].(string)
		if e, ok := edits[id]; ok {
			cfg, _ := node["config"].(map[string]any)
			if cfg == nil {
				cfg = map[string]any{}
				node["config"] = cfg
			}
			e(cfg)
			seen[id] = true
		}
	}
	for id := range edits {
		if !seen[id] {
			t.Fatalf("edit of node %s, which the graph does not have", id)
		}
	}
}

// exported is g as committed, with edits applied to the configs of some nodes, as canonical JSON.
func exported(t *testing.T, g blueprint.Graph, edits map[string]configEdit) string {
	t.Helper()
	m := graphMap(t, g)
	nodes, _ := m["nodes"].([]any)
	editNodes(t, nodes, edits)
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return canon(t, raw)
}

// fragmentOf is the expected fragment graph: the nodes of main with ids, in the main graph's order,
// edited, and exactly edges.
func fragmentOf(t *testing.T, main blueprint.Graph, ids []string, edges []blueprint.Edge, edits map[string]configEdit) string {
	t.Helper()
	m := graphMap(t, main)
	picked := []any{}
	for _, n := range m["nodes"].([]any) {
		if slices.Contains(ids, n.(map[string]any)["id"].(string)) {
			picked = append(picked, n)
		}
	}
	if len(picked) != len(ids) {
		t.Fatalf("fragmentOf: main has %d of the nodes %v", len(picked), ids)
	}
	editNodes(t, picked, edits)
	raw, err := json.Marshal(map[string]any{"schema": blueprint.GraphSchemaVersion, "nodes": picked, "edges": edges})
	if err != nil {
		t.Fatal(err)
	}
	return canon(t, raw)
}

// setKey is the config edit of a KV node whose key became key.
func setKey(key string) configEdit { return func(cfg map[string]any) { cfg["key"] = key } }

// ---- errors ----

type problem struct {
	Location string
	Code     string
	Param    string
}

type errorBody struct {
	Errors []struct {
		Location string `json:"location"`
		Message  string `json:"message"`
		Value    *struct {
			Param string `json:"param"`
		} `json:"value"`
	} `json:"errors"`
}

// problems is the error list of a 422 with reason, as (location, code, param).
func problems(t *testing.T, r *testutil.Resp, reason string) []problem {
	t.Helper()
	r.MustReason(t, http.StatusUnprocessableEntity, reason)
	var e errorBody
	r.JSON(t, &e)
	out := []problem{}
	for _, d := range e.Errors {
		p := problem{Location: d.Location, Code: d.Message}
		if d.Value != nil {
			p.Param = d.Value.Param
		}
		out = append(out, p)
	}
	return out
}

// sortedProblems is problems in location order, for lists whose order the contract leaves open.
func sortedProblems(t *testing.T, r *testutil.Resp, reason string) []problem {
	t.Helper()
	ps := problems(t, r, reason)
	slices.SortFunc(ps, func(a, b problem) int {
		if a.Location < b.Location {
			return -1
		}
		if a.Location > b.Location {
			return 1
		}
		return 0
	})
	return ps
}

// ---- import preview ----

type previewReq struct {
	BundleID    string   `json:"bundle_id"`
	Keys        []string `json:"keys"`
	KVKeys      []string `json:"kv_keys"`
	KVTemplates []string `json:"kv_templates"`
}

type previewAnswer struct {
	KVCollisions []string       `json:"kv_collisions"`
	Imported     []importedItem `json:"imported"`
}

type importedItem struct {
	BundleKey string `json:"bundle_key"`
	ID        int64  `json:"id"`
	Key       string `json:"key"`
	Name      string `json:"name"`
}

func previewIn(t *testing.T, c *testutil.Client, gid int64, req previewReq) *testutil.Resp {
	t.Helper()
	if req.Keys == nil {
		req.Keys = []string{}
	}
	if req.KVKeys == nil {
		req.KVKeys = []string{}
	}
	if req.KVTemplates == nil {
		req.KVTemplates = []string{}
	}
	return c.Post(t, testutil.GroupPath(gid, "blueprint-import-preview"), req)
}

func mustPreview(t *testing.T, c *testutil.Client, gid int64, req previewReq) previewAnswer {
	t.Helper()
	var a previewAnswer
	strict(t, "import preview", previewIn(t, c, gid, req).MustStatus(t, http.StatusOK).Body, &a)
	return a
}

// ---- group KV ----

func setString(t *testing.T, c *testutil.Client, gid int64, name, value string) {
	t.Helper()
	c.Post(t, testutil.GroupPath(gid, "kv", "edit"), map[string]any{"op": "set_string", "name": name, "value": value}).
		MustStatus(t, http.StatusOK)
}

func kvEntry(t *testing.T, c *testutil.Client, gid int64, name string) *testutil.Resp {
	t.Helper()
	return c.Get(t, testutil.GroupPath(gid, "kv", "entry")+"?name="+url.QueryEscape(name))
}

func kvValue(t *testing.T, c *testutil.Client, gid int64, name string) string {
	t.Helper()
	var e struct {
		Value *string `json:"value"`
	}
	kvEntry(t, c, gid, name).MustStatus(t, http.StatusOK).JSON(t, &e)
	return deref(e.Value)
}
