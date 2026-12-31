package store

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func InsertCommit(ctx context.Context, tx *gorm.DB, c *BlueprintCommit, items []BlueprintCommitItem) error {
	if err := tx.WithContext(ctx).Omit(clause.Associations).Create(c).Error; err != nil {
		return translate(err)
	}
	if len(items) == 0 {
		return nil
	}
	for i := range items {
		items[i].CommitID = c.ID
	}
	return translate(tx.WithContext(ctx).Omit(clause.Associations).Create(&items).Error)
}

// SQLite has no row locks, so this conditional update is what serializes commits: it must be the
// first statement in the transaction that actually writes, which takes SQLite's write lock before
// anything else is read or written. Moving it later lets two commits both see the old head.
func AdvanceHead(tx *gorm.DB, groupID int64, old *int64, new int64) (bool, error) {
	q := tx.Model(&Group{}).Where("id = ?", groupID)
	if old == nil {
		q = q.Where("head_commit_id IS NULL")
	} else {
		q = q.Where("head_commit_id = ?", *old)
	}
	res := q.UpdateColumn("head_commit_id", new)
	if res.Error != nil {
		return false, translate(res.Error)
	}
	return res.RowsAffected == 1, nil
}

func GetHeadCommitID(ctx context.Context, db *gorm.DB, groupID int64) (*int64, error) {
	var g Group
	err := db.WithContext(ctx).Select("id, head_commit_id").Where("id = ?", groupID).Take(&g).Error
	if err != nil {
		return nil, translate(err)
	}
	return g.HeadCommitID, nil
}

func GetCommit(ctx context.Context, db *gorm.DB, groupID, id int64) (*BlueprintCommit, []BlueprintCommitItem, error) {
	c, err := takeOne[BlueprintCommit](ctx, db, false, "id = ? AND group_id = ?", id, groupID)
	if err != nil {
		return nil, nil, err
	}
	var items []BlueprintCommitItem
	if err := db.WithContext(ctx).Where("commit_id = ?", id).Order("blueprint_id").Find(&items).Error; err != nil {
		return nil, nil, translate(err)
	}
	return c, items, nil
}

// Follows parent_id rather than paging by id: "mine" commits get ids between chain members but are
// not on the first-parent chain. Stops at a parent that GC already removed.
func ListCommitChain(ctx context.Context, db *gorm.DB, groupID, start int64, limit int) ([]BlueprintCommit, error) {
	out := make([]BlueprintCommit, 0, limit)
	next := &start
	for next != nil && len(out) < limit {
		c, err := takeOne[BlueprintCommit](ctx, db, false, "id = ? AND group_id = ?", *next, groupID)
		if errors.Is(err, ErrNotFound) {
			break
		}
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
		next = c.ParentID
	}
	return out, nil
}

func TakeNextVersion(ctx context.Context, tx *gorm.DB, groupID, blueprintID int64) (int, error) {
	b, err := takeOne[Blueprint](ctx, tx, true, "id = ? AND group_id = ?", blueprintID, groupID)
	if err != nil {
		return 0, err
	}
	res := tx.WithContext(ctx).Model(&Blueprint{}).Where("id = ? AND group_id = ? AND next_version = ?", blueprintID, groupID, b.NextVersion).
		UpdateColumn("next_version", gorm.Expr("next_version + 1"))
	if res.Error != nil {
		return 0, translate(res.Error)
	}
	if res.RowsAffected == 0 {
		return 0, ErrNotFound
	}
	return b.NextVersion, nil
}

func MarkSuperseded(ctx context.Context, tx *gorm.DB, groupID, commitID int64, at time.Time) error {
	res := tx.WithContext(ctx).Model(&BlueprintCommit{}).
		Where("id = ? AND group_id = ? AND superseded_at IS NULL", commitID, groupID).
		UpdateColumn("superseded_at", at.UTC())
	return translate(res.Error)
}
