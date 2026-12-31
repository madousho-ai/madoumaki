//go:build integration

package bundle_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/authz"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

const (
	bundleX = "01JBUNDLEXXXXXXXXXXXXXXXXX"
	bundleY = "01JBUNDLEYYYYYYYYYYYYYYYYY"
)

// T141 (spec US8 scenario 7, FR-125): the KV keys the bundle uses that this group already has. A key only
// another group has, or none has, is not listed.
func TestImportPreviewListsTheBundlesKVKeysTheGroupAlreadyHas(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	setString(t, f.Owner, gid, "antispam:ad:hits", "1")
	setString(t, f.Owner, gid, "other", "x")
	setString(t, f.Owner, other.ID, "antispam:none", "1")

	testutil.Eq(t, "preview", mustPreview(t, f.Owner, gid, previewReq{BundleID: bundleX, KVKeys: []string{"antispam:ad:hits", "antispam:none", "other2"}}),
		previewAnswer{KVCollisions: []string{"antispam:ad:hits"}, Imported: []importedItem{}})
	testutil.Eq(t, "preview with no key the group has", mustPreview(t, f.Owner, gid, previewReq{BundleID: bundleX, KVKeys: []string{"antispam:none"}}),
		previewAnswer{KVCollisions: []string{}, Imported: []importedItem{}})
}

// 契约外: a template collides when an existing key starts with its literal text before {{; a template with
// no literal start is skipped. The collision listed is the template as the bundle has it.
func TestImportPreviewMatchesATemplateByItsLiteralStart(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	setString(t, f.Owner, gid, "antispam:warn:42", "1")
	setString(t, f.Owner, gid, "42:warn", "1")

	testutil.Eq(t, "preview", mustPreview(t, f.Owner, gid, previewReq{BundleID: bundleX, KVTemplates: []string{
		"antispam:warn:{{ evt.sender.id }}", "antispam:mute:{{ evt.sender.id }}", "{{ evt.sender.id }}:warn",
	}}), previewAnswer{KVCollisions: []string{"antispam:warn:{{ evt.sender.id }}"}, Imported: []importedItem{}})
}

// H12: whoever may import but not view the group KV store learns nothing about its keys. The roles of
// this codebase give every 「管」 holder 「查看群KV库」 too, so the test narrows group.kv.view to the owner
// for its app; it does not run in parallel, so no other test sees the changed table. Control: the owner,
// who still may view it, gets the collision.
func TestH12_ImportPreviewByWhoCannotViewTheGroupKVListsNoCollision(t *testing.T) {
	was := authz.Table[authz.ActionGroupKVView]
	authz.Table[authz.ActionGroupKVView] = authz.Entry{Types: []string{store.AdminTypeOwner}}
	t.Cleanup(func() { authz.Table[authz.ActionGroupKVView] = was })
	f := start(t, nil)
	gid := f.Group.ID
	setString(t, f.Owner, gid, "antispam:ad:hits", "1")
	kvEntry(t, f.Admin, gid, "antispam:ad:hits").MustStatus(t, http.StatusForbidden)

	req := previewReq{BundleID: bundleX, KVKeys: []string{"antispam:ad:hits"}, KVTemplates: []string{"antispam:{{ evt.sender.id }}"}}
	testutil.Eq(t, "admin's preview", mustPreview(t, f.Admin, gid, req), previewAnswer{KVCollisions: []string{}, Imported: []importedItem{}})
	testutil.Eq(t, "owner's preview", mustPreview(t, f.Owner, gid, req),
		previewAnswer{KVCollisions: []string{"antispam:ad:hits", "antispam:{{ evt.sender.id }}"}, Imported: []importedItem{}})
}

func sub(key, name string) bp.Blueprint {
	return bp.Sub(key, bp.Message).Name(name).Chain(bp.AddLabels(key).Ref("x1"))
}

