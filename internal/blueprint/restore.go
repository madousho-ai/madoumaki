package blueprint

import (
	"context"
	"errors"
	"slices"

	"github.com/madousho-ai/madoumaki/internal/store"
)

// Restore writes a commit whose content is the old commit's (contracts/commits.md §2). It points at the
// old versions and writes none. Bypasses, the main blueprint switch, descriptions and debug mode stay as
// they are: they are not commit content.
//
// Switches the group is no longer granted are not turned off here, unlike Commit: that would need new
// versions. The check reports them as grant_off warnings and the runner does not use them.
func (s *Service) Restore(ctx context.Context, groupID, by, oldID, seenHead int64) (*CommitResult, error) {
	db := s.o.DB
	h, err := store.GetHeadCommitID(ctx, db, groupID)
	if err != nil {
		return nil, err
	}
	if h == nil || *h != seenHead {
		return nil, ErrHeadMoved
	}
	old, err := loadCommit(ctx, db, groupID, oldID)
	if err != nil {
		return nil, err
	}
	head, err := loadCommit(ctx, db, groupID, *h)
	if err != nil {
		return nil, err
	}
	opts, err := s.validateOptions(ctx, groupID, h)
	if err != nil {
		return nil, err
	}
	set := Set{Base: h, Folders: old.set.Folders, Blueprints: old.set.Blueprints}
	// Every blueprint is checked, not only the main one: an old sub blueprint
	// may name an LLM upstream deleted since.
	checked := Set{Base: h, Folders: set.Folders, Blueprints: make(map[string]SetBlueprint, len(set.Blueprints))}
	for k, b := range set.Blueprints {
		b.VersionID = nil
		checked.Blueprints[k] = b
	}
	res := ValidateSet(ctx, checked, opts)
	if res.Err != nil {
		return nil, res.Err
	}
	if res.HasErrors() {
		ws := restoreWorkspace(old.set, head.set, h)
		return nil, &OpError{Reason: ReasonGraphInvalid, Issues: &res, Workspace: &ws}
	}
	out := &CommitResult{TurnedOff: map[string][]TurnedOff{}, Result: res}
	same, err := sameContent(set, head.set)
	if err != nil {
		return nil, err
	}
	if same {
		return out, nil
	}
	c := &candidate{head: h, set: set, base: head, off: out.TurnedOff, check: res, descs: map[string]string{}, kind: store.CommitKindRestore, restoredFrom: &oldID}
	out.Commit, err = s.write(ctx, groupID, by, c, "")
	if errors.Is(err, errHeadChanged) {
		return nil, ErrHeadMoved
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// restoreWorkspace is the old state as a workspace on top of the head, for the
// editor to take in and fix when the old state does not pass the check.
func restoreWorkspace(old, head Set, base *int64) WorkspaceBody {
	ws := WorkspaceBody{Base: base, Blueprints: map[string]WorkspaceBlueprint{}, Deleted: []string{}, Folders: map[string]string{}}
	for k, n := range old.Folders {
		ws.Folders[k] = n
	}
	for k, b := range old.Blueprints {
		ws.Blueprints[k] = WorkspaceBlueprint{Name: b.Name, Folder: b.Folder, Graph: b.Graph}
	}
	for k := range head.Blueprints {
		if _, ok := old.Blueprints[k]; !ok && k != MainKey {
			ws.Deleted = append(ws.Deleted, k)
		}
	}
	slices.Sort(ws.Deleted)
	return ws
}
