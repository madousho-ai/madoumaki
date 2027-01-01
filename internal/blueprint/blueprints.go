package blueprint

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/store"
)

type HeadView struct {
	ID          int64
	CommittedBy Actor
	CreatedAt   time.Time
	// Changed lists the blueprint keys this commit changed against its first
	// parent; deleted keys are included.
	Changed []string
}

type FolderView struct {
	Key  string
	Name string
}

type Item struct {
	// ID is 0 for the main blueprint of a group that never committed.
	ID          int64
	Key         string
	IsMain      bool
	Name        string
	Folder      string
	Signature   nodes.Signature
	Description string
	DebugUntil  *time.Time
	// Version is 0 for the main blueprint of a group that never committed.
	Version int
}

type ListView struct {
	Head                 *HeadView
	Folders              []FolderView
	Blueprints           []Item
	MainDisabled         bool
	Bypasses             []string
	BlueprintCount       int
	BlueprintLimit       int
	BlueprintLimitCustom bool
	FolderLimit          int
}

type Patch struct {
	Description *string
	Debug       *bool
}

func encodeGraph(g Graph) (string, error) {
	if g.Nodes == nil {
		g.Nodes = []GraphNode{}
	}
	if g.Edges == nil {
		g.Edges = []Edge{}
	}
	b, err := json.Marshal(g)
	return string(b), err
}

func (s *Service) head(ctx context.Context, db *gorm.DB, groupID int64) (*loadedCommit, error) {
	h, err := store.GetHeadCommitID(ctx, db, groupID)
	if err != nil || h == nil {
		return nil, err
	}
	return loadCommit(ctx, db, groupID, *h)
}

// changedKeys compares a commit with its first parent. A parent GC already
// removed counts as having had nothing.
func changedKeys(ctx context.Context, db *gorm.DB, groupID int64, lc *loadedCommit) ([]string, error) {
	var parent map[string]SetBlueprint
	if p := lc.commit.ParentID; p != nil {
		pc, err := loadCommit(ctx, db, groupID, *p)
		switch {
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			return nil, err
		default:
			parent = pc.set.Blueprints
		}
	}
	out := []string{}
	for k, b := range lc.set.Blueprints {
		pb, ok := parent[k]
		same := false
		if ok {
			var err error
			if same, err = sameBlueprint(pb, b); err != nil {
				return nil, err
			}
		}
		if !same {
			out = append(out, k)
		}
	}
	for k := range parent {
		if _, ok := lc.set.Blueprints[k]; !ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (s *Service) headView(ctx context.Context, db *gorm.DB, groupID int64, lc *loadedCommit) (*HeadView, error) {
	changed, err := changedKeys(ctx, db, groupID, lc)
	if err != nil {
		return nil, err
	}
	actor, err := s.actors(ctx, lc.commit.CommittedBy)
	if err != nil {
		return nil, err
	}
	return &HeadView{ID: lc.commit.ID, CommittedBy: actor(lc.commit.CommittedBy), CreatedAt: lc.commit.CreatedAt, Changed: changed}, nil
}

func (s *Service) List(ctx context.Context, groupID int64) (*ListView, error) {
	db := s.o.DB
	grp, err := store.GetGroup(ctx, db, groupID)
	if err != nil {
		return nil, err
	}
	lc, err := s.head(ctx, db, groupID)
	if err != nil {
		return nil, err
	}
	limit, custom, err := effectiveLimit(ctx, db, grp)
	if err != nil {
		return nil, err
	}
	out := &ListView{
		Folders: []FolderView{}, Blueprints: []Item{}, Bypasses: []string{},
		MainDisabled: grp.MainBlueprintDisabled, BlueprintLimit: limit, BlueprintLimitCustom: custom, FolderLimit: MaxFolders,
	}
	if lc != nil {
		if out.Head, err = s.headView(ctx, db, groupID, lc); err != nil {
			return nil, err
		}
	}
	set, ids := EmptySet(), map[string]int64{}
	if lc != nil {
		set, ids = lc.set, lc.ids
	}
	for _, k := range slices.Sorted(maps.Keys(set.Folders)) {
		out.Folders = append(out.Folders, FolderView{Key: k, Name: set.Folders[k]})
	}
	for _, k := range set.Keys() {
		b := set.Blueprints[k]
		it := Item{Key: k, IsMain: k == MainKey, Name: b.Name, Folder: b.Folder, Signature: Signature(b.Graph)}
		if id, ok := ids[k]; ok {
			row, err := store.GetBlueprint(ctx, db, groupID, id)
			if err != nil {
				return nil, err
			}
			v, err := store.GetVersionByID(ctx, db, groupID, *b.VersionID)
			if err != nil {
				return nil, err
			}
			it.ID, it.Description, it.DebugUntil, it.Version = row.ID, row.Description, row.DebugUntil, v.Version
		}
		if !it.IsMain {
			out.BlueprintCount++
		}
		out.Blueprints = append(out.Blueprints, it)
	}
	bps, err := store.ListBypasses(ctx, db, groupID)
	if err != nil {
		return nil, err
	}
	// Only rows that take effect: a row left from when the node called another sub blueprint is ignored by
	// the runner, so listing it would show a bypass that is not there.
	for _, b := range bps {
		if lc == nil {
			break
		}
		if id, ok := calleeOf(lc, b.NodeID); ok && id == b.CalleeBlueprintID {
			out.Bypasses = append(out.Bypasses, b.NodeID)
		}
	}
	return out, nil
}

func (s *Service) Update(ctx context.Context, groupID, id int64, p Patch) (*Item, error) {
	if p.Description != nil {
		if code := ValidDescription(*p.Description); code != "" {
			return nil, invalid("description", code)
		}
	}
	err := s.o.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := store.LockBlueprint(ctx, tx, groupID, id); err != nil {
			return err
		}
		now := s.now()
		cols := map[string]any{"updated_at": now}
		if p.Description != nil {
			cols["description"] = *p.Description
		}
		if p.Debug != nil {
			if *p.Debug {
				cols["debug_until"] = now.Add(s.o.DebugDuration)
			} else {
				cols["debug_until"] = nil
			}
		}
		return store.UpdateBlueprintFields(ctx, tx, groupID, id, cols)
	})
	if err != nil {
		return nil, err
	}
	b, err := store.GetBlueprint(ctx, s.o.DB, groupID, id)
	if err != nil {
		return nil, err
	}
	return &Item{ID: b.ID, Key: b.Key, IsMain: b.IsMain != nil && *b.IsMain, Description: b.Description, DebugUntil: b.DebugUntil}, nil
}

