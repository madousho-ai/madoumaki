//go:build integration

package commits_test

import (
	"cmp"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// T114: "正在编辑" (contracts/http-ui.md PUT /blueprint-presence, data-model §2 mdm:bp:editors, research
// R16): each report carries the tab, the open blueprint and the uncommitted ones; the answer lists the
// other editors and the head; an entry not reported for over 60 seconds is gone.

type presenceReport struct {
	Tab   string   `json:"tab"`
	Open  string   `json:"open"`
	Dirty []string `json:"dirty"`
}

type presenceEditor struct {
	User  actorRef `json:"user"`
	Open  string   `json:"open"`
	Dirty []string `json:"dirty"`
}

type presenceAnswer struct {
	Editors []presenceEditor `json:"editors"`
	Head    *commitRef       `json:"head"`
}

type presenceFixture struct {
	*fixture

	app *testutil.Clock
}

// startPresence moves every clock together: the app's and the blueprint service's frozen one, so
// presence expires on the test's time whichever of them it reads.
func startPresence(t *testing.T) *presenceFixture {
	t.Helper()
	app := testutil.NewClock()
	app.Set(t0)
	f := start(t, func(o *testutil.AppOptions) { o.Clock, o.UseMiniredis = app, true })
	if f.Miniredis == nil {
		t.Fatal("UseMiniredis gave no miniredis")
	}
	return &presenceFixture{fixture: f, app: app}
}

func (f *presenceFixture) at(d time.Duration) {
	f.Clock.Set(t0.Add(d))
	f.app.Set(t0.Add(d))
}

func (f *presenceFixture) report(t *testing.T, c *testutil.Client, tab, open string, dirty ...string) presenceAnswer {
	t.Helper()
	if dirty == nil {
		dirty = []string{}
	}
	a := testutil.Do[presenceAnswer](t, c, http.MethodPut, f.path("blueprint-presence"), presenceReport{Tab: tab, Open: open, Dirty: dirty}, http.StatusOK)
	slices.SortFunc(a.Editors, func(x, y presenceEditor) int {
		return cmp.Or(cmp.Compare(x.User.TelegramID, y.User.TelegramID), cmp.Compare(x.Open, y.Open))
	})
	return a
}

// presenceHead is the head commit's ID in a, 0 when there is none.
func presenceHead(a presenceAnswer) int64 {
	if a.Head == nil {
		return 0
	}
	return a.Head.ID
}

func ownerEditor(open string, dirty ...string) presenceEditor {
	if dirty == nil {
		dirty = []string{}
	}
	return presenceEditor{User: owner(), Open: open, Dirty: dirty}
}

// H8: two tabs report; one goes on reporting and the other stops. 31 seconds on both are listed, 61
// seconds after its last report the silent tab is gone while the other is still there, and 61 seconds
// after the other's last report that one is gone as well.
func TestH8_ATabThatStopsReportingIsGoneAfter60Seconds(t *testing.T) {
	t.Parallel()
	f := startPresence(t)
	f.commitMain(t, nil, recordChain())
	f.report(t, f.Owner, "o1", "main")
	f.report(t, f.Owner, "o2", adKey, adKey)

	f.at(30 * time.Second)
	f.report(t, f.Owner, "o1", "main")
	f.at(31 * time.Second)
	testutil.Eq(t, "editors after 31s", f.report(t, f.Admin, "a1", "main").Editors,
		[]presenceEditor{ownerEditor(adKey, adKey), ownerEditor("main")})

	f.at(61 * time.Second)
	testutil.Eq(t, "editors after 61s", f.report(t, f.Admin, "a1", "main").Editors, []presenceEditor{ownerEditor("main")})

	f.at(91 * time.Second)
	testutil.Eq(t, "editors after 91s", f.report(t, f.Admin, "a1", "main").Editors, []presenceEditor{})
}

// US5 scenario 11: another user sees which blueprint someone has open and which they have not
// committed, and not their own entry; it is only a hint, so both go on committing.
func TestUS5S11_AnotherUserSeesWhatIsOpenAndUncommitted(t *testing.T) {
	t.Parallel()
	f := startPresence(t)
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(callMain()).WithSub(adSub()), "").Commit.ID

	first := f.report(t, f.Owner, "o1", adKey, adKey, "main")
	testutil.Eq(t, "editors the first editor sees", first.Editors, []presenceEditor{})

	f.at(10 * time.Second)
	testutil.Eq(t, "editors the admin sees", f.report(t, f.Admin, "a1", "main").Editors,
		[]presenceEditor{ownerEditor(adKey, adKey, "main")})
	f.at(20 * time.Second)
	testutil.Eq(t, "editors the owner sees", f.report(t, f.Owner, "o1", adKey, adKey, "main").Editors,
		[]presenceEditor{{User: admin(), Open: "main", Dirty: []string{}}})

	f.at(time.Minute)
	f.mustCommit(t, f.Admin, bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Call(adKey), bp.Record().Ref("r2"))), "")
}

