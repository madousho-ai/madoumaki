//go:build integration

package commits_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// startMini is start on miniredis, whose TTLs stand still until FastForward: the 5-second window
// of the check rate limit then neither runs out halfway nor shortens Retry-After.
func startMini(t *testing.T) *fixture {
	t.Helper()
	f := start(t, func(o *testutil.AppOptions) { o.UseMiniredis = true })
	if f.Miniredis == nil {
		t.Fatal("UseMiniredis gave no miniredis")
	}
	return f
}

func (f *fixture) checkIn(t *testing.T, c *testutil.Client, groupID int64, w any) *testutil.Resp {
	t.Helper()
	return c.Post(t, testutil.GroupPath(groupID, "blueprint-check"), w)
}

func checkRateKey(groupID, userID int64) string {
	return "mdm:rl:check:" + strconv.FormatInt(groupID, 10) + ":" + strconv.FormatInt(userID, 10)
}

// H1, H2: the 11th check by one user in one group within 5 seconds is 429 rate_limited with
// Retry-After; another user in the group, the same user in another group and commits are not
// held back, and once the window is over the user checks again.
func TestH1H2_CheckIsRateLimitedPerUserAndGroup(t *testing.T) {
	t.Parallel()
	f := startMini(t)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	w := bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r2")))

	for i := 1; i <= 10; i++ {
		f.checkIn(t, f.Owner, gid, w).MustStatus(t, http.StatusOK)
	}
	r := f.checkIn(t, f.Owner, gid, w).MustReason(t, http.StatusTooManyRequests, "rate_limited")
	testutil.Eq(t, "Retry-After", r.Header.Get("Retry-After"), "5")
	n, err := f.Valkey.Exists(t.Context(), checkRateKey(gid, ownerID)).Result()
	if err != nil {
		t.Fatal(err)
	}
	testutil.Eq(t, "owner's counter key", n, int64(1))

	f.checkIn(t, f.Admin, gid, w).MustStatus(t, http.StatusOK)
	f.checkIn(t, f.Owner, other.ID, bp.Body(nil)).MustStatus(t, http.StatusOK)
	f.mustCommit(t, f.Owner, w, "")

	f.Miniredis.FastForward(5 * time.Second)
	f.checkIn(t, f.Owner, gid, bp.HeadBody(t, f, gid)).MustStatus(t, http.StatusOK)
}

// H3: with Valkey failing, checks are let through instead of refused, any number of them; the limit
// applies again once Valkey is back.
func TestH3_CheckPassesWhenValkeyIsDown(t *testing.T) {
	t.Parallel()
	f := startMini(t)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	w := bp.Body(&c1)

	f.Miniredis.SetError("ERR injected")
	codes := []int{}
	for range 12 {
		codes = append(codes, f.checkIn(t, f.Owner, gid, w).Status)
	}
	f.Miniredis.SetError("")
	testutil.Eq(t, "statuses while Valkey is down", codes, []int{200, 200, 200, 200, 200, 200, 200, 200, 200, 200, 200, 200})

	for range 10 {
		f.checkIn(t, f.Owner, gid, w).MustStatus(t, http.StatusOK)
	}
	f.checkIn(t, f.Owner, gid, w).MustReason(t, http.StatusTooManyRequests, "rate_limited")
}

// padded is body as JSON with whitespace after its opening brace up to size bytes: still the same
// value, only bigger on the wire.
func padded(t *testing.T, body any, size int) []byte {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) >= size {
		t.Fatalf("body is %d bytes already, over %d", len(raw), size)
	}
	return append([]byte("{"+strings.Repeat(" ", size-len(raw))), raw[1:]...)
}

