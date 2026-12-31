package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func GetBlueprintGroupLimit(ctx context.Context, db *gorm.DB) (int, error) {
	s, err := GetSetting(ctx, db, SettingBlueprintGroupLimit)
	if err != nil {
		return 0, translate(err)
	}
	if s == nil {
		return DefaultBlueprintGroupLimit, nil
	}
	n, err := strconv.Atoi(s.Value)
	if err != nil {
		return 0, fmt.Errorf("setting %s: %w", SettingBlueprintGroupLimit, err)
	}
	return n, nil
}

func SetBlueprintGroupLimit(ctx context.Context, tx *gorm.DB, n int, by int64, at time.Time) error {
	return translate(PutSetting(ctx, tx, SettingBlueprintGroupLimit, strconv.Itoa(n), by, at))
}

const MainBlueprintKey = "main"

func ListBlueprints(ctx context.Context, db *gorm.DB, groupID int64) ([]Blueprint, error) {
	var bs []Blueprint
	err := db.WithContext(ctx).Where("group_id = ?", groupID).Order("id").Find(&bs).Error
	return bs, translate(err)
}

func GetBlueprint(ctx context.Context, db *gorm.DB, groupID, id int64) (*Blueprint, error) {
	return takeOne[Blueprint](ctx, db, false, "id = ? AND group_id = ?", id, groupID)
}

func GetBlueprintByKey(ctx context.Context, db *gorm.DB, groupID int64, key string) (*Blueprint, error) {
	return takeOne[Blueprint](ctx, db, false, "group_id = ? AND key = ?", groupID, key)
}

func GetMainBlueprint(ctx context.Context, db *gorm.DB, groupID int64) (*Blueprint, error) {
	return takeOne[Blueprint](ctx, db, false, "group_id = ? AND is_main = ?", groupID, true)
}

func LockBlueprint(ctx context.Context, tx *gorm.DB, groupID, id int64) (*Blueprint, error) {
	return takeOne[Blueprint](ctx, tx, true, "id = ? AND group_id = ?", id, groupID)
}

func CountBlueprints(ctx context.Context, db *gorm.DB, groupID int64) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&Blueprint{}).Where("group_id = ?", groupID).Count(&n).Error
	return n, translate(err)
}

func InsertBlueprint(ctx context.Context, tx *gorm.DB, b *Blueprint) error {
	return translate(tx.WithContext(ctx).Omit(clause.Associations).Create(b).Error)
}

func EnsureMainBlueprint(ctx context.Context, tx *gorm.DB, groupID, by int64, description string) (*Blueprint, error) {
	b, err := GetMainBlueprint(ctx, tx, groupID)
	if !errors.Is(err, ErrNotFound) {
		return b, err
	}
	yes := true
	b = &Blueprint{GroupID: groupID, Key: MainBlueprintKey, IsMain: &yes, Description: description, NextVersion: 1, CreatedBy: by}
	if err := InsertBlueprint(ctx, tx, b); err != nil {
		return nil, err
	}
	return b, nil
}

func UpdateBlueprintFields(ctx context.Context, tx *gorm.DB, groupID, id int64, cols map[string]any) error {
	if len(cols) == 0 {
		return nil
	}
	res := tx.WithContext(ctx).Model(&Blueprint{}).Where("id = ? AND group_id = ?", id, groupID).UpdateColumns(cols)
	if res.Error != nil {
		return translate(res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func UpdateBlueprintFieldsByKey(ctx context.Context, tx *gorm.DB, groupID int64, key string, cols map[string]any) error {
	if len(cols) == 0 {
		return nil
	}
	res := tx.WithContext(ctx).Model(&Blueprint{}).Where("group_id = ? AND key = ?", groupID, key).UpdateColumns(cols)
	if res.Error != nil {
		return translate(res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func DeleteBlueprint(ctx context.Context, tx *gorm.DB, groupID, id int64) error {
	return deleteWhere(ctx, tx, &Blueprint{}, "id = ? AND group_id = ?", id, groupID)
}

func PutBypass(ctx context.Context, tx *gorm.DB, b *BlueprintBypass) error {
	return translate(tx.WithContext(ctx).Omit(clause.Associations).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "group_id"}, {Name: "node_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"callee_blueprint_id", "set_by", "set_at"}),
	}).Create(b).Error)
}

func DeleteBypass(ctx context.Context, tx *gorm.DB, groupID int64, nodeID string) error {
	return deleteWhere(ctx, tx, &BlueprintBypass{}, "group_id = ? AND node_id = ?", groupID, nodeID)
}

func ListBypasses(ctx context.Context, db *gorm.DB, groupID int64) ([]BlueprintBypass, error) {
	var out []BlueprintBypass
	err := db.WithContext(ctx).Where("group_id = ?", groupID).Order("node_id").Find(&out).Error
	return out, translate(err)
}

func DeleteBypassesNotIn(ctx context.Context, tx *gorm.DB, groupID int64, nodeIDs []string) (int64, error) {
	q := tx.WithContext(ctx).Where("group_id = ?", groupID)
	if len(nodeIDs) > 0 {
		q = q.Where("node_id NOT IN ?", nodeIDs)
	}
	res := q.Delete(&BlueprintBypass{})
	return res.RowsAffected, translate(res.Error)
}

func InsertVersion(ctx context.Context, tx *gorm.DB, v *BlueprintVersion) error {
	return translate(tx.WithContext(ctx).Omit(clause.Associations).Create(v).Error)
}

func GetVersion(ctx context.Context, db *gorm.DB, groupID, blueprintID int64, version int) (*BlueprintVersion, error) {
	return takeOne[BlueprintVersion](ctx, db, false, "blueprint_id = ? AND version = ? AND group_id = ?", blueprintID, version, groupID)
}

func GetVersionByID(ctx context.Context, db *gorm.DB, groupID, id int64) (*BlueprintVersion, error) {
	return takeOne[BlueprintVersion](ctx, db, false, "id = ? AND group_id = ?", id, groupID)
}

func ListVersions(ctx context.Context, db *gorm.DB, groupID, blueprintID int64, beforeVersion, limit int) ([]BlueprintVersion, error) {
	q := db.WithContext(ctx).Where("blueprint_id = ? AND group_id = ?", blueprintID, groupID)
	if beforeVersion > 0 {
		q = q.Where("version < ?", beforeVersion)
	}
	var vs []BlueprintVersion
	err := q.Order("version DESC").Limit(limit).Find(&vs).Error
	return vs, translate(err)
}

// gcCommitCond is data-model §5.2 for the commit alias t: not the head, superseded before the cutoff, and
// no execution record pointing at it. The DELETE repeats it rather than taking IDs from an earlier SELECT,
// so a record written in between keeps its commit; one written in the same instant fails the delete on
// the foreign key and the next round retries.
func gcCommitCond(t string) string {
	return t + ".superseded_at IS NOT NULL AND " + t + ".superseded_at < ? AND " +
		"NOT EXISTS (SELECT 1 FROM groups g WHERE g.id = " + t + ".group_id AND g.head_commit_id = " + t + ".id) AND " +
		"NOT EXISTS (SELECT 1 FROM execution_records r WHERE r.commit_id = " + t + ".id)"
}

// unusedVersionCond holds for a version no commit uses once the GC-able commits are gone.
const unusedVersionCond = "NOT EXISTS (SELECT 1 FROM blueprint_commit_items i JOIN blueprint_commits c ON c.id = i.commit_id " +
	"WHERE i.version_id = blueprint_versions.id AND NOT ("

func CountGCCommits(ctx context.Context, db *gorm.DB, groupID int64, before time.Time) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&BlueprintCommit{}).
		Where("blueprint_commits.group_id = ? AND "+gcCommitCond("blueprint_commits"), groupID, before.UTC()).Count(&n).Error
	return n, translate(err)
}

// CountGCVersions counts the versions a GC run would delete: those only GC-able commits use, and those
// no commit uses at all.
func CountGCVersions(ctx context.Context, db *gorm.DB, groupID int64, before time.Time) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&BlueprintVersion{}).
		Where("blueprint_versions.group_id = ? AND "+unusedVersionCond+gcCommitCond("c")+"))", groupID, before.UTC()).Count(&n).Error
	return n, translate(err)
}

