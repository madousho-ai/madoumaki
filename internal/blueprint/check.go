package blueprint

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/store"
)

type CheckResult struct {
	Result

	Head *HeadView
}

// validateOptions is shared by commit, check and dry run, so the sub blueprint
// limit is judged by one rule against the base the workspace started from.
func (s *Service) validateOptions(ctx context.Context, groupID int64, base *int64) (ValidateOptions, error) {
	gs, kvOff, err := s.groupState(ctx, groupID)
	if err != nil {
		return ValidateOptions{}, err
	}
	grp, err := store.GetGroup(ctx, s.o.DB, groupID)
	if err != nil {
		return ValidateOptions{}, err
	}
	limit, _, err := effectiveLimit(ctx, s.o.DB, grp)
	if err != nil {
		return ValidateOptions{}, err
	}
	keys, err := s.commitKeys(ctx, groupID, base)
	if err != nil {
		return ValidateOptions{}, err
	}
	return ValidateOptions{GroupID: groupID, Checker: s.checker(), Grants: &gs, KVDisabled: kvOff, SubLimit: limit, BaseKeys: keys}, nil
}

func (s *Service) commitKeys(ctx context.Context, groupID int64, commitID *int64) ([]string, error) {
	if commitID == nil {
		return nil, nil
	}
	_, items, err := store.GetCommit(ctx, s.o.DB, groupID, *commitID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrBaseGone
	}
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		b, err := store.GetBlueprint(ctx, s.o.DB, groupID, it.BlueprintID)
		if err != nil {
			return nil, err
		}
		out = append(out, b.Key)
	}
	return out, nil
}

// ValidateRun prepares a resolved set for a dry run the way Commit prepares
// one: switches without a grant are turned off first, then the set is
// checked with the same options. The returned set is what should run.
func (s *Service) ValidateRun(ctx context.Context, groupID int64, set Set) (Set, Result, error) {
	opts, err := s.validateOptions(ctx, groupID, set.Base)
	if err != nil {
		return Set{}, Result{}, err
	}
	set, _ = TurnOff(set, *opts.Grants)
	res := ValidateSet(ctx, set, opts)
	if res.Err != nil {
		return Set{}, Result{}, res.Err
	}
	return set, res, nil
}

// WorkspaceMaxBody is set explicitly because huma's 1 MiB default is reached
// by a dozen changed blueprints with large decision nodes (research R14).
const WorkspaceMaxBody = 8 << 20

// research R13: the editor sends one check at a time, so only a misbehaving client reaches this.
const (
	CheckRateLimit  = 10
	CheckRateWindow = 5 * time.Second
)

// checkSize bounds the work one check or commit may ask for (research R14), before anything is resolved:
// the byte limit alone would let a group with a high sub blueprint limit send hundreds of blueprints.
func (s *Service) checkSize(ctx context.Context, groupID int64, req WorkspaceBody) error {
	grp, err := store.GetGroup(ctx, s.o.DB, groupID)
	if err != nil {
		return err
	}
	limit, _, err := effectiveLimit(ctx, s.o.DB, grp)
	if err != nil {
		return err
	}
	var fields []FieldError
	if len(req.Blueprints) > limit+1 {
		fields = append(fields, FieldError{Field: "blueprints", Code: nodes.CodeTooMany})
	}
	for _, k := range slices.Sorted(maps.Keys(req.Blueprints)) {
		if len(req.Blueprints[k].Graph.Nodes) > nodes.MaxNodes {
			fields = append(fields, FieldError{Field: "blueprints/" + k + "/graph/nodes", Code: CodeTooManyNodes})
		}
	}
	if len(fields) > 0 {
		return &OpError{Reason: ReasonInvalidInput, Fields: fields}
	}
	return nil
}

func (s *Service) Check(ctx context.Context, groupID int64, req WorkspaceBody) (*CheckResult, error) {
	if err := s.checkSize(ctx, groupID, req); err != nil {
		return nil, err
	}
	set, err := s.Resolve(ctx, groupID, req.Base, req)
	if err != nil {
		return nil, err
	}
	opts, err := s.validateOptions(ctx, groupID, req.Base)
	if err != nil {
		return nil, err
	}
	res := ValidateSet(ctx, set, opts)
	if res.Err != nil {
		return nil, res.Err
	}
	lc, err := s.head(ctx, s.o.DB, groupID)
	if err != nil {
		return nil, err
	}
	var hv *HeadView
	if lc != nil {
		if hv, err = s.headView(ctx, s.o.DB, groupID, lc); err != nil {
			return nil, err
		}
	}
	return &CheckResult{Result: res, Head: hv}, nil
}