// H4, H5: check and commit take a 2 MiB body (huma's default limit of 1 MiB does not apply) and
// refuse a 9 MiB one with 413, writing nothing.
func TestH4H5_CheckAndCommitBodyLimit(t *testing.T) {
	// Not parallel: the subtests must run in order between the steps around them, which they would not
	// as parallel subtests, and tparallel wants a parallel test's subtests parallel too.
	f := startMini(t)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	w := bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r2")))
	before := f.CommitState(t, gid)

	for _, c := range []struct {
		name string
		path string
		body any
	}{
		{"check", "blueprint-check", w},
		{"commit", "blueprint-commits", w.WithMessage("")},
	} {
		t.Run(c.name+" 9 MiB", func(t *testing.T) {
			f.Owner.Post(t, f.path(c.path), padded(t, c.body, 9<<20)).MustStatus(t, http.StatusRequestEntityTooLarge)
			testutil.Eq(t, "database", f.CommitState(t, gid), before)
		})
	}

	var chk checkResult
	f.Owner.Post(t, f.path("blueprint-check"), padded(t, w, 2<<20)).MustStatus(t, http.StatusOK).JSON(t, &chk)
	testutil.Eq(t, "main errors of the 2 MiB check", chk.Blueprints["main"].Errors, []problem{})
	var r commitResult
	f.Owner.Post(t, f.path("blueprint-commits"), padded(t, w.WithMessage("大的"), 2<<20)).MustStatus(t, http.StatusCreated).JSON(t, &r)
	testutil.Eq(t, "head after the 2 MiB commit", f.HeadCommitID(t, gid), r.Commit.ID)
	testutil.Eq(t, "commits after the 2 MiB commit", len(f.CommitRows(t, gid)), 2)
}

// H6, the check part: members and strangers cannot see the group, so they get 404 (tasks.md says
// 403; the project-wide rule is 404).
func TestH6_CheckByNonManagerIsNotFound(t *testing.T) {
	t.Parallel()
	f := startMini(t)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	w := bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r2")))

	for _, c := range []struct {
		name string
		cl   *testutil.Client
	}{{"member", f.Member}, {"stranger", f.Login(t, strangerID)}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f.checkIn(t, c.cl, gid, w).MustStatus(t, http.StatusNotFound)
		})
	}
	f.checkIn(t, f.Admin, gid, w).MustStatus(t, http.StatusOK)
}

// R14: a workspace may change at most the sub blueprint limit + 1 blueprints. Sub blueprints over a
// limit Root lowered later keep running and may be changed, a limit + 1 at a time.
func TestChangedBlueprintsAreAtMostTheSubLimitPlusOne(t *testing.T) {
	// Not parallel: the subtests must run in order between the steps around them, which they would not
	// as parallel subtests, and tparallel wants a parallel test's subtests parallel too.
	f := startMini(t)
	gid := f.Group.ID
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(recordChain()).WithSub(adSub()).WithSub(spamSub()), "").Commit.ID
	f.Root(t).Put(t, "/api/root/groups/"+idStr(gid)+"/limits", map[string]any{"blueprint_limit": 1, "llm_upstream_limit": nil}).
		MustStatus(t, http.StatusOK)
	before := f.CommitState(t, gid)

	main2 := bp.Chain(bp.Message, bp.Record().Ref("r2"))
	ad2 := bp.Sub(adKey, bp.Message).Name("广告检测").Chain(bp.AddLabels("ad").Ref("x1"))
	spam2 := bp.Sub(spamKey, bp.Message).Name("刷屏检测").Chain(bp.AddLabels("spam").Ref("x1"))
	three := bp.Body(&c1).WithMain(main2).WithSub(ad2).WithSub(spam2)

	for _, c := range []struct {
		name string
		path string
		body any
	}{{"check", "blueprint-check", three}, {"commit", "blueprint-commits", three.WithMessage("")}} {
		t.Run(c.name, func(t *testing.T) {
			var body errorBody
			f.Owner.Post(t, f.path(c.path), c.body).MustReason(t, http.StatusUnprocessableEntity, "invalid_input").JSON(t, &body)
			testutil.Eq(t, "errors", body.Errors, []errorDetail{{Location: "body.blueprints", Message: "too_many"}})
			testutil.Eq(t, "database", f.CommitState(t, gid), before)
		})
	}

	f.checkIn(t, f.Owner, gid, bp.Body(&c1).WithMain(main2).WithSub(ad2)).MustStatus(t, http.StatusOK)
	f.mustCommit(t, f.Owner, bp.Body(&c1).WithMain(main2).WithSub(ad2), "")
}

