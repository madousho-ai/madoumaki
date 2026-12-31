package blueprint

import (
	"context"
	"errors"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/store"
)

// SetBypass turns bypass on or off for a call node of the head commit's main blueprint. It makes no
// commit: bypass is an operating switch, not blueprint content. The row remembers the callee, so a node
// later changed to call another sub blueprint is no longer bypassed.
func (s *Service) SetBypass(ctx context.Context, groupID int64, nodeID string, on bool, by int64) error {
	db := s.o.DB.WithContext(ctx)
	lc, err := s.head(ctx, db, groupID)
	if err != nil {
		return err
	}
	if lc == nil {
		return store.ErrNotFound
	}
	id, ok := calleeOf(lc, nodeID)
	if !ok {
		return store.ErrNotFound
	}
	if !on {
		if err := store.DeleteBypass(ctx, db, groupID, nodeID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return nil
	}
	return store.PutBypass(ctx, db, &store.BlueprintBypass{GroupID: groupID, NodeID: nodeID, CalleeBlueprintID: id, SetBy: by, SetAt: s.now()})
}

// calleeOf is the row ID of the sub blueprint the call node nodeID of the commit's main blueprint calls.
func calleeOf(lc *loadedCommit, nodeID string) (int64, bool) {
	for _, n := range lc.set.Blueprints[MainKey].Graph.Nodes {
		if n.ID != nodeID || n.Kind != nodes.KindCallBlueprint {
			continue
		}
		k, _ := nodes.Get(nodes.KindCallBlueprint)
		c, errs := k.ParseConfig(n.Config)
		cc, ok := c.(*nodes.CallConfig)
		if len(errs) > 0 || !ok || cc.Blueprint == MainKey {
			return 0, false
		}
		id, ok := lc.ids[cc.Blueprint]
		return id, ok
	}
	return 0, false
}
