package blueprint

import (
	"context"
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/store"
)

const (
	DefaultHistoryLimit = 20
	MaxHistoryLimit     = 100
)

type HistoryEntry struct {
	ID           int64
	Kind         string
	CommittedBy  Actor
	CreatedAt    time.Time
	Message      string
	Changed      []string
	RestoredFrom *int64
	// Mine is the "mine" commit P of a merge commit; nil otherwise or once GC removed it.
	Mine *HistoryEntry
}

type HistoryPage struct {
	Items []HistoryEntry
	// Next is the cursor of the following page; nil on the last one.
	Next *int64
}

// History lists the first-parent chain from cursor (the head when nil),
// newest first. A cursor that is not a commit of the group gives an empty page.
func (s *Service) History(ctx context.Context, groupID int64, cursor *int64, limit int) (*HistoryPage, error) {
	if limit <= 0 {
		limit = DefaultHistoryLimit
	}
	limit = min(limit, MaxHistoryLimit)
	db := s.o.DB
	out := &HistoryPage{Items: []HistoryEntry{}}
	start := cursor
	if start == nil {
		h, err := store.GetHeadCommitID(ctx, db, groupID)
		if err != nil || h == nil {
			return out, err
		}
		start = h
	}
	cs, err := store.ListCommitChain(ctx, db, groupID, *start, limit+1)
	if err != nil {
		return nil, err
	}
	if len(cs) > limit {
		next := cs[limit].ID
		out.Next = &next
		cs = cs[:limit]
	}
	var mines []store.BlueprintCommit
	for _, c := range cs {
		if c.MergeParentID == nil {
			continue
		}
		m, _, err := store.GetCommit(ctx, db, groupID, *c.MergeParentID)
		if err == nil {
			mines = append(mines, *m)
		} else if !isNotFound(err) {
			return nil, err
		}
	}
	ids := make([]int64, 0, len(cs)+len(mines))
	for _, c := range slices.Concat(cs, mines) {
		ids = append(ids, c.CommittedBy)
	}
	actor, err := s.actors(ctx, ids...)
	if err != nil {
		return nil, err
	}
	keys := keyCache{}
	entry := func(c store.BlueprintCommit) (HistoryEntry, error) {
		changed, err := changedAgainstParent(ctx, db, groupID, c.ID, c.ParentID, keys)
		if err != nil {
			return HistoryEntry{}, err
		}
		return HistoryEntry{ID: c.ID, Kind: c.Kind, CommittedBy: actor(c.CommittedBy), CreatedAt: c.CreatedAt, Message: c.Message, Changed: changed, RestoredFrom: c.RestoredFrom}, nil
	}
	for _, c := range cs {
		e, err := entry(c)
		if err != nil {
			return nil, err
		}
		if c.MergeParentID != nil {
			for _, m := range mines {
				if m.ID == *c.MergeParentID {
					me, err := entry(m)
					if err != nil {
						return nil, err
					}
					e.Mine = &me
				}
			}
		}
		out.Items = append(out.Items, e)
	}
	return out, nil
}

type keyCache map[int64]string

func (k keyCache) key(ctx context.Context, db *gorm.DB, groupID, blueprintID int64) (string, error) {
	if v, ok := k[blueprintID]; ok {
		return v, nil
	}
	b, err := store.GetBlueprint(ctx, db, groupID, blueprintID)
	if err != nil {
		return "", err
	}
	k[blueprintID] = b.Key
	return b.Key, nil
}

// changedAgainstParent is changedKeys on commit items alone, without decoding
// any graph: a history page would otherwise load two whole sets per entry.
func changedAgainstParent(ctx context.Context, db *gorm.DB, groupID, commitID int64, parentID *int64, keys keyCache) ([]string, error) {
	_, items, err := store.GetCommit(ctx, db, groupID, commitID)
	if err != nil {
		return nil, err
	}
	var parent []store.BlueprintCommitItem
	if parentID != nil {
		_, parent, err = store.GetCommit(ctx, db, groupID, *parentID)
		if err != nil && !isNotFound(err) {
			return nil, err
		}
	}
	same := func(a, b store.BlueprintCommitItem) (bool, error) {
		if a.Name != b.Name || !sameStr(a.FolderKey, b.FolderKey) {
			return false, nil
		}
		if a.VersionID == b.VersionID {
			return true, nil
		}
		return sameVersions(ctx, db, groupID, a, b)
	}
	byID := map[int64]store.BlueprintCommitItem{}
	for _, it := range parent {
		byID[it.BlueprintID] = it
	}
	out := []string{}
	for _, it := range items {
		p, ok := byID[it.BlueprintID]
		delete(byID, it.BlueprintID)
		if ok {
			eq, err := same(p, it)
			if err != nil {
				return nil, err
			}
			if eq {
				continue
			}
		}
		k, err := keys.key(ctx, db, groupID, it.BlueprintID)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	for id := range byID {
		k, err := keys.key(ctx, db, groupID, id)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	slices.Sort(out)
	return out, nil
}

func sameStr(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func isNotFound(err error) bool { return errors.Is(err, store.ErrNotFound) }

// sameVersions decodes two version rows only when their IDs differ: a page
// pays two version reads per blueprint whose version row changed.
func sameVersions(ctx context.Context, db *gorm.DB, groupID int64, a, b store.BlueprintCommitItem) (bool, error) {
	bp, err := store.GetBlueprint(ctx, db, groupID, a.BlueprintID)
	if err != nil {
		return false, err
	}
	main := bp.IsMain != nil && *bp.IsMain
	graph := func(id int64) (SetBlueprint, error) {
		v, err := store.GetVersionByID(ctx, db, groupID, id)
		if err != nil {
			return SetBlueprint{}, err
		}
		g, err := DecodeGraph([]byte(v.Graph), main)
		return SetBlueprint{Graph: g}, err
	}
	x, err := graph(a.VersionID)
	if err != nil {
		return false, err
	}
	y, err := graph(b.VersionID)
	if err != nil {
		return false, err
	}
	return sameGraph(x, y)
}