// labelsChain is the message line through n add-labels nodes; with the three event sources the main
// blueprint then has n + 3 nodes.
func labelsChain(n int) bp.Workspace {
	chain := make([]bp.Node, n)
	for i := range chain {
		chain[i] = bp.AddLabels("x")
	}
	return bp.Body(nil).WithMain(bp.Chain(bp.Message, chain...))
}

// R14: a blueprint has at most 50 nodes, event sources included. 50 commits; 51 is refused by check
// and commit alike before any check of the graph, with 422 invalid_input, writing nothing.
func TestBlueprintIsAtMostFiftyNodes(t *testing.T) {
	// Not parallel: the subtests must run in order between the steps around them, which they would not
	// as parallel subtests, and tparallel wants a parallel test's subtests parallel too.
	f := startMini(t)
	gid := f.Group.ID
	before := f.CommitState(t, gid)

	over := labelsChain(48)
	for _, c := range []struct {
		name string
		path string
		body any
	}{{"check", "blueprint-check", over}, {"commit", "blueprint-commits", over.WithMessage("")}} {
		t.Run(c.name, func(t *testing.T) {
			var body errorBody
			f.Owner.Post(t, f.path(c.path), c.body).MustReason(t, http.StatusUnprocessableEntity, "invalid_input").JSON(t, &body)
			testutil.Eq(t, "errors", body.Errors, []errorDetail{{Location: "body.blueprints/main/graph/nodes", Message: "too_many_nodes"}})
			testutil.Eq(t, "database", f.CommitState(t, gid), before)
		})
	}

	at := labelsChain(47)
	var chk checkResult
	f.checkIn(t, f.Owner, gid, at).MustStatus(t, http.StatusOK).JSON(t, &chk)
	testutil.Eq(t, "check errors of 50 nodes", chk.Blueprints["main"].Errors, []problem{})
	f.mustCommit(t, f.Owner, at, "")
}

type patched struct {
	ID          int64   `json:"id"`
	Key         string  `json:"key"`
	IsMain      bool    `json:"is_main"`
	Description string  `json:"description"`
	DebugUntil  *string `json:"debug_until"`
}

