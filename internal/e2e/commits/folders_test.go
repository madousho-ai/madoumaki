//go:build integration

package commits_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

const (
	folderAdKey  = "kad01"
	folderWelKey = "kwel01"
)

func folderAd() bp.Blueprint {
	return bp.Sub(folderAdKey, bp.Message).Name("广告检测").Chain(bp.AddLabels("ad").Ref("x1"))
}

func folderWel() bp.Blueprint {
	return bp.Sub(folderWelKey, bp.Message).Name("欢迎").Chain(bp.AddLabels("hi").Ref("x1"))
}

func folderMain() bp.Workspace {
	return bp.Body(nil).WithMain(bp.Chain(bp.Message, bp.Call(folderAdKey), bp.Call(folderWelKey), bp.Record().Ref("r1"))).
		WithSub(folderAd()).WithSub(folderWel())
}

func inFolder(b bp.Blueprint, folder string) bp.Blueprint {
	b.Folder = folder
	return b
}

type folderDiff struct {
	Key    string  `json:"key"`
	Change string  `json:"change"`
	Before *string `json:"before"`
	After  *string `json:"after"`
}

type folderCommitDiff struct {
	commitDiff

	Folders []folderDiff `json:"folders"`
}

func (f *fixture) folderDiff(t *testing.T, id int64) folderCommitDiff {
	t.Helper()
	return testutil.Do[folderCommitDiff](t, f.Admin, http.MethodGet, f.path("blueprint-commits", idStr(id), "diff"), nil, http.StatusOK)
}

// blueprintFields is each changed blueprint of a diff with its own fields (name, folder), by key.
func blueprintFields(t *testing.T, d folderCommitDiff) map[string][]fieldView {
	t.Helper()
	out := map[string][]fieldView{}
	for _, b := range d.Blueprints {
		out[b.Key+" "+b.Change] = fieldViews(t, b.Fields)
	}
	return out
}

func (f *fixture) commitFolders(t *testing.T, id int64) []folderItem {
	t.Helper()
	return testutil.Do[commitDetail](t, f.Owner, http.MethodGet, f.path("blueprint-commits", idStr(id)), nil, http.StatusOK).Folders
}

// listedFolders are the folders of the head and the folder of each listed blueprint, by key.
func (f *fixture) listedFolders(t *testing.T) ([]folderItem, map[string]string) {
	t.Helper()
	var l struct {
		Folders    []folderItem `json:"folders"`
		Blueprints []listItem   `json:"blueprints"`
	}
	f.Owner.Get(t, f.path("blueprints")).MustStatus(t, http.StatusOK).JSON(t, &l)
	in := map[string]string{}
	for _, b := range l.Blueprints {
		in[b.Key] = "-"
		if b.Folder != nil {
			in[b.Key] = *b.Folder
		}
	}
	return l.Folders, in
}

// walkedWithVersions is every step of a trace in order as key@version/node/status.
func walkedWithVersions(tr records.Trace) []string {
	out := []string{}
	records.Walk(tr, func(b records.FrameBlueprint, s records.Step) {
		out = append(out, b.Key+"@"+idStr(int64(b.Version))+"/"+s.NodeID+"/"+s.Status)
	})
	return out
}

