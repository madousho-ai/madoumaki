//go:build integration

package commits_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// C29 on a restore: going back deletes only the bypass rows of nodes the restored main blueprint
// lacks. A node both states have keeps its row, so its call stays bypassed.
func TestRestoreKeepsTheBypassOfANodeTheOldStateAlsoHas(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitAd(t)
	adID := bp.BlueprintID(t, f, gid, adKey)

	f.Clock.Set(t0.Add(time.Minute))
	g2 := bp.Main(bp.On(bp.Message, bp.Call(adKey), bp.Record().Ref("r1")), bp.On(bp.MemberJoin, bp.Record().Ref("r2")))
	c2 := f.mustCommit(t, f.Owner, bp.Body(&c1).WithMain(g2), "").Commit.ID
	f.Clock.Set(t0.Add(2 * time.Minute))
	f.mustBypass(t, f.Admin, "call1", true)
	kept := []testutil.BypassRow{{Node: "call1", Callee: adID, By: adminID, At: "2026-12-30T08:02:00Z"}}
	testutil.Eq(t, "bypass rows before restoring", f.BypassRows(t, gid), kept)

	f.Clock.Set(t0.Add(3 * time.Minute))
	f.restore(t, f.Owner, gid, c1, c2).MustStatus(t, http.StatusCreated)
	testutil.Eq(t, "head after restoring", f.CommitRows(t, gid)[2].Kind, "restore")
	testutil.Eq(t, "bypass rows after restoring", f.BypassRows(t, gid), kept)
	testutil.Eq(t, "listed after restoring", f.listedBypasses(t, f.Owner), []string{"call1"})
}
