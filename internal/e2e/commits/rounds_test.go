//go:build integration

package commits_test

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// missClaims makes the next n claims of the head (store.ClaimHead: the no-op update of
// groups.head_commit_id to itself) touch no row, as if another commit had moved the head between the
// candidate and the transaction. Only that statement is hit: the head's real move sets a value, not an
// expression. It must be registered before the group sees traffic, as gorm does not guard registering
// callbacks against running queries.
func missClaims(t *testing.T, db *gorm.DB) *atomic.Int32 {
	t.Helper()
	n := &atomic.Int32{}
	miss := func(tx *gorm.DB) {
		if tx.Statement.Table != "groups" {
			return
		}
		m, ok := tx.Statement.Dest.(map[string]any)
		if !ok {
			return
		}
		if _, isExpr := m["head_commit_id"].(clause.Expr); !isExpr {
			return
		}
		if n.Add(-1) >= 0 {
			tx.Statement.AddClause(clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "1 = 0"}}})
		}
	}
	if err := db.Callback().Update().Before("gorm:update").Register("rounds_test:miss_claim", miss); err != nil {
		t.Fatal(err)
	}
	return n
}

// commits.md §1 ⑤「没改到 ─▶ 回滚，回到 ①；三轮都不行 ─▶ 409 head_moved」: a commit that finds the head
// moved twice gets in on the third round; one that finds it moved three times is refused with
// head_moved and writes nothing.
func TestC5_ACommitTriesThreeRoundsBeforeHeadMoved(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	misses := missClaims(t, f.DB)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())

	misses.Store(2)
	f.Clock.Set(t0.Add(time.Minute))
	r := f.mustCommit(t, f.Owner, bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r2"))), "")
	testutil.Eq(t, "head after two missed rounds", f.HeadCommitID(t, gid), r.Commit.ID)
	testutil.Eq(t, "claims left", misses.Load(), int32(-1))
	before := f.CommitState(t, gid)

	misses.Store(3)
	f.commit(t, f.Owner, bp.Body(&r.Commit.ID).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r3"))), "").
		MustReason(t, http.StatusConflict, "head_moved")
	testutil.Eq(t, "claims left after three missed rounds", misses.Load(), int32(0))
	testutil.Eq(t, "nothing written after three missed rounds", f.CommitState(t, gid), before)
}