// T141 + T144: a commit writes bundle_id and bundle_key on the sub blueprints it creates from a bundle;
// the preview names the ones of that bundle, by bundle_key, filtered by the keys asked (none = all).
// 契约外: the main blueprint gets no bundle even when its first commit carries one; a blueprint that
// already exists keeps having none; only blueprints still in the head are listed, under their head name.
func TestImportPreviewListsTheSubBlueprintsImportedFromTheBundleBefore(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	w := bp.Body(nil).WithMain(bp.Chain(bp.Message, bp.Call("ka").Ref("call1"), bp.Record().Ref("r1"))).
		WithSub(sub("ka", "甲")).WithSub(sub("kb", "乙")).WithSub(sub("kc", "丙")).WithSub(sub("kd", "丁"))
	c1 := commitIn(t, f.Owner, gid, commitBody(t, w, map[string]bundleRef{
		"main": {ID: bundleX, Key: "bm"},
		"ka":   {ID: bundleX, Key: "b1"},
		"kb":   {ID: bundleX, Key: "b2"},
		"kc":   {ID: bundleY, Key: "b1"},
	}))
	testutil.Eq(t, "bundle rows", bundleRows(t, f.AppEnv, gid), []bundleRow{
		{Key: "ka", BundleID: bundleX, BundleKey: "b1"},
		{Key: "kb", BundleID: bundleX, BundleKey: "b2"},
		{Key: "kc", BundleID: bundleY, BundleKey: "b1"},
		{Key: "kd"},
		{Key: "main"},
	})
	ka, kb := bp.BlueprintID(t, f, gid, "ka"), bp.BlueprintID(t, f, gid, "kb")
	both := []importedItem{{BundleKey: "b1", ID: ka, Key: "ka", Name: "甲"}, {BundleKey: "b2", ID: kb, Key: "kb", Name: "乙"}}
	testutil.Eq(t, "bundle X, its keys", mustPreview(t, f.Admin, gid, previewReq{BundleID: bundleX, Keys: []string{"b1", "b2", "b3"}}).Imported, both)
	testutil.Eq(t, "bundle X, no keys", mustPreview(t, f.Admin, gid, previewReq{BundleID: bundleX}).Imported, both)
	testutil.Eq(t, "bundle X, b2", mustPreview(t, f.Admin, gid, previewReq{BundleID: bundleX, Keys: []string{"b2"}}).Imported, both[1:])
	testutil.Eq(t, "another bundle", mustPreview(t, f.Admin, gid, previewReq{BundleID: "01JBUNDLEZZZZZZZZZZZZZZZZZ"}).Imported, []importedItem{})

	f.Clock.Set(t0.Add(time.Minute))
	w = bp.Body(&c1).WithSub(sub("ka", "甲2")).WithSub(bp.Sub("kd", bp.Message).Name("丁").Chain(bp.AddLabels("new").Ref("x1"))).WithDeleted("kb")
	commitIn(t, f.Owner, gid, commitBody(t, w, map[string]bundleRef{"ka": {ID: bundleY, Key: "b9"}, "kd": {ID: bundleX, Key: "b3"}}))
	testutil.Eq(t, "bundle rows after the second commit", bundleRows(t, f.AppEnv, gid), []bundleRow{
		{Key: "ka", BundleID: bundleX, BundleKey: "b1"},
		{Key: "kb", BundleID: bundleX, BundleKey: "b2"},
		{Key: "kc", BundleID: bundleY, BundleKey: "b1"},
		{Key: "kd"},
		{Key: "main"},
	})
	testutil.Eq(t, "bundle X after kb left the head", mustPreview(t, f.Admin, gid, previewReq{BundleID: bundleX}).Imported,
		[]importedItem{{BundleKey: "b1", ID: ka, Key: "ka", Name: "甲2"}})
}

