//go:build integration

package bundle_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

const (
	adKey   = "adchk"
	spamKey = "spamchk"
	welKey  = "welchk"
)

func recordChain() blueprint.Graph { return bp.Chain(bp.Message, bp.Record().Ref("r1")) }

// T140 整群导出: the main blueprint, every sub blueprint and every folder of the requested commit, each graph
// through nodes.ExportConfig (DATA-7's rules: a decision keeps its protocol but not its LLM upstream or
// model, a DM to admins forgets whom it picked, a message keeps only mentions by username). Not in it:
// bypasses, the main blueprint's disabled switch, debug mode, the commit history (an older name), the
// group KV store's contents and any secret (the upstream's key and name, the model).
func TestGroupExportHoldsTheMainBlueprintEverySubBlueprintAndTheFolders(t *testing.T) {
	t.Parallel()
	llm := fakellm.New(t)
	f := start(t, func(o *testutil.AppOptions) { o.LLM = llm })
	gid := f.Group.ID
	tpl := f.Root(t).Post(t, "/api/root/llm-upstream-templates", map[string]any{"name": "tpl", "protocol": fakellm.ProtocolJev, "base_url": llm.JevURL()}).
		MustStatus(t, http.StatusCreated).ID(t)
	up := f.Owner.Post(t, f.path("llm-upstreams"), map[string]any{"template_id": tpl, "name": "dl-upstream-Wq5", "key": "byok-key-Kx9"}).
		MustStatus(t, http.StatusCreated).ID(t)

	main := bp.Chain(bp.Message,
		bp.Call(adKey).Ref("call1"),
		bp.Decision(bp.Upstream{Group: true, ID: up, ModelID: "jev-latest"}, bp.YesNo("spam", "垃圾?")).Ref("d1"),
		bp.SendMessage("警告", 0).Set("mentions", []any{map[string]any{"id": adminID}, map[string]any{"username": "fixeduserx"}}).Ref("sm1"),
		bp.DMAdmins(nodes.DMToSelected, "私聊", adminID).Ref("dm1"),
		bp.Record().Ref("r1"))
	adOld := bp.Sub(adKey, bp.Message).Name("旧名Hx3").Folder("f1").Describe("查广告").Chain(bp.AddLabels("spam").Ref("x1"))
	spam := bp.Sub(spamKey, bp.Message).Name("刷屏检测").Chain(bp.AddLabels("flood").Ref("x1"))
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(main).WithSub(adOld).WithSub(spam).WithFolder("f1", "反垃圾").WithFolder("f2", "备用"))
	f.Clock.Set(t0.Add(time.Minute))
	ad := bp.Sub(adKey, bp.Message).Name("广告检测").Folder("f1").Chain(bp.AddLabels("spam").Ref("x1"))
	c2 := f.commit(t, f.Owner, bp.Body(&c1).WithSub(ad).WithFolder("f1", "反垃圾").WithFolder("f2", "备用"))

	f.Owner.Put(t, f.path("main-blueprint", "nodes", "call1", "bypass"), map[string]any{"bypass": true}).MustStatus(t, http.StatusOK)
	f.Owner.Put(t, f.path("main-blueprint", "disabled"), map[string]any{"disabled": true}).MustStatus(t, http.StatusOK)
	f.Owner.Patch(t, f.path("blueprints", idStr(bp.BlueprintID(t, f, gid, adKey))), map[string]any{"debug": true}).MustStatus(t, http.StatusOK)
	f.Owner.Patch(t, f.path("blueprints", idStr(bp.MainID(t, f, gid))), map[string]any{"description": "主蓝图说明"}).MustStatus(t, http.StatusOK)
	setString(t, f.Owner, gid, "kv-secret-Nm4", "kv-value-Zq7")

	_, got, raw := f.mustExport(t, f.Admin, exportReq{Commit: c2, Kind: "group"})
	testutil.Eq(t, "group bundle", got, fileView{
		Format: "madoumaki.blueprints", Version: 2, Kind: "group",
		Main: &mainView{Name: "主蓝图", Description: "主蓝图说明", Graph: exported(t, main, map[string]configEdit{
			"d1": func(cfg map[string]any) {
				delete(cfg, "llm_upstream")
				delete(cfg, "model")
				cfg["protocol"] = "jev"
			},
			"sm1": func(cfg map[string]any) { cfg["mentions"] = []any{map[string]any{"username": "fixeduserx"}} },
			"dm1": func(cfg map[string]any) { cfg["selected"] = []any{} },
		})},
		Blueprints: []blueprintView{
			{Key: adKey, Name: "广告检测", Description: "查广告", Folder: "f1", Graph: exported(t, ad.Graph, nil)},
			{Key: spamKey, Name: "刷屏检测", Graph: exported(t, spam.Graph, nil)},
		},
		Folders: []folderItem{{Key: "f1", Name: "反垃圾"}, {Key: "f2", Name: "备用"}},
	})
	for _, s := range []string{"旧名Hx3", "byok-key-Kx9", "dl-upstream-Wq5", "jev-latest", "kv-secret-Nm4", "kv-value-Zq7", `"bypass`, `"debug`, `"disabled"`, `"llm_upstream"`} {
		if bytes.Contains(raw, []byte(s)) {
			t.Errorf("group bundle contains %s: %s", s, raw)
		}
	}
}