func DeleteGCCommits(ctx context.Context, tx *gorm.DB, groupID int64, before time.Time) (int64, error) {
	res := tx.WithContext(ctx).Where("blueprint_commits.group_id = ? AND "+gcCommitCond("blueprint_commits"), groupID, before.UTC()).
		Delete(&BlueprintCommit{})
	return res.RowsAffected, translate(res.Error)
}

func DeleteUnusedVersions(ctx context.Context, tx *gorm.DB, groupID int64) (int64, error) {
	res := tx.WithContext(ctx).
		Where("blueprint_versions.group_id = ? AND NOT EXISTS (SELECT 1 FROM blueprint_commit_items i WHERE i.version_id = blueprint_versions.id)", groupID).
		Delete(&BlueprintVersion{})
	return res.RowsAffected, translate(res.Error)
}

const unusedSubCond = "group_id = ? AND is_main IS NULL AND NOT EXISTS (SELECT 1 FROM blueprint_commit_items i WHERE i.blueprint_id = blueprints.id)"

// DeleteUnusedSubBlueprints deletes the sub blueprint rows no commit names and returns their IDs, whose
// temporary execution logs the caller clears.
func DeleteUnusedSubBlueprints(ctx context.Context, tx *gorm.DB, groupID int64) ([]int64, error) {
	var ids []int64
	if err := tx.WithContext(ctx).Model(&Blueprint{}).Where(unusedSubCond, groupID).Order("id").Pluck("id", &ids).Error; err != nil {
		return nil, translate(err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	res := tx.WithContext(ctx).Where("id IN ? AND "+unusedSubCond, ids, groupID).Delete(&Blueprint{})
	if res.Error != nil {
		return nil, translate(res.Error)
	}
	var kept []int64
	if err := tx.WithContext(ctx).Model(&Blueprint{}).Where("id IN ?", ids).Pluck("id", &kept).Error; err != nil {
		return nil, translate(err)
	}
	return slices.DeleteFunc(ids, func(id int64) bool { return slices.Contains(kept, id) }), nil
}

// ListGroupsWithGC lists the groups that have a GC-able commit or a version no commit uses.
func ListGroupsWithGC(ctx context.Context, db *gorm.DB, before time.Time) ([]Group, error) {
	var out []Group
	err := db.WithContext(ctx).Model(&Group{}).Select("id, title").
		Where("EXISTS (SELECT 1 FROM blueprint_commits t WHERE t.group_id = groups.id AND "+gcCommitCond("t")+") OR "+
			"EXISTS (SELECT 1 FROM blueprint_versions WHERE blueprint_versions.group_id = groups.id AND NOT EXISTS "+
			"(SELECT 1 FROM blueprint_commit_items i WHERE i.version_id = blueprint_versions.id))", before.UTC()).
		Order("id").Find(&out).Error
	return out, translate(err)
}

func ListBlueprintsByBundle(ctx context.Context, db *gorm.DB, groupID int64, bundleID string) ([]Blueprint, error) {
	var out []Blueprint
	err := db.WithContext(ctx).Where("group_id = ? AND bundle_id = ?", groupID, bundleID).Order("id").Find(&out).Error
	return out, translate(err)
}
