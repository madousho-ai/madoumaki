//go:build integration

package bundle_test

import (
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// 用户裁定 (impl-notes「用户裁定」): a commit whose request carries a bundle on any blueprint is of kind
// import, whether the blueprint is new or replaces one the head has; on the merge path the committer's
// own commit stays mine and the merge commit merge; restore is untouched. bundle_id and bundle_key are
// still only written on the rows a commit creates.

// historyEntry is one entry of GET /blueprint-commits, only what the kind rules are about.
type historyEntry struct {
	ID   int64  `json:"id"`
	Kind string `json:"kind"`
	Mine *struct {
		Kind string `json:"kind"`
	} `json:"mine"`
}

// historyKinds is the kind of each history entry, newest first; a merge entry reads merge/<its mine's kind>.
func historyKinds(t *testing.T, c *testutil.Client, gid int64) []string {
	t.Helper()
	p := testutil.Do[struct {
		Items []historyEntry `json:"items"`
	}](t, c, http.MethodGet, testutil.GroupPath(gid, "blueprint-commits"), nil, http.StatusOK)
	out := []string{}
	for _, e := range p.Items {
		k := e.Kind
		if e.Mine != nil {
			k += "/" + e.Mine.Kind
		}
		out = append(out, k)
	}
	return out
}

// rowKinds is the kind of each commit row of the group, oldest first.
func rowKinds(t *testing.T, f *fixture) []string {
	t.Helper()
	out := []string{}
	for _, r := range f.CommitRows(t, f.Group.ID) {
		out = append(out, r.Kind)
	}
	return out
}

func importMain() bp.Workspace {
	return bp.Body(nil).WithMain(bp.Chain(bp.Message, bp.Call("ka").Ref("call1"), bp.Record().Ref("r1")))
}

// A fast-forward commit creating a sub blueprint from a bundle is an import, in the database and in the
// history; the next commit without a bundle is normal again; restoring the commit before the import is a
// restore. Control: the same commit without the bundle, in another group, is normal.
func TestImportKind_AFastForwardCreatingASubBlueprintFromABundleIsAnImport(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(recordChain()))
	f.Clock.Set(t0.Add(time.Minute))
	add := bp.Body(&c1).WithSub(sub("ka", "导入的"))
	c2 := commitIn(t, f.Owner, gid, commitBody(t, add, map[string]bundleRef{"ka": {ID: bundleX, Key: "b1"}}))
	testutil.Eq(t, "kinds after the import", rowKinds(t, f), []string{"normal", "import"})
	testutil.Eq(t, "history after the import", historyKinds(t, f.Owner, gid), []string{"import", "normal"})
	testutil.Eq(t, "bundle rows", bundleRows(t, f.AppEnv, gid), []bundleRow{{Key: "ka", BundleID: bundleX, BundleKey: "b1"}, {Key: "main"}})

	f.Clock.Set(t0.Add(2 * time.Minute))
	c3 := f.commit(t, f.Owner, bp.Body(&c2).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r2"))))
	testutil.Eq(t, "kinds after a commit without a bundle", rowKinds(t, f), []string{"normal", "import", "normal"})

	f.Clock.Set(t0.Add(3 * time.Minute))
	f.Owner.Post(t, f.path("blueprint-commits", idStr(c1), "restore"), map[string]int64{"seen_head": c3}).MustStatus(t, http.StatusCreated)
	testutil.Eq(t, "kinds after restoring the commit before the import", rowKinds(t, f), []string{"normal", "import", "normal", "restore"})
	testutil.Eq(t, "history after the restore", historyKinds(t, f.Owner, gid), []string{"restore", "normal", "import", "normal"})

	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	o1 := commitIn(t, f.Owner, other.ID, commitBody(t, bp.Body(nil).WithMain(recordChain()), nil))
	commitIn(t, f.Owner, other.ID, commitBody(t, bp.Body(&o1).WithSub(sub("ka", "导入的")), nil))
	testutil.Eq(t, "history of the same commits without a bundle", historyKinds(t, f.Owner, other.ID), []string{"normal", "normal"})
}

// The front end's 「替换」: the bundle rides on sub blueprints the head already has, whose graphs change,
// and on nothing new. The commit is an import, and the rows keep where they came from (ka from bundle X,
// kb from none), whatever bundle the replacement names.
func TestImportKind_ReplacingExistingSubBlueprintsIsAnImportThatKeepsTheirBundleColumns(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	w := importMain().WithSub(sub("ka", "甲")).WithSub(sub("kb", "乙"))
	c1 := commitIn(t, f.Owner, gid, commitBody(t, w, map[string]bundleRef{"ka": {ID: bundleX, Key: "b1"}}))
	before := bundleRows(t, f.AppEnv, gid)
	testutil.Eq(t, "bundle rows after the first import", before, []bundleRow{{Key: "ka", BundleID: bundleX, BundleKey: "b1"}, {Key: "kb"}, {Key: "main"}})

	f.Clock.Set(t0.Add(time.Minute))
	ka2 := bp.Sub("ka", bp.Message).Name("甲").Chain(bp.AddLabels("replaced").Ref("x1"))
	kb2 := bp.Sub("kb", bp.Message).Name("乙").Chain(bp.AddLabels("replaced").Ref("x1"))
	commitIn(t, f.Owner, gid, commitBody(t, bp.Body(&c1).WithSub(ka2).WithSub(kb2), map[string]bundleRef{
		"ka": {ID: bundleY, Key: "b9"},
		"kb": {ID: bundleY, Key: "b8"},
	}))
	testutil.Eq(t, "kinds", rowKinds(t, f), []string{"import", "import"})
	testutil.Eq(t, "history", historyKinds(t, f.Owner, gid), []string{"import", "import"})
	testutil.Eq(t, "bundle rows after the replacement", bundleRows(t, f.AppEnv, gid), before)
}

// On the merge path the commit of the committer's own changes stays mine and the merge commit merge,
// though the stale workspace creates a sub blueprint from a bundle.
func TestImportKind_AMergeCarryingABundleIsStillMineAndMerge(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(recordChain()))
	f.Clock.Set(t0.Add(time.Minute))
	f.commit(t, f.Owner, bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r2"))))
	f.Clock.Set(t0.Add(2 * time.Minute))
	commitIn(t, f.Admin, gid, commitBody(t, bp.Body(&c1).WithSub(sub("km", "导入的")), map[string]bundleRef{"km": {ID: bundleX, Key: "bk"}}))

	testutil.Eq(t, "kinds", rowKinds(t, f), []string{"normal", "normal", "mine", "merge"})
	testutil.Eq(t, "history", historyKinds(t, f.Owner, gid), []string{"merge/mine", "normal", "normal"})
}

// A bundle on a workspace equal to the head commits nothing: 200, no commit, nothing written.
func TestImportKind_ABundleOnTheHeadsContentWritesNoCommit(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commit(t, f.Owner, importMain().WithSub(sub("ka", "甲")))
	f.Clock.Set(t0.Add(time.Minute))
	before := f.CommitState(t, gid)
	rows := bundleRows(t, f.AppEnv, gid)

	var r struct {
		Commit *struct {
			ID int64 `json:"id"`
		} `json:"commit"`
	}
	f.Owner.Post(t, f.path("blueprint-commits"), commitBody(t, bp.Body(&c1).WithSub(sub("ka", "甲")), map[string]bundleRef{"ka": {ID: bundleX, Key: "b1"}})).
		MustStatus(t, http.StatusOK).JSON(t, &r)
	testutil.Eq(t, "commit", r.Commit, nil)
	testutil.Eq(t, "nothing written", f.CommitState(t, gid), before)
	testutil.Eq(t, "bundle rows", bundleRows(t, f.AppEnv, gid), rows)
	testutil.Eq(t, "kinds", rowKinds(t, f), []string{"normal"})
}

// A bad bundle ref on a blueprint the head already has is refused like one on a new blueprint: 422, nothing
// written. Control: a good one on the same change commits.
func TestImportKind_ABadBundleRefOnAnExistingSubBlueprintWritesNothing(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commit(t, f.Owner, importMain().WithSub(sub("ka", "甲")))
	f.Clock.Set(t0.Add(time.Minute))
	before := f.CommitState(t, gid)
	w := bp.Body(&c1).WithSub(bp.Sub("ka", bp.Message).Name("甲").Chain(bp.AddLabels("replaced").Ref("x1")))
	post := func(ref bundleRef) *testutil.Resp {
		return f.Owner.Post(t, f.path("blueprint-commits"), commitBody(t, w, map[string]bundleRef{"ka": ref}))
	}

	testutil.Eq(t, "empty id", problems(t, post(bundleRef{ID: "", Key: "b1"}), "invalid_input"),
		[]problem{{Location: "body.blueprints/ka/bundle/id", Code: "required"}})
	post(bundleRef{ID: strings.Repeat("i", 65), Key: "b1"}).MustStatus(t, http.StatusUnprocessableEntity)
	testutil.Eq(t, "nothing written", f.CommitState(t, gid), before)

	commitIn(t, f.Owner, gid, commitBody(t, w, map[string]bundleRef{"ka": {ID: strings.Repeat("i", 64), Key: "b1"}}))
	testutil.Eq(t, "kinds", rowKinds(t, f), []string{"normal", "import"})
	testutil.Eq(t, "bundle rows", bundleRows(t, f.AppEnv, gid), []bundleRow{{Key: "ka"}, {Key: "main"}})
}

// conflictWorkspace is what a 409 conflict hands back: the half-merged workspace, once as JSON to resubmit
// and once as the bundle of each of its blueprints ("-" when it has none).
type conflictWorkspace struct {
	raw     map[string]any
	bundles map[string]string
}

func (f *fixture) mustConflict(t *testing.T, c *testutil.Client, body any) conflictWorkspace {
	t.Helper()
	r := c.Post(t, f.path("blueprint-commits"), body).MustReason(t, http.StatusConflict, "conflict")
	var typed struct {
		Workspace struct {
			Blueprints map[string]struct {
				Bundle *bundleRef `json:"bundle"`
			} `json:"blueprints"`
		} `json:"workspace"`
	}
	r.JSON(t, &typed)
	var raw struct {
		Workspace map[string]any `json:"workspace"`
	}
	r.JSON(t, &raw)
	out := conflictWorkspace{raw: raw.Workspace, bundles: map[string]string{}}
	for k, b := range typed.Workspace.Blueprints {
		out.bundles[k] = "-"
		if b.Bundle != nil {
			out.bundles[k] = b.Bundle.ID + "/" + b.Bundle.Key
		}
	}
	return out
}

// conflictSetup commits main (r1 named 记录) with ka, kb and kc, then the owner renames r1 to 他的; the
// workspace the admin then sends on the stale base renames r1 to 我的 and changes ka's and kb's graphs, and
// sends kc as the head has it.
func conflictSetup(t *testing.T, f *fixture) (int64, bp.Workspace) {
	t.Helper()
	main := func(name string) bp.Workspace {
		return bp.Body(nil).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r1").Name(name)))
	}
	w1 := main("记录").WithSub(sub("ka", "甲")).WithSub(sub("kb", "乙")).WithSub(sub("kc", "丙"))
	c1 := f.commit(t, f.Owner, w1)
	f.Clock.Set(t0.Add(time.Minute))
	theirs := main("他的")
	theirs.Base = &c1
	f.commit(t, f.Owner, theirs)
	f.Clock.Set(t0.Add(2 * time.Minute))
	mine := main("我的")
	mine.Base = &c1
	mine = mine.WithSub(bp.Sub("ka", bp.Message).Name("甲").Chain(bp.AddLabels("replaced").Ref("x1"))).
		WithSub(bp.Sub("kb", bp.Message).Name("乙").Chain(bp.AddLabels("changed").Ref("x1"))).
		WithSub(sub("kc", "丙"))
	return c1, mine
}

// resubmit commits the workspace a conflict handed back as it is, its base being the head it names.
func (f *fixture) resubmit(t *testing.T, c *testutil.Client, cw conflictWorkspace) int64 {
	t.Helper()
	body := maps.Clone(cw.raw)
	body["message"] = ""
	return commitIn(t, c, f.Group.ID, body)
}

// conflictBundles is the bundle request of the conflicting workspace: ka replaced from bundle X, kc sent
// with bundle Y but as the head has it; kb and main carry none.
var conflictBundles = map[string]bundleRef{"ka": {ID: bundleX, Key: "b1"}, "kc": {ID: bundleY, Key: "b2"}}

// 用户裁定 (修疑似缺陷 1): a 409 conflict hands each blueprint of its workspace back with the bundle the
// request sent it with, the head having it or not: ka (replaced) gets X/b1 back; kb and main, sent without
// one, have none; kc, sent with a bundle but equal to the head, is not in the workspace at all. Nothing is
// written.
func TestImportKind_AConflictHandsTheBundleBackOnAReplacedSubBlueprint(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	_, mine := conflictSetup(t, f)
	before := f.CommitState(t, gid)

	cw := f.mustConflict(t, f.Admin, commitBody(t, mine, conflictBundles))
	testutil.Eq(t, "bundles of the returned workspace", cw.bundles, map[string]string{"ka": bundleX + "/b1", "kb": "-", "main": "-"})
	testutil.Eq(t, "nothing written by the conflict", f.CommitState(t, gid), before)
}

// Resubmitting that workspace as it is commits an import; the rows that exist keep their bundle columns
// as they were (none).
func TestImportKind_AResubmittedConflictOfAReplacementIsAnImport(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	_, mine := conflictSetup(t, f)
	rows := bundleRows(t, f.AppEnv, gid)
	testutil.Eq(t, "bundle rows before", rows, []bundleRow{{Key: "ka"}, {Key: "kb"}, {Key: "kc"}, {Key: "main"}})
	cw := f.mustConflict(t, f.Admin, commitBody(t, mine, conflictBundles))

	f.Clock.Set(t0.Add(3 * time.Minute))
	f.resubmit(t, f.Admin, cw)
	testutil.Eq(t, "kinds", rowKinds(t, f), []string{"normal", "normal", "import"})
	testutil.Eq(t, "history", historyKinds(t, f.Owner, gid), []string{"import", "normal", "normal"})
	testutil.Eq(t, "bundle rows after the resubmission", bundleRows(t, f.AppEnv, gid), rows)
}

// Control: the same conflict without any bundle hands back none, and the resubmission is normal.
func TestImportKind_AConflictWithoutABundleResubmitsANormalCommit(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	_, mine := conflictSetup(t, f)
	before := f.CommitState(t, gid)

	cw := f.mustConflict(t, f.Admin, commitBody(t, mine, nil))
	testutil.Eq(t, "bundles of the returned workspace", cw.bundles, map[string]string{"ka": "-", "kb": "-", "main": "-"})
	testutil.Eq(t, "nothing written by the conflict", f.CommitState(t, gid), before)

	f.Clock.Set(t0.Add(3 * time.Minute))
	f.resubmit(t, f.Admin, cw)
	testutil.Eq(t, "kinds", rowKinds(t, f), []string{"normal", "normal", "normal"})
	testutil.Eq(t, "history", historyKinds(t, f.Owner, gid), []string{"normal", "normal", "normal"})
}