// T140 只导出子蓝图 and H9's second half: the bundle has exactly the chosen sub blueprints (in key order), as
// they were in the requested commit, not the head; a sub blueprint's folder stays behind (契约外: only a
// group bundle keeps folders). Export needs 「看」: a plain member is told the group does not exist.
func TestSubsExportHoldsOnlyTheChosenSubBlueprintsOfTheRequestedCommit(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	ad1 := bp.Sub(adKey, bp.Message).Name("广告检测").Folder("f1").Describe("查广告").Chain(bp.AddLabels("spam").Ref("x1"))
	spam := bp.Sub(spamKey, bp.Message).Name("刷屏检测").Chain(bp.AddLabels("flood").Ref("x1"))
	wel := bp.Sub(welKey, bp.MemberJoin).Name("欢迎").Chain(bp.AddLabels("hi").Ref("x1"))
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(bp.Chain(bp.Message, bp.Call(adKey).Ref("call1"), bp.Record().Ref("r1"))).
		WithSub(ad1).WithSub(spam).WithSub(wel).WithFolder("f1", "反垃圾"))
	f.Clock.Set(t0.Add(time.Minute))
	ad2 := bp.Sub(adKey, bp.Message).Name("广告检测v2").Folder("f1").Chain(bp.AddLabels("ad").Ref("x1"))
	c2 := f.commit(t, f.Owner, bp.Body(&c1).WithSub(ad2).WithDeleted(welKey).WithFolder("f1", "反垃圾"))

	_, got, _ := f.mustExport(t, f.Admin, exportReq{Commit: c1, Kind: "subs", Blueprints: []string{spamKey, adKey}})
	testutil.Eq(t, "subs bundle of the first commit", got, fileView{
		Format: "madoumaki.blueprints", Version: 2, Kind: "subs",
		Blueprints: []blueprintView{
			{Key: adKey, Name: "广告检测", Description: "查广告", Graph: exported(t, ad1.Graph, nil)},
			{Key: spamKey, Name: "刷屏检测", Graph: exported(t, spam.Graph, nil)},
		},
	})
	_, got, _ = f.mustExport(t, f.Owner, exportReq{Commit: c2, Kind: "subs", Blueprints: []string{adKey}})
	testutil.Eq(t, "subs bundle of the head", got, fileView{
		Format: "madoumaki.blueprints", Version: 2, Kind: "subs",
		Blueprints: []blueprintView{{Key: adKey, Name: "广告检测v2", Description: "查广告", Graph: exported(t, ad2.Graph, nil)}},
	})
	exportIn(t, f.Member, f.Group.ID, exportReq{Commit: c2, Kind: "subs", Blueprints: []string{adKey}}).MustStatus(t, http.StatusNotFound)
}

// T140 带主蓝图片段 (spec US8 scenario 1): the chosen nodes, only the edges with both ends chosen, the event
// of their line, and the sub blueprints the chosen call nodes call — not one only an unchosen call node
// calls.
func TestFragmentExportHoldsTheChosenNodesTheirEdgesAndTheirCallees(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	main := bp.Chain(bp.Message,
		bp.Quick().Ref("q1").Else(bp.Call(spamKey).Ref("call2")),
		bp.Call(adKey).Ref("call1"),
		bp.Record().Ref("r1"))
	ad := bp.Sub(adKey, bp.Message).Name("广告检测").Folder("f1").Chain(bp.AddLabels("spam").Ref("x1"))
	spam := bp.Sub(spamKey, bp.Message).Name("刷屏检测").Chain(bp.AddLabels("flood").Ref("x1"))
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(main).WithSub(ad).WithSub(spam).WithFolder("f1", "反垃圾"))

	_, got, _ := f.mustExport(t, f.Admin, exportReq{Commit: c1, Kind: "fragment", Nodes: []string{"q1", "call1"}})
	testutil.Eq(t, "fragment bundle", got, fileView{
		Format: "madoumaki.blueprints", Version: 2, Kind: "fragment",
		Fragment: &fragmentView{Event: "message", Graph: fragmentOf(t, main, []string{"q1", "call1"},
			[]blueprint.Edge{{From: "q1", Port: "yes", To: "call1"}}, nil)},
		Blueprints: []blueprintView{{Key: adKey, Name: "广告检测", Graph: exported(t, ad.Graph, nil)}},
	})
}

