package blueprint

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/store"
)

const (
	MaxCommitMessage = 200
	commitRounds     = 3
)

var blueprintKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,16}$`)

type CommitResult struct {
	// Commit is nil when the workspace equals the head and nothing was written.
	Commit    *HeadView
	TurnedOff map[string][]TurnedOff
	// Result carries the warnings of the committed set; it has no errors.
	Result Result
}

var errHeadChanged = errors.New("head changed during commit")

// Commit is the only way blueprints are written (contracts/commits.md §1).
func (s *Service) Commit(ctx context.Context, groupID, by int64, req WorkspaceBody, message string) (*CommitResult, error) {
	if utf8.RuneCountInString(message) > MaxCommitMessage {
		return nil, invalid("message", nodes.CodeTooLong)
	}
	for k, b := range req.Blueprints {
		if !blueprintKeyRe.MatchString(k) {
			return nil, invalid("blueprints/"+k, nodes.CodeInvalidChars)
		}
		if b.Description != nil {
			if code := ValidDescription(*b.Description); code != "" {
				return nil, invalid("blueprints/"+k+"/description", code)
			}
		}
		if bd := b.Bundle; bd != nil {
			for f, v := range map[string]string{"id": bd.ID, "key": bd.Key} {
				switch {
				case v == "":
					return nil, invalid("blueprints/"+k+"/bundle/"+f, nodes.CodeRequired)
				case len(v) > MaxBundleRef:
					return nil, invalid("blueprints/"+k+"/bundle/"+f, nodes.CodeTooLong)
				}
			}
		}
	}
	if err := s.checkSize(ctx, groupID, req); err != nil {
		return nil, err
	}
	for range commitRounds {
		res, err := s.commitOnce(ctx, groupID, by, req, message)
		if errors.Is(err, errHeadChanged) {
			continue
		}
		return res, err
	}
	return nil, ErrHeadMoved
}

type candidate struct {
	head  *int64
	set   Set
	base  *loadedCommit
	off   map[string][]TurnedOff
	check Result
	// rows are what a commit writes into a blueprint row it creates, by key.
	rows map[string]newRow
	// kind is store.CommitKindNormal when empty.
	kind         string
	restoredFrom *int64
	// mine is set for a merge commit: "mine" is written first as commit P.
	mine *mineCommit
}

func (s *Service) commitOnce(ctx context.Context, groupID, by int64, req WorkspaceBody, message string) (*CommitResult, error) {
	c, err := s.candidate(ctx, groupID, req)
	if err != nil {
		return nil, err
	}
	out := &CommitResult{TurnedOff: c.off, Result: c.check}
	if c.base != nil {
		same, err := sameContent(c.set, c.base.set)
		if err != nil {
			return nil, err
		}
		if same {
			return out, nil
		}
	}
	if out.Commit, err = s.write(ctx, groupID, by, c, message); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) write(ctx context.Context, groupID, by int64, c *candidate, message string) (*HeadView, error) {
	var commitID int64
	err := s.o.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		commitID, err = s.writeCommit(ctx, tx, groupID, by, c, message)
		return err
	})
	if err != nil {
		return nil, err
	}
	lc, err := loadCommit(ctx, s.o.DB, groupID, commitID)
	if err != nil {
		return nil, err
	}
	return s.headView(ctx, s.o.DB, groupID, lc)
}

// candidate is the part of a commit outside the transaction: it may take tens
// of milliseconds, which inside a transaction would block every SQLite write.
func (s *Service) candidate(ctx context.Context, groupID int64, req WorkspaceBody) (*candidate, error) {
	h, err := store.GetHeadCommitID(ctx, s.o.DB, groupID)
	if err != nil {
		return nil, err
	}
	set, base, err := s.resolve(ctx, s.o.DB, groupID, req.Base, req)
	if err != nil {
		return nil, err
	}
	if set, err = stripChanged(set); err != nil {
		return nil, err
	}
	var mine *mineCommit
	var merged *mergeState
	if !sameID(req.Base, h) {
		if h == nil {
			return nil, ErrConflict
		}
		if merged, err = s.merge(ctx, groupID, *h, base, set); err != nil {
			return nil, err
		}
		mine = &mineCommit{set: set, parent: req.Base}
		set, base = merged.set, merged.head
	}
	opts, err := s.validateOptions(ctx, groupID, h)
	if err != nil {
		return nil, err
	}
	set, off := TurnOff(set, *opts.Grants)
	if base != nil {
		if err := reuseVersions(set, base.set); err != nil {
			return nil, err
		}
	}
	res := ValidateSet(ctx, set, opts)
	if res.Err != nil {
		return nil, res.Err
	}
	if merged != nil && (len(merged.conflicts) > 0 || res.HasErrors()) {
		return nil, merged.err(set, res, req)
	}
	if res.HasErrors() {
		return nil, &OpError{Reason: ReasonGraphInvalid, Issues: &res}
	}
	return &candidate{head: h, set: set, base: base, off: off, check: res, rows: newRows(req), mine: mine, kind: requestKind(req)}, nil
}

func stripChanged(set Set) (Set, error) {
	for k, b := range set.Blueprints {
		if b.VersionID != nil {
			continue
		}
		g, err := stripProtocols(b.Graph)
		if err != nil {
			return Set{}, err
		}
		b.Graph = g
		set.Blueprints[k] = b
	}
	return set, nil
}

// mineCommit is "mine" of a merge, written as its own commit P before the merge commit.
type mineCommit struct {
	set    Set
	parent *int64
}

type mergeState struct {
	head      *loadedCommit
	view      *HeadView
	set       Set
	conflicts []Conflict
	renamed   []Renamed
}

// merge is step ② for a base that is no longer the head: Merge(B, H, M). A base of nil is a workspace
// started before the group's first commit.
func (s *Service) merge(ctx context.Context, groupID, h int64, base *loadedCommit, m Set) (*mergeState, error) {
	head, err := loadCommit(ctx, s.o.DB, groupID, h)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errHeadChanged
	}
	if err != nil {
		return nil, err
	}
	b := EmptySet()
	if base != nil {
		b = base.set
	}
	set, conflicts, renamed := Merge(b, head.set, m)
	view, err := s.headView(ctx, s.o.DB, groupID, head)
	if err != nil {
		return nil, err
	}
	return &mergeState{head: head, view: view, set: set, conflicts: conflicts, renamed: renamed}, nil
}

// err is the 409 conflict of a merge: the conflicts, the check of the merged set and the merged set as a
// workspace on the head, my value at each conflict.
func (m *mergeState) err(set Set, res Result, req WorkspaceBody) error {
	ws := restoreWorkspace(set, m.head.set, m.head.set.Base)
	// The bundle goes back on every blueprint it was sent with, so the resubmitted commit is still an
	// import. The description only takes effect when a commit creates the row, so only a blueprint the
	// head does not have yet keeps it.
	for k, b := range ws.Blueprints {
		sent, ok := req.Blueprints[k]
		if !ok {
			continue
		}
		b.Bundle = sent.Bundle
		if _, inHead := m.head.set.Blueprints[k]; !inHead {
			b.Description = sent.Description
		}
		ws.Blueprints[k] = b
	}
	for k, b := range set.Blueprints {
		if hb, ok := m.head.set.Blueprints[k]; ok {
			if same, err := sameBlueprint(b, hb); err == nil && same {
				delete(ws.Blueprints, k)
			}
		}
	}
	e := &OpError{Reason: ReasonConflict, Workspace: &ws, Merge: &MergeConflict{Head: m.view, Conflicts: m.conflicts, Renamed: m.renamed}}
	if res.HasErrors() {
		e.Issues = &res
	}
	return e
}

func sameID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// reuseVersions points a changed blueprint whose graph equals the base's back
// at the base version, so renaming or moving a blueprint writes no version.
func reuseVersions(set, base Set) error {
	for k, b := range set.Blueprints {
		bb, ok := base.Blueprints[k]
		if b.VersionID != nil || !ok {
			continue
		}
		same, err := sameGraph(b, bb)
		if err != nil {
			return err
		}
		if same {
			b.VersionID = bb.VersionID
			set.Blueprints[k] = b
		}
	}
	return nil
}

// sameGraph is the one content comparison of graphs: commit, restore and the
// changed list all use it. Two version rows can hold equal graphs (changed and
// changed back), so equal version IDs are only a fast path.
func sameGraph(a, b SetBlueprint) (bool, error) {
	if a.VersionID != nil && b.VersionID != nil && *a.VersionID == *b.VersionID {
		return true, nil
	}
	x, err := encodeGraph(a.Graph)
	if err != nil {
		return false, err
	}
	y, err := encodeGraph(b.Graph)
	if err != nil {
		return false, err
	}
	return bytes.Equal([]byte(x), []byte(y)), nil
}

func sameBlueprint(a, b SetBlueprint) (bool, error) {
	if a.Name != b.Name || a.Folder != b.Folder {
		return false, nil
	}
	return sameGraph(a, b)
}

// sameContent compares by content: names, folders, the folder table and graphs.
func sameContent(a, b Set) (bool, error) {
	if !maps.Equal(a.Folders, b.Folders) || len(a.Blueprints) != len(b.Blueprints) {
		return false, nil
	}
	for k, x := range a.Blueprints {
		y, ok := b.Blueprints[k]
		if !ok {
			return false, nil
		}
		if same, err := sameBlueprint(x, y); err != nil || !same {
			return false, err
		}
	}
	return true, nil
}

func wiredEvents(main Graph) []string {
	out := []string{}
	for _, ev := range nodes.EventOrder {
		for _, e := range main.Edges {
			if e.From == SourceNodeID(ev) {
				out = append(out, ev)
				break
			}
		}
	}
	return out
}

// writeCommit runs inside the transaction and uses only tx (F6: SQLite has
// one connection, so reaching for s.o.DB here would deadlock).
func (s *Service) writeCommit(ctx context.Context, tx *gorm.DB, groupID, by int64, c *candidate, message string) (int64, error) {
	ok, err := store.ClaimHead(tx, groupID, c.head)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, errHeadChanged
	}
	// The check ran outside the transaction; a group LLM upstream deleted since would otherwise be
	// committed into the head. Deleting one locks the group row and checks the head (LockGroupHead), so
	// after ClaimHead the two are serialized and this read sees the deletion. Another round then reports
	// it through the check.
	if gone, err := upstreamsGone(ctx, tx, groupID, c.set); err != nil {
		return 0, err
	} else if gone {
		return 0, errHeadChanged
	}
	now := s.now()
	var mergeParent *int64
	var mineVersions map[string]int64
	if c.mine != nil {
		// research R11: "mine" is kept as commit P (parent B) before the merge commit, so the merge
		// commit's second parent shows what this user wrote; with B as the second parent the history
		// could not tell what was merged. P never becomes the head: head_commit_id is only moved by the
		// conditional update below, to the merge commit.
		p, versions, err := s.insertCommit(ctx, tx, groupID, by, c.mine.set, c.rows, nil, now, &store.BlueprintCommit{
			GroupID: groupID, ParentID: c.mine.parent, Kind: store.CommitKindMine, CommittedBy: by, Message: message,
			CreatedAt: now, SupersededAt: &now,
		})
		if err != nil {
			return 0, err
		}
		mergeParent, mineVersions = &p.ID, versions
	}
	kind := c.kind
	if kind == "" {
		kind = store.CommitKindNormal
	}
	if mergeParent != nil {
		kind = store.CommitKindMerge
	}
	commit, _, err := s.insertCommit(ctx, tx, groupID, by, c.set, c.rows, mineVersions, now, &store.BlueprintCommit{
		GroupID: groupID, ParentID: c.head, MergeParentID: mergeParent, Kind: kind, CommittedBy: by, Message: message,
		CreatedAt: now, RestoredFrom: c.restoredFrom,
	})
	if err != nil {
		return 0, err
	}
	main := c.set.Blueprints[MainKey].Graph
	// The head moves only through this conditional update on the old head (research R10): SQLite has no
	// row locks, and the highest commit ID is not the head (P above never is).
	if ok, err := store.AdvanceHead(tx, groupID, c.head, commit.ID); err != nil {
		return 0, err
	} else if !ok {
		return 0, fmt.Errorf("group %d: head moved after it was claimed", groupID)
	}
	if c.head != nil {
		if err := store.MarkSuperseded(ctx, tx, groupID, *c.head, now); err != nil {
			return 0, err
		}
	}
	ids := make([]string, 0, len(main.Nodes))
	for _, n := range main.Nodes {
		ids = append(ids, n.ID)
	}
	if _, err := store.DeleteBypassesNotIn(ctx, tx, groupID, ids); err != nil {
		return 0, err
	}
	return commit.ID, nil
}

// insertCommit writes the versions set needs and commit c with its items. A changed blueprint whose graph
// equals one already written for "mine" (reuse, by key) points at that version instead of a new one. It
// returns the version written or reused for each key.
func (s *Service) insertCommit(ctx context.Context, tx *gorm.DB, groupID, by int64, set Set, rows map[string]newRow,
	reuse map[string]int64, now time.Time, c *store.BlueprintCommit) (*store.BlueprintCommit, map[string]int64, error) {
	items := make([]store.BlueprintCommitItem, 0, len(set.Blueprints))
	versions := map[string]int64{}
	for _, k := range set.Keys() {
		b := set.Blueprints[k]
		row, err := s.ensureRow(ctx, tx, groupID, by, k, rows[k], now)
		if err != nil {
			return nil, nil, err
		}
		vid := b.VersionID
		if vid == nil {
			if r, ok := reuse[k]; ok {
				if same, err := s.sameAsVersion(ctx, tx, groupID, b.Graph, r); err != nil {
					return nil, nil, err
				} else if same {
					vid = &r
				}
			}
		}
		if vid == nil {
			if vid, err = s.writeVersion(ctx, tx, groupID, by, row.ID, b.Graph, now); err != nil {
				return nil, nil, err
			}
		}
		versions[k] = *vid
		it := store.BlueprintCommitItem{BlueprintID: row.ID, VersionID: *vid, Name: b.Name}
		if b.Folder != "" {
			f := b.Folder
			it.FolderKey = &f
		}
		items = append(items, it)
	}
	folders, err := encodeFolders(set.Folders)
	if err != nil {
		return nil, nil, err
	}
	wired, err := json.Marshal(wiredEvents(set.Blueprints[MainKey].Graph))
	if err != nil {
		return nil, nil, err
	}
	c.Folders, c.WiredEvents = folders, string(wired)
	if err := store.InsertCommit(ctx, tx, c, items); err != nil {
		return nil, nil, err
	}
	return c, versions, nil
}

func (s *Service) sameAsVersion(ctx context.Context, tx *gorm.DB, groupID int64, g Graph, versionID int64) (bool, error) {
	v, err := store.GetVersionByID(ctx, tx, groupID, versionID)
	if err != nil {
		return false, err
	}
	doc, err := encodeGraph(g)
	if err != nil {
		return false, err
	}
	return doc == v.Graph, nil
}

type newRow struct {
	Description string
	Bundle      *BundleRef
}

// requestKind marks a commit carrying any bundle as an import, an existing blueprint replaced by one
// included: the history tells imports apart by kind alone, while bundle_id is only kept on new rows.
func requestKind(req WorkspaceBody) string {
	for _, b := range req.Blueprints {
		if b.Bundle != nil {
			return store.CommitKindImport
		}
	}
	return ""
}

func newRows(req WorkspaceBody) map[string]newRow {
	out := map[string]newRow{}
	for k, b := range req.Blueprints {
		var r newRow
		if b.Description != nil {
			r.Description = *b.Description
		}
		if b.Bundle != nil {
			bd := *b.Bundle
			r.Bundle = &bd
		}
		out[k] = r
	}
	return out
}

// The main blueprint never records a bundle: a group import replaces its graph, but the row is the
// group's own and outlives any one import.
func (s *Service) ensureRow(ctx context.Context, tx *gorm.DB, groupID, by int64, key string, init newRow, now time.Time) (*store.Blueprint, error) {
	description := init.Description
	if key == MainKey {
		return store.EnsureMainBlueprint(ctx, tx, groupID, by, description)
	}
	b, err := store.GetBlueprintByKey(ctx, tx, groupID, key)
	if !errors.Is(err, store.ErrNotFound) {
		return b, err
	}
	b = &store.Blueprint{GroupID: groupID, Key: key, Description: description, NextVersion: 1, CreatedBy: by, CreatedAt: now, UpdatedAt: now}
	if init.Bundle != nil {
		id, bk := init.Bundle.ID, init.Bundle.Key
		b.BundleID, b.BundleKey = &id, &bk
	}
	if err := store.InsertBlueprint(ctx, tx, b); err != nil {
		return nil, err
	}
	return b, nil
}

func (s *Service) writeVersion(ctx context.Context, tx *gorm.DB, groupID, by, blueprintID int64, g Graph, now time.Time) (*int64, error) {
	doc, err := encodeGraph(g)
	if err != nil {
		return nil, err
	}
	n, err := store.TakeNextVersion(ctx, tx, groupID, blueprintID)
	if err != nil {
		return nil, err
	}
	v := &store.BlueprintVersion{BlueprintID: blueprintID, GroupID: groupID, Version: n, Graph: doc, SavedBy: by, SavedAt: now}
	if err := store.InsertVersion(ctx, tx, v); err != nil {
		return nil, err
	}
	return &v.ID, nil
}

func upstreamsGone(ctx context.Context, tx *gorm.DB, groupID int64, set Set) (bool, error) {
	for _, k := range set.Keys() {
		b := set.Blueprints[k]
		if b.VersionID != nil {
			continue
		}
		for _, n := range b.Graph.Nodes {
			if n.Kind != nodes.KindDecision {
				continue
			}
			var c struct {
				LLMUpstream struct {
					Kind string `json:"kind"`
					ID   int64  `json:"id"`
				} `json:"llm_upstream"`
			}
			if json.Unmarshal(n.Config, &c) != nil || c.LLMUpstream.Kind != nodes.UpstreamGroup {
				continue
			}
			_, err := store.GetGroupLLMUpstream(ctx, tx, groupID, c.LLMUpstream.ID)
			if errors.Is(err, store.ErrNotFound) {
				return true, nil
			}
			if err != nil {
				return false, err
			}
		}
	}
	return false, nil
}