// US7、T135、commits.md §1「只改名、换文件夹的蓝图复用原版本」、data-model §4.2「folders 是完整的文件夹表」：
// 建文件夹并移进 → 改名 → 再建一个、移进移出 → 删文件夹（请求没带里面的子蓝图）。每次提交后核对提交的文件夹表、
// 提交项的 folder_key、列表、历史的 changed、差异的 folders 项；版本始终是第一次提交写的三个；删文件夹后里面的
// 子蓝图不在任何文件夹里。只改文件夹表（改名）的提交不算改了哪张蓝图。
func TestT135_FoldersGoWithEveryCommit(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.mustCommit(t, f.Owner, folderMain(), "").Commit.ID
	mainID, adID, welID := bp.MainID(t, f, gid), bp.BlueprintID(t, f, gid, folderAdKey), bp.BlueprintID(t, f, gid, folderWelKey)
	versions := f.VersionRows(t, gid)
	testutil.Eq(t, "version rows after the first commit", len(versions), 3)
	vMain, vAd, vWel := f.VersionOf(t, gid, mainID, 1), f.VersionOf(t, gid, adID, 1), f.VersionOf(t, gid, welID, 1)

	f.Clock.Set(t0.Add(time.Minute))
	r2 := f.mustCommit(t, f.Owner, bp.Body(&c1).WithFolder("f1", "反垃圾").WithSub(inFolder(folderAd(), "f1")), "")
	c2 := r2.Commit.ID
	testutil.Eq(t, "changed when moving into a new folder", r2.Commit.Changed, []string{folderAdKey})
	testutil.Eq(t, "commit 2 folders", f.commitFolders(t, c2), []folderItem{{"f1", "反垃圾"}})
	d2 := f.folderDiff(t, c2)
	testutil.Eq(t, "diff 2 folders", d2.Folders, []folderDiff{{Key: "f1", Change: "added", After: new("反垃圾")}})
	testutil.Eq(t, "diff 2 blueprints", blueprintFields(t, d2), map[string][]fieldView{folderAdKey + " changed": {{"folder", "", `"f1"`}}})
	testutil.Eq(t, "diff 2 nodes of the moved blueprint", d2.Blueprints[0].Nodes, []nodeDiff{})

	f.Clock.Set(t0.Add(2 * time.Minute))
	r3 := f.mustCommit(t, f.Owner, bp.Body(&c2).WithFolder("f1", "垃圾处理"), "")
	c3 := r3.Commit.ID
	testutil.Eq(t, "changed when renaming a folder", r3.Commit.Changed, []string{})
	testutil.Eq(t, "commit 3 folders", f.commitFolders(t, c3), []folderItem{{"f1", "垃圾处理"}})
	d3 := f.folderDiff(t, c3)
	testutil.Eq(t, "diff 3 folders", d3.Folders, []folderDiff{{Key: "f1", Change: "changed", Before: new("反垃圾"), After: new("垃圾处理")}})
	testutil.Eq(t, "diff 3 blueprints", blueprintFields(t, d3), map[string][]fieldView{})

	// A folder may share a blueprint's name: names are unique among folders only.
	f.Clock.Set(t0.Add(3 * time.Minute))
	r4 := f.mustCommit(t, f.Owner, bp.Body(&c3).WithFolder("f1", "垃圾处理").WithFolder("f2", "欢迎").
		WithSub(folderAd()).WithSub(inFolder(folderWel(), "f2")), "")
	c4 := r4.Commit.ID
	testutil.Eq(t, "changed when moving one out and one in", r4.Commit.Changed, []string{folderAdKey, folderWelKey})
	testutil.Eq(t, "commit 4 folders", f.commitFolders(t, c4), []folderItem{{"f1", "垃圾处理"}, {"f2", "欢迎"}})
	d4 := f.folderDiff(t, c4)
	testutil.Eq(t, "diff 4 folders", d4.Folders, []folderDiff{{Key: "f2", Change: "added", After: new("欢迎")}})
	testutil.Eq(t, "diff 4 blueprints", blueprintFields(t, d4), map[string][]fieldView{
		folderAdKey + " changed":  {{"folder", `"f1"`, ""}},
		folderWelKey + " changed": {{"folder", "", `"f2"`}},
	})

	// Deleting f2: the request holds the folder table without it and does not send 欢迎, which leaves the folder.
	f.Clock.Set(t0.Add(4 * time.Minute))
	r5 := f.mustCommit(t, f.Owner, bp.Body(&c4).WithFolder("f1", "垃圾处理"), "")
	c5 := r5.Commit.ID
	testutil.Eq(t, "changed when deleting a folder", r5.Commit.Changed, []string{folderWelKey})
	testutil.Eq(t, "commit 5 folders", f.commitFolders(t, c5), []folderItem{{"f1", "垃圾处理"}})
	d5 := f.folderDiff(t, c5)
	testutil.Eq(t, "diff 5 folders", d5.Folders, []folderDiff{{Key: "f2", Change: "removed", Before: new("欢迎")}})
	testutil.Eq(t, "diff 5 blueprints", blueprintFields(t, d5), map[string][]fieldView{folderWelKey + " changed": {{"folder", `"f2"`, ""}}})
	folders, in := f.listedFolders(t)
	testutil.Eq(t, "listed folders after deleting f2", folders, []folderItem{{"f1", "垃圾处理"}})
	testutil.Eq(t, "listed blueprint folders after deleting f2", in, map[string]string{"main": "-", folderAdKey: "-", folderWelKey: "-"})

	testutil.Eq(t, "version rows after the folder commits", f.VersionRows(t, gid), versions)
	testutil.Eq(t, "item rows", byCommitAndName(f.ItemRows(t, gid)), []testutil.ItemRow{
		{Commit: c1, Blueprint: mainID, Version: vMain, Name: "主蓝图"},
		{Commit: c1, Blueprint: adID, Version: vAd, Name: "广告检测"},
		{Commit: c1, Blueprint: welID, Version: vWel, Name: "欢迎"},
		{Commit: c2, Blueprint: mainID, Version: vMain, Name: "主蓝图"},
		{Commit: c2, Blueprint: adID, Version: vAd, Name: "广告检测", Folder: "f1"},
		{Commit: c2, Blueprint: welID, Version: vWel, Name: "欢迎"},
		{Commit: c3, Blueprint: mainID, Version: vMain, Name: "主蓝图"},
		{Commit: c3, Blueprint: adID, Version: vAd, Name: "广告检测", Folder: "f1"},
		{Commit: c3, Blueprint: welID, Version: vWel, Name: "欢迎"},
		{Commit: c4, Blueprint: mainID, Version: vMain, Name: "主蓝图"},
		{Commit: c4, Blueprint: adID, Version: vAd, Name: "广告检测"},
		{Commit: c4, Blueprint: welID, Version: vWel, Name: "欢迎", Folder: "f2"},
		{Commit: c5, Blueprint: mainID, Version: vMain, Name: "主蓝图"},
		{Commit: c5, Blueprint: adID, Version: vAd, Name: "广告检测"},
		{Commit: c5, Blueprint: welID, Version: vWel, Name: "欢迎"},
	})
	rows := f.CommitRows(t, gid)
	testutil.Eq(t, "folders column of the commits", []string{rows[0].Folders, rows[1].Folders, rows[2].Folders, rows[3].Folders, rows[4].Folders}, []string{
		`[]`,
		`[{"key":"f1","name":"反垃圾"}]`,
		`[{"key":"f1","name":"垃圾处理"}]`,
		`[{"key":"f1","name":"垃圾处理"},{"key":"f2","name":"欢迎"}]`,
		`[{"key":"f1","name":"垃圾处理"}]`,
	})
	changed := [][]string{}
	for _, it := range f.history(t, f.Owner, gid, 0, "").Items {
		changed = append(changed, it.Changed)
	}
	testutil.Eq(t, "changed in the history, newest first", changed, [][]string{
		{folderWelKey}, {folderAdKey, folderWelKey}, {}, {folderAdKey}, {folderAdKey, folderWelKey, "main"},
	})
}

