package dryrun

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/groups"
	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/runner"
	"github.com/madousho-ai/madoumaki/internal/store"
)

const (
	ReasonSampleNotFound = "sample_not_found"
	ReasonSampleInvalid  = "sample_invalid"
	ReasonRateLimited    = "dry_run_rate_limited"
	ReasonUnavailable    = "dry_run_unavailable"
)

type Error struct {
	Reason     string
	RetryAfter time.Duration
}

func (e *Error) Error() string { return "dryrun: " + e.Reason }

type Blueprints interface {
	Resolve(ctx context.Context, groupID int64, base *int64, req blueprint.WorkspaceBody) (blueprint.Set, error)
	ValidateRun(ctx context.Context, groupID int64, set blueprint.Set) (blueprint.Set, blueprint.Result, error)
	DryRunPerMinute(ctx context.Context) (int, error)
}

type Records interface {
	GetRecord(ctx context.Context, groupID, id int64) (*store.ExecutionRecord, *records.Trace, error)
	GetTrace(ctx context.Context, blueprintID int64, traceID string) (*records.Trace, error)
}

type Images interface {
	Read(ctx context.Context, groupID int64, key string) ([]byte, error)
}

type Groups interface {
	ServiceState(ctx context.Context, g *store.Group) (groups.ServiceState, error)
}

type Runner interface {
	DryRun(ctx context.Context, in runner.DryRunInput) records.Trace
}

type Options struct {
	DB         *gorm.DB
	KV         *kv.Store
	Blueprints Blueprints
	Records    Records
	Images     Images
	Runner     Runner
	Groups     Groups
	BotID      int64
	Clock      func() time.Time
}

type Service struct{ o Options }

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	return &Service{o: o}
}

// Request is the workspace, the blueprint to run (by key), the sample and, for a sub blueprint, its plain
// inputs by ID in a call node's {ref} / {const} form.
type Request struct {
	Workspace blueprint.WorkspaceBody
	Target    string
	Sample    Sample
	Inputs    map[string]nodes.Input
}

type Sample struct {
	RecordID  *int64
	TraceID   *string
	Form      *Form
	FormEvent string
	RunAt     *int64
}

func (s *Service) Run(ctx context.Context, groupID int64, req Request, images [][]byte) (records.Trace, error) {
	grp, err := store.GetGroup(ctx, s.o.DB, groupID)
	if err != nil {
		return records.Trace{}, err
	}
	set, err := s.o.Blueprints.Resolve(ctx, groupID, req.Workspace.Base, req.Workspace)
	if err != nil {
		return records.Trace{}, err
	}
	if _, ok := set.Blueprints[req.Target]; !ok {
		return records.Trace{}, invalid("target", nodes.CodeUnknownValue)
	}
	if set, err = s.checkTarget(ctx, groupID, set, req.Target); err != nil {
		return records.Trace{}, err
	}
	event := ""
	if req.Target == blueprint.MainKey {
		if len(req.Inputs) > 0 {
			return records.Trace{}, invalid("inputs", nodes.CodeNotApplicable)
		}
	} else {
		sig := blueprint.Signature(set.Blueprints[req.Target].Graph)
		event = sig.Event
		if _, errs := runner.BindSubInputs(req.Target, sig, req.Inputs); len(errs) > 0 {
			fields := make([]blueprint.FieldError, len(errs))
			for i, fe := range errs {
				fields[i] = blueprint.FieldError{Field: fe.Path, Code: fe.Code, Param: fe.Param}
			}
			return records.Trace{}, &blueprint.OpError{Reason: blueprint.ReasonInvalidInput, Fields: fields}
		}
	}
	var mainID int64
	switch b, err := store.GetMainBlueprint(ctx, s.o.DB, groupID); {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		return records.Trace{}, err
	default:
		mainID = b.ID
	}
	in, err := s.sample(ctx, grp, mainID, req.Sample, images)
	if err != nil {
		return records.Trace{}, err
	}
	// The main blueprint takes every event; a sub blueprint only the one its start node declares.
	if event != "" && in.Snapshot.Event != event {
		return records.Trace{}, &Error{Reason: ReasonSampleInvalid}
	}
	// 限频放在校验和样例之后：图有错、样例不对的请求没花钱，不占次数。Valkey 不可用时拒绝，
	// 和发送消息的限频（不可用时放行）方向相反，因为试跑要花上游的钱。
	limit, err := s.o.Blueprints.DryRunPerMinute(ctx)
	if err != nil {
		return records.Trace{}, err
	}
	ok, retry, err := s.o.KV.AllowKey(ctx, kv.DryRateKey(groupID), limit, time.Minute)
	if err != nil {
		return records.Trace{}, &Error{Reason: ReasonUnavailable}
	}
	if !ok {
		return records.Trace{}, &Error{Reason: ReasonRateLimited, RetryAfter: retry}
	}
	in.Group, in.Set, in.MainID, in.Target, in.Inputs = grp, set, mainID, req.Target, req.Inputs
	if req.Sample.RunAt != nil {
		in.RunAt = *req.Sample.RunAt
	}
	return s.o.Runner.DryRun(ctx, in), nil
}

func invalid(field, code string) error {
	return &blueprint.OpError{Reason: blueprint.ReasonInvalidInput, Fields: []blueprint.FieldError{{Field: field, Code: code}}}
}

// checkTarget checks only the blueprints the run reaches (contracts/execution.md §7): for the main blueprint,
// it and the sub blueprints its call nodes name; for a sub blueprint, only itself. A broken sub blueprint
// elsewhere in the workspace does not block the run. Only the reached blueprints come back; that is all the
// run needs.
func (s *Service) checkTarget(ctx context.Context, groupID int64, set blueprint.Set, target string) (blueprint.Set, error) {
	reach := blueprint.Set{Base: set.Base, Folders: set.Folders,
		Blueprints: map[string]blueprint.SetBlueprint{target: set.Blueprints[target]}}
	if target == blueprint.MainKey {
		for k := range blueprint.CalledKeys(set) {
			if b, ok := set.Blueprints[k]; ok && k != blueprint.MainKey {
				reach.Blueprints[k] = b
			}
		}
	}
	reach, res, err := s.o.Blueprints.ValidateRun(ctx, groupID, reach)
	if err != nil {
		return blueprint.Set{}, err
	}
	if res.HasErrors() {
		return blueprint.Set{}, &blueprint.OpError{Reason: blueprint.ReasonGraphInvalid, Issues: &res}
	}
	return reach, nil
}