// Get reads a blueprint row of the group; a row of another group reads as
// not found.
func (s *Service) Get(ctx context.Context, groupID, id int64) (*Item, error) {
	b, err := store.GetBlueprint(ctx, s.o.DB, groupID, id)
	if err != nil {
		return nil, err
	}
	return &Item{ID: b.ID, Key: b.Key, IsMain: b.IsMain != nil && *b.IsMain, Description: b.Description, DebugUntil: b.DebugUntil}, nil
}

type CommitBlueprint struct {
	ID      int64
	Key     string
	IsMain  bool
	Name    string
	Folder  string
	Graph   Graph
	Version int
}

type CommitView struct {
	Commit     HeadView
	Folders    []FolderView
	Blueprints []CommitBlueprint
}

// GetCommit reads the whole blueprint set of one commit. A commit of another
// group or one GC removed reads as store.ErrNotFound.
func (s *Service) GetCommit(ctx context.Context, groupID, commitID int64) (*CommitView, error) {
	db := s.o.DB
	lc, err := loadCommit(ctx, db, groupID, commitID)
	if err != nil {
		return nil, err
	}
	hv, err := s.headView(ctx, db, groupID, lc)
	if err != nil {
		return nil, err
	}
	out := &CommitView{Commit: *hv, Folders: []FolderView{}, Blueprints: []CommitBlueprint{}}
	for _, k := range slices.Sorted(maps.Keys(lc.set.Folders)) {
		out.Folders = append(out.Folders, FolderView{Key: k, Name: lc.set.Folders[k]})
	}
	for _, k := range lc.set.Keys() {
		b := lc.set.Blueprints[k]
		v, err := store.GetVersionByID(ctx, db, groupID, *b.VersionID)
		if err != nil {
			return nil, err
		}
		out.Blueprints = append(out.Blueprints, CommitBlueprint{
			ID: lc.ids[k], Key: k, IsMain: k == MainKey, Name: b.Name, Folder: b.Folder, Graph: b.Graph, Version: v.Version,
		})
	}
	return out, nil
}

// Editor is another tab with the group's blueprint editor open (research R16).
type Editor struct {
	User  Actor
	Tab   string
	Open  string
	Dirty []string
	At    time.Time
}

type EditorStore interface {
	ReportEditor(ctx context.Context, groupID int64, e kv.Editor, now time.Time) ([]kv.Editor, error)
}

type PresenceView struct {
	// Editors leaves out the reporting tab; it is empty when Valkey could not be reached.
	Editors []Editor
	Head    *HeadView
}

// ReportPresence records one tab's editor state and returns the other tabs' and the head. Staleness
// follows the service clock. A Valkey failure only hides the editors (research R16: presence must not get
// in the way of editing).
func (s *Service) ReportPresence(ctx context.Context, st EditorStore, groupID, userID int64, tab, open string, dirty []string) (*PresenceView, error) {
	out := &PresenceView{Editors: []Editor{}}
	var others []kv.Editor
	if st != nil {
		all, err := st.ReportEditor(ctx, groupID, kv.Editor{UserID: userID, Tab: tab, Open: open, Dirty: dirty}, s.now())
		if err != nil {
			s.o.Log.WarnContext(ctx, "blueprint presence unavailable", "group_id", groupID, "err", err)
		}
		for _, e := range all {
			if e.UserID != userID || e.Tab != tab {
				others = append(others, e)
			}
		}
	}
	slices.SortFunc(others, func(a, b kv.Editor) int {
		if a.UserID != b.UserID {
			return cmp.Compare(a.UserID, b.UserID)
		}
		return strings.Compare(a.Tab, b.Tab)
	})
	ids := make([]int64, len(others))
	for i, e := range others {
		ids[i] = e.UserID
	}
	actor, err := s.actors(ctx, ids...)
	if err != nil {
		return nil, err
	}
	for _, e := range others {
		out.Editors = append(out.Editors, Editor{User: actor(e.UserID), Tab: e.Tab, Open: e.Open, Dirty: e.Dirty, At: e.At})
	}
	lc, err := s.head(ctx, s.o.DB, groupID)
	if err != nil {
		return nil, err
	}
	if lc != nil {
		if out.Head, err = s.headView(ctx, s.o.DB, groupID, lc); err != nil {
			return nil, err
		}
	}
	return out, nil
}
