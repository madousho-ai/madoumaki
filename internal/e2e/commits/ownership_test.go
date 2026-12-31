//go:build integration

package commits_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// A commit of another group is not this group's, even for a user who manages both: reading it, its diff,
// or paging the history from it is the same as a commit that does not exist.
func TestAnotherGroupsCommitIsNotReadableThroughThisGroup(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	otherC1 := mustCommitIn(t, f, other.ID, bp.Body(nil).WithMain(recordChain()))
	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.commitMain(t, &c1, bp.Chain(bp.Message, bp.Record().Ref("r2")))
	otherC2 := mustCommitIn(t, f, other.ID, bp.Body(&otherC1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r2"))))
	// The cursor is opaque, so each one is taken from a first page of its own group: it points at c1 and otherC1.
	own := f.history(t, f.Owner, gid, 1, "")
	theirs := f.history(t, f.Owner, other.ID, 1, "")
	testutil.Eq(t, "first page", []int64{own.Items[0].ID, theirs.Items[0].ID}, []int64{c2, otherC2})

	for _, c := range []struct {
		name   string
		id     int64
		status int
	}{{"own commit", c1, http.StatusOK}, {"another group's commit", otherC1, http.StatusNotFound}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f.Owner.Get(t, f.path("blueprint-commits", idStr(c.id))).MustStatus(t, c.status)
			f.Owner.Get(t, f.path("blueprint-commits", idStr(c.id), "diff")).MustStatus(t, c.status)
		})
	}

	testutil.Eq(t, "history from own cursor", len(f.history(t, f.Owner, gid, 0, *own.NextCursor).Items), 1)
	testutil.Eq(t, "history of the other group from its cursor", f.history(t, f.Owner, other.ID, 0, *theirs.NextCursor).Items[0].ID, otherC1)
	p := f.history(t, f.Owner, gid, 0, *theirs.NextCursor)
	testutil.Eq(t, "history from another group's commit", p, historyPage{Items: []historyItem{}})
}