// US7 Independent Test「核对执行不受影响」：文件夹没有执行含义。同一条消息在子蓝图进文件夹、文件夹改名、删文件夹前后
// 走同样的路、调用同样的版本、留同样的标签；执行记录只是指向不同的提交。
func TestT135_FoldersDoNotChangeWhatAnExecutionDoes(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.mustCommit(t, f.Owner, folderMain(), "").Commit.ID
	path := []string{"main@1/message/ok", "main@1/call1/ok", folderAdKey + "@1/start/ok", folderAdKey + "@1/x1/ok",
		"main@1/call2/ok", folderWelKey + "@1/start/ok", folderWelKey + "@1/x1/ok", "main@1/r1/ok"}
	run := func(n int) recordDetail {
		t.Helper()
		rs := f.say(t, "同一条消息", n)
		return f.record(t, rs[len(rs)-1].ID)
	}
	type outcome struct {
		Commit  int64
		Outcome string
		Labels  []string
		Path    []string
	}
	view := func(d recordDetail) outcome {
		return outcome{d.CommitID, d.Trace.Outcome, d.Trace.Labels, walkedWithVersions(d.Trace)}
	}

	testutil.Eq(t, "before any folder", view(run(1)), outcome{c1, records.OutcomeOK, []string{"ad", "hi"}, path})

	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.mustCommit(t, f.Owner, bp.Body(&c1).WithFolder("f1", "反垃圾").WithFolder("f2", "欢迎").
		WithSub(inFolder(folderAd(), "f1")).WithSub(inFolder(folderWel(), "f2")), "").Commit.ID
	testutil.Eq(t, "both in folders", view(run(2)), outcome{c2, records.OutcomeOK, []string{"ad", "hi"}, path})

	f.Clock.Set(t0.Add(2 * time.Minute))
	c3 := f.mustCommit(t, f.Owner, bp.Body(&c2).WithFolder("f1", "垃圾处理"), "").Commit.ID
	testutil.Eq(t, "f1 renamed, f2 deleted", view(run(3)), outcome{c3, records.OutcomeOK, []string{"ad", "hi"}, path})
	_, in := f.listedFolders(t)
	testutil.Eq(t, "blueprint folders after c3", in, map[string]string{"main": "-", folderAdKey: "f1", folderWelKey: "-"})
	testutil.Eq(t, "version rows", len(f.VersionRows(t, gid)), 3)
}