// H10: a fragment whose nodes are on two event lines is refused, one problem for each node whose event is
// not the first chosen node's. 契约外: a node no event source reaches has no event and does not count; a
// fragment of such nodes only has the event null.
func TestH10_FragmentAcrossTwoEventsIsRefused(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	main := bp.Main(
		bp.On(bp.Message, bp.Condition("true").Ref("c1"), bp.Record().Ref("r1")),
		bp.On(bp.MemberJoin, bp.AddLabels("j").Ref("l2"), bp.Record().Ref("r2")),
		bp.Loose(bp.AddLabels("z").Ref("z1")))
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(main))

	testutil.Eq(t, "message and member join", problems(t, exportIn(t, f.Owner, f.Group.ID, exportReq{Commit: c1, Kind: "fragment", Nodes: []string{"c1", "l2", "r2"}}), "fragment_events"),
		[]problem{{"nodes/l2", "event_mixed", "member_join"}, {"nodes/r2", "event_mixed", "member_join"}})

	_, got, _ := f.mustExport(t, f.Owner, exportReq{Commit: c1, Kind: "fragment", Nodes: []string{"c1", "z1"}})
	testutil.Eq(t, "with an unreached node", got.Fragment, &fragmentView{Event: "message",
		Graph: fragmentOf(t, main, []string{"c1", "z1"}, []blueprint.Edge{}, nil)})
	_, got, _ = f.mustExport(t, f.Owner, exportReq{Commit: c1, Kind: "fragment", Nodes: []string{"z1"}})
	testutil.Eq(t, "only an unreached node", got.Fragment, &fragmentView{Event: "-",
		Graph: fragmentOf(t, main, []string{"z1"}, []blueprint.Edge{}, nil)})
}

// T140「片段读了框外节点的蓝图变量 → 422 并列出」: each field reading the variable of a node left out of the
// fragment is listed with the variable; evt is not such a variable. Control: with the node chosen too it
// exports.
func TestFragmentReadingAVariableOfANodeLeftOutIsRefused(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	main := bp.Chain(bp.Message,
		bp.KVWrite("incr", "k").Ref("kvdb1"),
		bp.Condition("kvdb1.value >= 3 && evt.message.text != \"\"").Ref("c1"),
		bp.SendMessage("第 {{ kvdb1.value }} 次", 0).Ref("warn"),
		bp.Record().Ref("r1"))
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(main))

	testutil.Eq(t, "outside variables", sortedProblems(t, exportIn(t, f.Owner, f.Group.ID, exportReq{Commit: c1, Kind: "fragment", Nodes: []string{"c1", "warn", "r1"}}), "fragment_outside_vars"),
		[]problem{{"nodes/c1/config/expr", "outside_var", "kvdb1"}, {"nodes/warn/config/text", "outside_var", "kvdb1"}})

	_, got, _ := f.mustExport(t, f.Owner, exportReq{Commit: c1, Kind: "fragment", Nodes: []string{"kvdb1", "c1", "warn", "r1"}})
	testutil.Eq(t, "with the node read", got.Fragment, &fragmentView{Event: "message",
		Graph: fragmentOf(t, main, []string{"kvdb1", "c1", "warn", "r1"}, []blueprint.Edge{
			{From: "kvdb1", Port: "out", To: "c1"}, {From: "c1", Port: "yes", To: "warn"}, {From: "warn", Port: "out", To: "r1"},
		}, nil)})
}

