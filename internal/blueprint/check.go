package blueprint

import "context"

type CheckResult struct {
	Result
	Head *HeadView
}

func (s *Service) validateOptions(ctx context.Context, groupID int64) (ValidateOptions, error) {
	gs, kvOff, err := s.groupState(ctx, groupID)
	if err != nil {
		return ValidateOptions{}, err
	}
	return ValidateOptions{GroupID: groupID, Checker: s.checker(), Grants: &gs, KVDisabled: kvOff}, nil
}

// ValidateRun prepares a resolved set for a dry run the way Commit prepares
// one: switches without a grant are turned off first, then the set is
// checked with the same options. The returned set is what should run.
func (s *Service) ValidateRun(ctx context.Context, groupID int64, set Set) (Set, Result, error) {
	opts, err := s.validateOptions(ctx, groupID)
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

func (s *Service) Check(ctx context.Context, groupID int64, req WorkspaceBody) (*CheckResult, error) {
	set, err := s.Resolve(ctx, groupID, req.Base, req)
	if err != nil {
		return nil, err
	}
	opts, err := s.validateOptions(ctx, groupID)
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
	hv, err := s.headView(ctx, s.o.DB, groupID, lc)
	if err != nil {
		return nil, err
	}
	return &CheckResult{Result: res, Head: hv}, nil
}