// T135、graph.md ⑨：文件夹名重复 → dup_name（报在主蓝图上、按键排序靠后的那个）；提交项指向不存在的文件夹 →
// folder_missing（报在那张子蓝图的 folder 上）；名字超过 32 字符 → too_long、空 → required。都是 422 graph_invalid，
// 什么都不写。子蓝图只换文件夹、图没变也要检查（检查接口对同一个工作区就报）；同一个根因下，图没变只改名成 33 个字
// 也一并列出。对照：改成不重复、存在、32 字符的就能提交。
func TestT135_BadFoldersAreRejected(t *testing.T) {
	t.Parallel()
	long := bp.Blueprint{Key: folderAdKey, Name: strings.Repeat("名", 33), Graph: folderAd().Graph}
	cases := []struct {
		name string
		w    func(c1 int64) bp.Workspace
		want map[string][]problem
	}{
		{"duplicate folder names", func(c1 int64) bp.Workspace {
			return bp.Body(&c1).WithFolder("f1", "反垃圾").WithFolder("f2", "反垃圾")
		}, map[string][]problem{"main": {{"folders/f2/name", "dup_name"}}}},
		{"blueprint moved into a missing folder", func(c1 int64) bp.Workspace {
			return bp.Body(&c1).WithFolder("f1", "反垃圾").WithSub(inFolder(folderAd(), "f9"))
		}, map[string][]problem{folderAdKey: {{"folder", "folder_missing"}}}},
		{"blueprint changed and put into a missing folder", func(c1 int64) bp.Workspace {
			changed := bp.Sub(folderAdKey, bp.Message).Name("广告检测").Folder("f9").Chain(bp.AddLabels("ad2").Ref("x1"))
			return bp.Body(&c1).WithFolder("f1", "反垃圾").WithSub(changed)
		}, map[string][]problem{folderAdKey: {{"folder", "folder_missing"}}}},
		{"33-character folder name", func(c1 int64) bp.Workspace {
			return bp.Body(&c1).WithFolder("f1", strings.Repeat("夹", 33))
		}, map[string][]problem{"main": {{"folders/f1/name", "too_long"}}}},
		{"empty folder name", func(c1 int64) bp.Workspace {
			return bp.Body(&c1).WithFolder("f1", "")
		}, map[string][]problem{"main": {{"folders/f1/name", "required"}}}},
		{"blueprint renamed to 33 characters, graph unchanged", func(c1 int64) bp.Workspace {
			return bp.Body(&c1).WithSub(long)
		}, map[string][]problem{folderAdKey: {{"name", "too_long"}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := start(t, nil)
			c1 := f.mustCommit(t, f.Owner, folderMain(), "").Commit.ID
			before := f.CommitState(t, f.Group.ID)
			w := c.w(c1)

			var check checkResult
			f.Owner.Post(t, f.path("blueprint-check"), w).MustStatus(t, http.StatusOK).JSON(t, &check)
			testutil.Eq(t, "check errors", errorsByKey(check.Blueprints), c.want)

			var body graphInvalidBody
			f.commit(t, f.Owner, w, "").MustReason(t, http.StatusUnprocessableEntity, "graph_invalid").JSON(t, &body)
			testutil.Eq(t, "commit errors", errorsByKey(body.Issues), c.want)
			testutil.Eq(t, "nothing written", f.CommitState(t, f.Group.ID), before)
		})
	}
	t.Run("control", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		c1 := f.mustCommit(t, f.Owner, folderMain(), "").Commit.ID
		c2 := f.mustCommit(t, f.Owner, bp.Body(&c1).WithFolder("f1", strings.Repeat("夹", 32)).WithFolder("f2", "反垃圾").
			WithSub(inFolder(folderAd(), "f2")), "").Commit.ID
		testutil.Eq(t, "folders of the accepted commit", f.commitFolders(t, c2), []folderItem{{"f1", strings.Repeat("夹", 32)}, {"f2", "反垃圾"}})
	})
}

