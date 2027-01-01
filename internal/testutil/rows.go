//go:build integration

package testutil

import (
	"strconv"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/store"
)

// The database rows a commit writes, as comparable values; 0 and "" stand for NULL, times are
// RFC 3339 in UTC.

type CommitRow struct {
	ID           int64
	Parent       int64
	MergeParent  int64
	Kind         string
	By           int64
	Message      string
	Created      string
	Superseded   string
	Folders      string
	Wired        string
	RestoredFrom int64
}

type ItemRow struct {
	Commit    int64
	Blueprint int64
	Version   int64
	Name      string
	Folder    string
}

type VersionRow struct {
	ID        int64
	Blueprint int64
	Version   int
	SavedBy   int64
	SavedAt   string
}

type BlueprintRow struct {
	ID          int64
	Key         string
	IsMain      string
	NextVersion int
	Description string
	CreatedBy   int64
}

// CommitState is everything a commit writes, for asserting that a rejected commit wrote nothing.
type CommitState struct {
	Head       int64
	Commits    []CommitRow
	Items      []ItemRow
	Versions   []VersionRow
	Blueprints []BlueprintRow
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func tsp(t *time.Time) string {
	if t == nil {
		return ""
	}
	return ts(*t)
}

func idOr0(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func strOr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// HeadCommitID is the group's head commit, 0 before the first commit.
func (e *AppEnv) HeadCommitID(t testing.TB, groupID int64) int64 {
	t.Helper()
	var g store.Group
	if err := e.DB.Take(&g, groupID).Error; err != nil {
		t.Fatal(err)
	}
	return idOr0(g.HeadCommitID)
}

func (e *AppEnv) CommitRows(t testing.TB, groupID int64) []CommitRow {
	t.Helper()
	var rs []store.BlueprintCommit
	if err := e.DB.Where("group_id = ?", groupID).Order("id").Find(&rs).Error; err != nil {
		t.Fatal(err)
	}
	out := make([]CommitRow, len(rs))
	for i, r := range rs {
		out[i] = CommitRow{
			ID: r.ID, Parent: idOr0(r.ParentID), MergeParent: idOr0(r.MergeParentID), Kind: r.Kind, By: r.CommittedBy,
			Message: r.Message, Created: ts(r.CreatedAt), Superseded: tsp(r.SupersededAt), Folders: r.Folders,
			Wired: r.WiredEvents, RestoredFrom: idOr0(r.RestoredFrom),
		}
	}
	return out
}

func (e *AppEnv) ItemRows(t testing.TB, groupID int64) []ItemRow {
	t.Helper()
	var rs []store.BlueprintCommitItem
	if err := e.DB.Where("commit_id IN (?)", e.DB.Model(&store.BlueprintCommit{}).Select("id").Where("group_id = ?", groupID)).
		Order("commit_id, blueprint_id").Find(&rs).Error; err != nil {
		t.Fatal(err)
	}
	out := make([]ItemRow, len(rs))
	for i, r := range rs {
		out[i] = ItemRow{Commit: r.CommitID, Blueprint: r.BlueprintID, Version: r.VersionID, Name: r.Name, Folder: strOr(r.FolderKey)}
	}
	return out
}

// Versions are the group's blueprint version rows in ID order.
func (e *AppEnv) Versions(t testing.TB, groupID int64) []store.BlueprintVersion {
	t.Helper()
	var rs []store.BlueprintVersion
	if err := e.DB.Where("group_id = ?", groupID).Order("id").Find(&rs).Error; err != nil {
		t.Fatal(err)
	}
	return rs
}

func (e *AppEnv) VersionRows(t testing.TB, groupID int64) []VersionRow {
	t.Helper()
	vs := e.Versions(t, groupID)
	out := make([]VersionRow, len(vs))
	for i, v := range vs {
		out[i] = VersionRow{ID: v.ID, Blueprint: v.BlueprintID, Version: v.Version, SavedBy: v.SavedBy, SavedAt: ts(v.SavedAt)}
	}
	return out
}

func (e *AppEnv) BlueprintRows(t testing.TB, groupID int64) []BlueprintRow {
	t.Helper()
	var rs []store.Blueprint
	if err := e.DB.Where("group_id = ?", groupID).Order("id").Find(&rs).Error; err != nil {
		t.Fatal(err)
	}
	out := make([]BlueprintRow, len(rs))
	for i, r := range rs {
		main := "null"
		if r.IsMain != nil {
			main = strconv.FormatBool(*r.IsMain)
		}
		out[i] = BlueprintRow{ID: r.ID, Key: r.Key, IsMain: main, NextVersion: r.NextVersion, Description: r.Description, CreatedBy: r.CreatedBy}
	}
	return out
}

func (e *AppEnv) CommitState(t testing.TB, groupID int64) CommitState {
	t.Helper()
	return CommitState{
		Head: e.HeadCommitID(t, groupID), Commits: e.CommitRows(t, groupID), Items: e.ItemRows(t, groupID),
		Versions: e.VersionRows(t, groupID), Blueprints: e.BlueprintRows(t, groupID),
	}
}

// BypassRow is a blueprint_bypasses row.
type BypassRow struct {
	Node   string
	Callee int64
	By     int64
	At     string
}

// BypassRows are the group's bypass rows by node ID.
func (e *AppEnv) BypassRows(t testing.TB, groupID int64) []BypassRow {
	t.Helper()
	var rs []store.BlueprintBypass
	if err := e.DB.Where("group_id = ?", groupID).Order("node_id").Find(&rs).Error; err != nil {
		t.Fatal(err)
	}
	out := make([]BypassRow, len(rs))
	for i, r := range rs {
		out[i] = BypassRow{Node: r.NodeID, Callee: r.CalleeBlueprintID, By: r.SetBy, At: ts(r.SetAt)}
	}
	return out
}

// VersionOf is the ID of the version number version of blueprintID; the test fails when there is
// not exactly one.
func (e *AppEnv) VersionOf(t testing.TB, groupID, blueprintID int64, version int) int64 {
	t.Helper()
	var ids []int64
	for _, v := range e.Versions(t, groupID) {
		if v.BlueprintID == blueprintID && v.Version == version {
			ids = append(ids, v.ID)
		}
	}
	if len(ids) != 1 {
		t.Fatalf("blueprint %d has version rows %v for version %d, want exactly one", blueprintID, ids, version)
	}
	return ids[0]
}