// T144「新建的蓝图也带上 bundle 标识」on the merge path: a stale base merges, and the sub blueprint the merge
// creates keeps where it came from.
func TestAMergeCommitWritesTheBundleOfTheSubBlueprintItCreates(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(recordChain()))
	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.commit(t, f.Owner, bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r2"))))
	f.Clock.Set(t0.Add(2 * time.Minute))
	merged := commitIn(t, f.Admin, gid, commitBody(t, bp.Body(&c1).WithSub(sub("km", "导入的")), map[string]bundleRef{"km": {ID: bundleX, Key: "bk"}}))

	rows := f.CommitRows(t, gid)
	kinds := []string{}
	for _, r := range rows {
		kinds = append(kinds, r.Kind)
	}
	testutil.Eq(t, "commit kinds", kinds, []string{"normal", "normal", "mine", "merge"})
	testutil.Eq(t, "merge commit", rows[3].ID, merged)
	testutil.Eq(t, "first parent of the merge commit", rows[3].Parent, c2)
	testutil.Eq(t, "bundle rows", bundleRows(t, f.AppEnv, gid), []bundleRow{{Key: "km", BundleID: bundleX, BundleKey: "bk"}, {Key: "main"}})
	testutil.Eq(t, "preview", mustPreview(t, f.Admin, gid, previewReq{BundleID: bundleX}).Imported,
		[]importedItem{{BundleKey: "bk", ID: bp.BlueprintID(t, f, gid, "km"), Key: "km", Name: "导入的"}})
}

// A merge that conflicts hands the half-merged workspace back with the new sub blueprint's description and
// bundle, so committing the resolved workspace still records the import; nothing is written.
func TestAConflictKeepsTheBundleAndDescriptionOfANewSubBlueprint(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r1").Name("记录"))))
	f.Clock.Set(t0.Add(time.Minute))
	f.commit(t, f.Owner, bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r1").Name("他的"))))
	before := f.CommitState(t, gid)

	mine := bp.Sub("kn", bp.Message).Name("导入的").Describe("新简介").Chain(bp.AddLabels("n").Ref("x1"))
	w := bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r1").Name("我的"))).WithSub(mine)
	r := f.Admin.Post(t, f.path("blueprint-commits"), commitBody(t, w, map[string]bundleRef{"kn": {ID: bundleX, Key: "bn"}})).
		MustReason(t, http.StatusConflict, "conflict")
	var body struct {
		Workspace struct {
			Blueprints map[string]struct {
				Name        string     `json:"name"`
				Description *string    `json:"description"`
				Bundle      *bundleRef `json:"bundle"`
			} `json:"blueprints"`
		} `json:"workspace"`
	}
	r.JSON(t, &body)
	kn := body.Workspace.Blueprints["kn"]
	testutil.Eq(t, "kn's description", kn.Description, ptr("新简介"))
	testutil.Eq(t, "kn's bundle", kn.Bundle, &bundleRef{ID: bundleX, Key: "bn"})
	testutil.Eq(t, "nothing written", f.CommitState(t, gid), before)
}

// The preview needs 「管」 and a bundle ID of 1 to 64 characters (契约外: the request rules).
func TestImportPreviewRefusesABadRequest(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	testutil.Eq(t, "empty bundle id", problems(t, previewIn(t, f.Owner, gid, previewReq{}), "invalid_input"),
		[]problem{{Location: "body.bundle_id", Code: "required"}})
	// The 64-character limit is the request schema's, so huma answers before the service: no reason header and
	// its own message, at the same location.
	var tooLong errorBody
	previewIn(t, f.Owner, gid, previewReq{BundleID: strings.Repeat("x", 65)}).MustStatus(t, http.StatusUnprocessableEntity).JSON(t, &tooLong)
	locs := []string{}
	for _, d := range tooLong.Errors {
		locs = append(locs, d.Location)
	}
	testutil.Eq(t, "65-character bundle id", locs, []string{"body.bundle_id"})
	mustPreview(t, f.Owner, gid, previewReq{BundleID: strings.Repeat("x", 64)})
	previewIn(t, f.Member, gid, previewReq{BundleID: bundleX}).MustStatus(t, http.StatusNotFound)
}