// US4 场景 8: description and debug mode take effect at once and make no commit. A blueprint that was
// never committed has no row: debug mode cannot be turned on for it; its description is written by
// the commit that creates it (and only by that one), after which it is edited on the row.
func TestUS4S8_DebugNeedsACommitDescriptionComesWithTheFirst(t *testing.T) {
	t.Parallel()
	f := startMini(t)
	gid := f.Group.ID
	testutil.Eq(t, "main ID before the first commit", f.list(t).Blueprints[0].ID, int64(0))
	for _, body := range []map[string]any{{"debug": true}, {"description": "先填"}} {
		f.Owner.Patch(t, f.path("blueprints", "0"), body).MustStatus(t, http.StatusNotFound)
	}
	testutil.Eq(t, "blueprint rows after the refused patches", f.BlueprintRows(t, gid), []testutil.BlueprintRow{})

	mainDesc := "主蓝图说明"
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).
		WithBlueprint("main", bp.WorkspaceBlueprint{Name: "主蓝图", Graph: recordChain(), Description: &mainDesc}).
		WithSub(bp.Sub(adKey, bp.Message).Name("广告检测").Describe("拦广告").Chain(bp.AddLabels("spam").Ref("x1"))), "").Commit.ID
	mainID, adID := bp.MainID(t, f, gid), bp.BlueprintID(t, f, gid, adKey)
	rows := func(adNext int, mainD, adD string) []testutil.BlueprintRow {
		return []testutil.BlueprintRow{
			{ID: adID, Key: adKey, IsMain: "null", NextVersion: adNext, Description: adD, CreatedBy: ownerID},
			{ID: mainID, Key: "main", IsMain: "true", NextVersion: 2, Description: mainD, CreatedBy: ownerID},
		}
	}
	testutil.Eq(t, "descriptions written by the first commit", byKey(f.BlueprintRows(t, gid)), rows(2, "主蓝图说明", "拦广告"))

	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.mustCommit(t, f.Owner, bp.Body(&c1).WithSub(bp.Sub(adKey, bp.Message).Name("广告检测").Describe("改了").Chain(bp.AddLabels("ad").Ref("x1"))), "").Commit.ID
	testutil.Eq(t, "descriptions after a later commit carrying one", byKey(f.BlueprintRows(t, gid)), rows(3, "主蓝图说明", "拦广告"))
	before := f.CommitState(t, gid)

	f.Clock.Set(t0.Add(2 * time.Minute))
	on := "2026-12-31T08:02:00Z"
	testutil.Eq(t, "debug on", testutil.Do[patched](t, f.Admin, http.MethodPatch, f.path("blueprints", idStr(adID)), map[string]any{"debug": true}, http.StatusOK),
		patched{ID: adID, Key: adKey, Description: "拦广告", DebugUntil: &on})
	testutil.Eq(t, "listed debug mode", debugUntil(testutil.Do[blueprintSettingsList](t, f.Owner, http.MethodGet, f.path("blueprints"), nil, http.StatusOK)),
		map[string]string{adKey: on})
	testutil.Eq(t, "debug off", testutil.Do[patched](t, f.Owner, http.MethodPatch, f.path("blueprints", idStr(adID)), map[string]any{"debug": false}, http.StatusOK),
		patched{ID: adID, Key: adKey, Description: "拦广告"})

	long := strings.Repeat("说", 200)
	testutil.Eq(t, "200-rune description", testutil.Do[patched](t, f.Owner, http.MethodPatch, f.path("blueprints", idStr(mainID)), map[string]any{"description": long}, http.StatusOK),
		patched{ID: mainID, Key: "main", IsMain: true, Description: long})
	for _, c := range []struct{ desc, code string }{{long + "说", "too_long"}, {"一行\n两行", "invalid_chars"}} {
		var body errorBody
		f.Owner.Patch(t, f.path("blueprints", idStr(mainID)), map[string]any{"description": c.desc}).
			MustReason(t, http.StatusUnprocessableEntity, "invalid_input").JSON(t, &body)
		testutil.Eq(t, "errors of "+c.code, body.Errors, []errorDetail{{Location: "body.description", Message: c.code}})
	}
	testutil.Eq(t, "blueprint rows after the patches", byKey(f.BlueprintRows(t, gid)), rows(3, long, "拦广告"))
	// Only the descriptions above changed: no commit, item or version was written.
	testutil.Eq(t, "head after the patches", f.HeadCommitID(t, gid), c2)
	testutil.Eq(t, "commit rows after the patches", f.CommitRows(t, gid), before.Commits)
	testutil.Eq(t, "item rows after the patches", f.ItemRows(t, gid), before.Items)
	testutil.Eq(t, "version rows after the patches", f.VersionRows(t, gid), before.Versions)

	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	mustCommitIn(t, f, other.ID, bp.Body(nil).WithMain(recordChain()))
	f.Owner.Patch(t, testutil.GroupPath(other.ID, "blueprints", idStr(adID)), map[string]any{"debug": true}).MustStatus(t, http.StatusNotFound)
	f.Member.Patch(t, f.path("blueprints", idStr(adID)), map[string]any{"debug": true}).MustStatus(t, http.StatusNotFound)
}