// errorsByKey are the errors of each blueprint that has any.
func errorsByKey(is map[string]blueprintIssues) map[string][]problem {
	out := map[string][]problem{}
	for k, b := range is {
		if len(b.Errors) > 0 {
			out[k] = b.Errors
		}
	}
	return out
}

// T137「若请求体已这样写则只校验」：删文件夹时，请求里带了的子蓝图还指着它 → 不替它改，folder_missing；同一个
// 删除，请求把它移出（folder 为空）→ 照常提交，它不在任何文件夹里。
func TestT135_DeletingAFolderASentBlueprintStillNamesIsRejected(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.mustCommit(t, f.Owner, folderMain().WithFolder("f1", "反垃圾").WithSub(inFolder(folderAd(), "f1")), "").Commit.ID
	before := f.CommitState(t, gid)

	sent := bp.Body(&c1).WithSub(inFolder(folderAd(), "f1"))
	var check checkResult
	f.Owner.Post(t, f.path("blueprint-check"), sent).MustStatus(t, http.StatusOK).JSON(t, &check)
	testutil.Eq(t, "check errors of the sent blueprint", errorsByKey(check.Blueprints), map[string][]problem{folderAdKey: {{"folder", "folder_missing"}}})
	var body graphInvalidBody
	f.commit(t, f.Owner, sent, "").MustReason(t, http.StatusUnprocessableEntity, "graph_invalid").JSON(t, &body)
	testutil.Eq(t, "errors of the sent blueprint", body.Issues[folderAdKey].Errors, []problem{{"folder", "folder_missing"}})
	testutil.Eq(t, "nothing written", f.CommitState(t, gid), before)

	r := f.mustCommit(t, f.Owner, bp.Body(&c1).WithSub(folderAd()), "")
	testutil.Eq(t, "changed when moved out with the folder", r.Commit.Changed, []string{folderAdKey})
	testutil.Eq(t, "commit 2 folders", f.commitFolders(t, r.Commit.ID), []folderItem{})
	_, in := f.listedFolders(t)
	testutil.Eq(t, "blueprint folders", in, map[string]string{"main": "-", folderAdKey: "-", folderWelKey: "-"})
}

// 用户裁定「主蓝图不能放进文件夹」: the check reports not_applicable at folder on the main blueprint, the
// commit is 422 graph_invalid with the same error and writes nothing; the sub blueprint in the same folder
// has no error. Control: with the main blueprint out of the folder the same workspace commits, and the
// folder table goes with it.
func TestTheMainBlueprintCannotBeInAFolder(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	f.Clock.Set(t0.Add(time.Minute))
	before := f.CommitState(t, gid)
	g2 := bp.Chain(bp.Message, bp.Record().Ref("r2"))
	ws := bp.Body(&c1).WithFolder("f1", "反垃圾").WithSub(inFolder(folderAd(), "f1"))
	inF1 := ws.WithBlueprint("main", bp.WorkspaceBlueprint{Name: "主蓝图", Folder: new("f1"), Graph: g2})

	var check checkResult
	f.Owner.Post(t, f.path("blueprint-check"), inF1).MustStatus(t, http.StatusOK).JSON(t, &check)
	testutil.Eq(t, "check errors", errorsByKey(check.Blueprints), map[string][]problem{"main": {{"folder", "not_applicable"}}})
	var body graphInvalidBody
	f.commit(t, f.Owner, inF1, "").MustReason(t, http.StatusUnprocessableEntity, "graph_invalid").JSON(t, &body)
	testutil.Eq(t, "commit errors", errorsByKey(body.Issues), map[string][]problem{"main": {{"folder", "not_applicable"}}})
	testutil.Eq(t, "nothing written", f.CommitState(t, gid), before)

	r := f.mustCommit(t, f.Owner, ws.WithMain(g2), "")
	testutil.Eq(t, "head", f.HeadCommitID(t, gid), r.Commit.ID)
	testutil.Eq(t, "commit 2 folders", f.commitFolders(t, r.Commit.ID), []folderItem{{Key: "f1", Name: "反垃圾"}})
	_, in := f.listedFolders(t)
	testutil.Eq(t, "blueprint folders", in, map[string]string{"main": "-", folderAdKey: "f1"})
}