// US5 scenario 12: once someone commits a blueprint you are changing, your next report answers with
// the new head, who committed it and what it changed; before that it answers with the head you based on.
func TestUS5S12_TheNextReportBringsACommitOfABlueprintYouChange(t *testing.T) {
	t.Parallel()
	f := startPresence(t)
	c1 := f.commitMain(t, nil, recordChain())

	a := f.report(t, f.Admin, "a1", "main", "main")
	testutil.Eq(t, "head before", a.Head, &commitRef{ID: c1, CommittedBy: owner(), CreatedAt: "2026-12-30T08:00:00Z", Changed: []string{"main"}})

	f.at(10 * time.Second)
	c2 := f.commitMain(t, &c1, bp.Chain(bp.Message, bp.Record().Ref("r2")))
	f.at(30 * time.Second)
	a = f.report(t, f.Admin, "a1", "main", "main")
	testutil.Eq(t, "head after the owner's commit", a.Head, &commitRef{ID: c2, CommittedBy: owner(), CreatedAt: "2026-12-30T08:00:10Z", Changed: []string{"main"}})
}

// With Valkey down a report answers 200 with no editors and the head, and editing goes on: the check
// and the commit still work. Once Valkey is back, reports are listed again.
func TestPresenceWithValkeyDownListsNobodyAndEditingGoesOn(t *testing.T) {
	t.Parallel()
	f := startPresence(t)
	c1 := f.commitMain(t, nil, recordChain())
	f.report(t, f.Owner, "o1", "main", "main")

	f.Miniredis.SetError("ERR injected")
	a := f.report(t, f.Admin, "a1", "main")
	f.checkIn(t, f.Admin, f.Group.ID, bp.Body(&c1)).MustStatus(t, http.StatusOK)
	f.at(time.Minute)
	c2 := f.commitMain(t, &c1, bp.Chain(bp.Message, bp.Record().Ref("r2")))
	f.Miniredis.SetError("")
	testutil.Eq(t, "answer while Valkey is down", []any{a.Editors, presenceHead(a)}, []any{[]presenceEditor{}, c1})

	f.at(time.Minute + 10*time.Second)
	f.report(t, f.Owner, "o1", "main", "main")
	b := f.report(t, f.Admin, "a1", "main")
	testutil.Eq(t, "answer once Valkey is back", []any{b.Editors, presenceHead(b)}, []any{[]presenceEditor{ownerEditor("main", "main")}, c2})
}

// Reporting is "管" (manage): a member gets 404, as for the check, and is not listed.
func TestPresenceByNonManagerIsNotFound(t *testing.T) {
	t.Parallel()
	f := startPresence(t)
	f.commitMain(t, nil, recordChain())
	f.Member.Put(t, f.path("blueprint-presence"), presenceReport{Tab: "m1", Open: "main", Dirty: []string{}}).MustStatus(t, http.StatusNotFound)
	testutil.Eq(t, "editors", f.report(t, f.Admin, "a1", "main").Editors, []presenceEditor{})
	f.report(t, f.Owner, "o1", "main")
	testutil.Eq(t, "editors with the owner", f.report(t, f.Admin, "a1", "main").Editors, []presenceEditor{ownerEditor("main")})
}
