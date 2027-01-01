package blueprint

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/store"
)

const GCErrorInternal = "internal"

// GCKeep is how long a commit is kept after it stopped being the head (research R20). It is counted from
// superseded_at, not created_at: a commit used for a month is not removed the moment it is replaced.
const GCKeep = 7 * 24 * time.Hour

type GCCounts struct {
	Commits  int
	Versions int
}

type GCResult struct {
	GCCounts

	GroupID int64
	Title   string
	Error   *string
}

func (s *Service) gcCutoff() time.Time { return s.now().Add(-GCKeep) }

func (s *Service) PreviewGC(ctx context.Context, groupID int64) (GCCounts, error) {
	cutoff := s.gcCutoff()
	c, err := store.CountGCCommits(ctx, s.o.DB, groupID, cutoff)
	if err != nil {
		return GCCounts{}, err
	}
	v, err := store.CountGCVersions(ctx, s.o.DB, groupID, cutoff)
	if err != nil {
		return GCCounts{}, err
	}
	return GCCounts{Commits: int(c), Versions: int(v)}, nil
}

// RunGC deletes in the order commits → versions no commit uses → sub blueprints no commit names, in one
// transaction, then clears those sub blueprints' temporary execution logs. A failed delete (an execution
// record written against a commit in the same instant) rolls the whole run back; the next sweep retries.
func (s *Service) RunGC(ctx context.Context, groupID int64) (GCCounts, error) {
	cutoff := s.gcCutoff()
	var out GCCounts
	var subs []int64
	err := s.o.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		c, err := store.DeleteGCCommits(ctx, tx, groupID, cutoff)
		if err != nil {
			return err
		}
		v, err := store.DeleteUnusedVersions(ctx, tx, groupID)
		if err != nil {
			return err
		}
		subs, err = store.DeleteUnusedSubBlueprints(ctx, tx, groupID)
		out = GCCounts{Commits: int(c), Versions: int(v)}
		return err
	})
	if err != nil {
		return GCCounts{}, err
	}
	if s.o.ClearTraces != nil {
		for _, id := range subs {
			// The logs expire on their own within a day, so a Valkey failure here only leaves them that long.
			if err := s.o.ClearTraces(ctx, id); err != nil {
				s.o.Log.WarnContext(ctx, "blueprint gc: clearing temporary execution logs failed", "group_id", groupID, "blueprint_id", id, "err", err)
			}
		}
	}
	return out, nil
}

func (s *Service) PreviewAllGC(ctx context.Context) (groups int, counts GCCounts, err error) {
	gs, err := store.ListGroupsWithGC(ctx, s.o.DB, s.gcCutoff())
	if err != nil {
		return 0, GCCounts{}, err
	}
	for _, g := range gs {
		c, err := s.PreviewGC(ctx, g.ID)
		if err != nil {
			return 0, GCCounts{}, err
		}
		counts.Commits += c.Commits
		counts.Versions += c.Versions
	}
	return len(gs), counts, nil
}

func (s *Service) RunAllGC(ctx context.Context) ([]GCResult, error) {
	gs, err := store.ListGroupsWithGC(ctx, s.o.DB, s.gcCutoff())
	if err != nil {
		return nil, err
	}
	out := make([]GCResult, 0, len(gs))
	for _, g := range gs {
		r := GCResult{GroupID: g.ID, Title: g.Title}
		n, err := s.RunGC(ctx, g.ID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			s.o.Log.ErrorContext(ctx, "blueprint gc failed", "group_id", g.ID, "err", err)
			e := GCErrorInternal
			r.Error = &e
		} else {
			r.GCCounts = n
		}
		out = append(out, r)
	}
	return out, nil
}