// T140「加了前缀的 KV 键彼此之间照样共用」(spec US8 scenario 7): every KV node's key in the bundle, in the
// fragment and in its sub blueprint, literal or template, gets the same prefix, so the node writing ad:hits
// and the one reading it still meet. Round trip: the bundle committed into another group as an import
// (sub blueprint with its bundle ref, fragment wired to the message line) runs both increments on the
// one prefixed key and nothing on the old one.
func TestKVPrefixGoesOnEveryKVKeyAndTheKeysStayShared(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	main := bp.Chain(bp.Message, bp.KVWrite("incr", "ad:hits").Ref("kvdb1"), bp.Call(adKey).Ref("call1"), bp.Record().Ref("r1"))
	ad := bp.Sub(adKey, bp.Message).Name("广告检测").Chain(
		bp.KVWrite("incr", "ad:hits").Ref("kvdb1"),
		bp.KVWrite("incr", "warn:{{ evt.sender.id }}").Ref("kvdb2"))
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(main).WithSub(ad))

	file, got, _ := f.mustExport(t, f.Owner, exportReq{Commit: c1, Kind: "fragment", Nodes: []string{"kvdb1", "call1", "r1"}, KVPrefix: "antispam:"})
	testutil.Eq(t, "prefixed bundle", got, fileView{
		Format: "madoumaki.blueprints", Version: 2, Kind: "fragment", KVPrefix: "antispam:",
		Fragment: &fragmentView{Event: "message", Graph: fragmentOf(t, main, []string{"kvdb1", "call1", "r1"},
			[]blueprint.Edge{{From: "kvdb1", Port: "out", To: "call1"}, {From: "call1", Port: "out", To: "r1"}},
			map[string]configEdit{"kvdb1": setKey("antispam:ad:hits")})},
		Blueprints: []blueprintView{{Key: adKey, Name: "广告检测", Graph: exported(t, ad.Graph, map[string]configEdit{
			"kvdb1": setKey("antispam:ad:hits"),
			"kvdb2": setKey("antispam:warn:{{ evt.sender.id }}"),
		})}},
	})

	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID, Members: []int64{memberID}})
	var frag, sub blueprint.Graph
	if err := json.Unmarshal(file.Fragment.Graph, &frag); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(file.Blueprints[0].Graph, &sub); err != nil {
		t.Fatal(err)
	}
	g := blueprint.NewMainGraph()
	g.Nodes = append(g.Nodes, frag.Nodes...)
	g.Edges = append(append(g.Edges, blueprint.Edge{From: blueprint.SourceNodeID(bp.Message), Port: nodes.PortOut, To: "kvdb1"}), frag.Edges...)
	w := bp.Body(nil).WithMain(g).WithBlueprint(adKey, bp.WorkspaceBlueprint{Name: "广告检测", Graph: sub})
	commitIn(t, f.Owner, other.ID, commitBody(t, w, map[string]bundleRef{adKey: {ID: file.ID, Key: adKey}}))

	f.TG.PushGroupText(other.ChatID, memberID, "hello")
	f.WaitRecords(t, other.ID, 1, recordWait)
	testutil.Eq(t, "antispam:ad:hits after one message", kvValue(t, f.Owner, other.ID, "antispam:ad:hits"), "2")
	testutil.Eq(t, "antispam:warn:42 after one message", kvValue(t, f.Owner, other.ID, "antispam:warn:42"), "1")
	kvEntry(t, f.Owner, other.ID, "ad:hits").MustStatus(t, http.StatusNotFound)
}

// H11 and T143「加完按键的规则再查一遍」: a prefix that makes a literal key break the key rules (over 256
// bytes, or with a space) is refused at each such key, by blueprint (main for the fragment) and node, with
// the KV node's own code. A key reaching exactly 256 bytes passes. 契约外: a template key is only checked
// for {{ in the prefix, so the space leaves kvdb3 alone.
func TestH11_KVPrefixThatBreaksAKeyIsRefused(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	main := bp.Chain(bp.Message, bp.KVWrite("incr", strings.Repeat("m", 248)).Ref("kvdb1"), bp.Call(adKey).Ref("call1"), bp.Record().Ref("r1"))
	ad := bp.Sub(adKey, bp.Message).Name("广告检测").Chain(
		bp.KVWrite("incr", strings.Repeat("s", 247)).Ref("kvdb1"),
		bp.KVWrite("incr", strings.Repeat("t", 248)).Ref("kvdb2"),
		bp.KVWrite("incr", "warn:{{ evt.sender.id }}").Ref("kvdb3"))
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(main).WithSub(ad))
	req := func(prefix string) exportReq {
		return exportReq{Commit: c1, Kind: "fragment", Nodes: []string{"kvdb1", "call1"}, KVPrefix: prefix}
	}

	testutil.Eq(t, "9-byte prefix", sortedProblems(t, exportIn(t, f.Owner, f.Group.ID, req("antispam:")), "kv_prefix_invalid"), []problem{
		{Location: "blueprints/adchk/nodes/kvdb2/config/key", Code: "kv_too_large"},
		{Location: "blueprints/main/nodes/kvdb1/config/key", Code: "kv_too_large"},
	})
	testutil.Eq(t, "prefix with a space", sortedProblems(t, exportIn(t, f.Owner, f.Group.ID, req("a b:")), "kv_prefix_invalid"), []problem{
		{Location: "blueprints/adchk/nodes/kvdb1/config/key", Code: "kv_key_invalid"},
		{Location: "blueprints/adchk/nodes/kvdb2/config/key", Code: "kv_key_invalid"},
		{Location: "blueprints/main/nodes/kvdb1/config/key", Code: "kv_key_invalid"},
	})
	_, got, _ := f.mustExport(t, f.Owner, req("anti:"))
	testutil.Eq(t, "5-byte prefix", got.Blueprints, []blueprintView{{Key: adKey, Name: "广告检测", Graph: exported(t, ad.Graph, map[string]configEdit{
		"kvdb1": setKey("anti:" + strings.Repeat("s", 247)),
		"kvdb2": setKey("anti:" + strings.Repeat("t", 248)),
		"kvdb3": setKey("anti:warn:{{ evt.sender.id }}"),
	})}})
}

// H9: the commit must be one of this group's that still exists. Controls: the same commits export from
// their own group, and the old one did before the cleanup.
func TestH9_ExportOfACommitFromAnotherGroupOrCleanedUpIsNotFound(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	cOther := commitIn(t, f.Owner, other.ID, commitBody(t, bp.Body(nil).WithMain(recordChain()), nil))
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(recordChain()))
	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.commit(t, f.Owner, bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r2"))))

	exportIn(t, f.Owner, gid, exportReq{Commit: c1, Kind: "group"}).MustStatus(t, http.StatusOK)
	exportIn(t, f.Owner, gid, exportReq{Commit: cOther, Kind: "group"}).MustStatus(t, http.StatusNotFound)
	exportIn(t, f.Owner, other.ID, exportReq{Commit: cOther, Kind: "group"}).MustStatus(t, http.StatusOK)

	f.Clock.Set(t0.Add(8 * 24 * time.Hour))
	type gcCounts struct {
		Commits  int `json:"commits"`
		Versions int `json:"versions"`
	}
	testutil.Eq(t, "cleanup", testutil.Do[gcCounts](t, f.Owner, http.MethodPost, f.path("blueprint-gc"), nil, http.StatusOK), gcCounts{Commits: 1, Versions: 1})
	exportIn(t, f.Owner, gid, exportReq{Commit: c1, Kind: "group"}).MustStatus(t, http.StatusNotFound)
	exportIn(t, f.Owner, gid, exportReq{Commit: c2, Kind: "group"}).MustStatus(t, http.StatusOK)
}

// 契约外 (the implementation's answers to a bad request, all invalid_input at the request field).
func TestExportRefusesABadRequest(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(bp.Chain(bp.Message, bp.Call(adKey).Ref("call1"), bp.Record().Ref("r1"))).
		WithSub(bp.Sub(adKey, bp.Message).Name("广告检测").Chain(bp.AddLabels("spam").Ref("x1"))))
	cases := []struct {
		name string
		req  exportReq
		want problem
	}{
		{"subs without keys", exportReq{Commit: c1, Kind: "subs"}, problem{Location: "body.blueprints", Code: "required"}},
		{"subs with a key not in the commit", exportReq{Commit: c1, Kind: "subs", Blueprints: []string{adKey, "nope"}}, problem{Location: "body.blueprints/1", Code: "unknown_value"}},
		{"subs with the main blueprint", exportReq{Commit: c1, Kind: "subs", Blueprints: []string{"main"}}, problem{Location: "body.blueprints/0", Code: "unknown_value"}},
		{"fragment without nodes", exportReq{Commit: c1, Kind: "fragment"}, problem{Location: "body.nodes", Code: "required"}},
		{"fragment with a node not in the main blueprint", exportReq{Commit: c1, Kind: "fragment", Nodes: []string{"call1", "nope"}}, problem{Location: "body.nodes/1", Code: "unknown_value"}},
		{"fragment with an event source", exportReq{Commit: c1, Kind: "fragment", Nodes: []string{"message", "call1"}}, problem{Location: "body.nodes/0", Code: "not_applicable"}},
		{"prefix with a template", exportReq{Commit: c1, Kind: "fragment", Nodes: []string{"call1"}, KVPrefix: "a{{b"}, problem{Location: "body.kv_prefix", Code: "invalid_chars"}},
	}
	for _, c := range cases {
		testutil.Eq(t, c.name, problems(t, exportIn(t, f.Owner, f.Group.ID, c.req), "invalid_input"), []problem{c.want})
	}
}
