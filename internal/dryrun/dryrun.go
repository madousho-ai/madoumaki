package dryrun

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/groups"
	"github.com/madousho-ai/madoumaki/internal/kv"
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

// Request is the workspace, the blueprint to run (by key) and the sample.
type Request struct {
	Workspace blueprint.WorkspaceBody
	Target    string
	Sample    Sample
}

type Sample struct {
	RecordID  *int64
	TraceID   *string
	Form      *Form
	FormEvent string
	RunAt     *int64
}

func (s *Service) Run(ctx context.Context, groupID int64, req Request, images [][]byte) (records.Trace, error) {
	if req.Target != blueprint.MainKey {
		return records.Trace{}, &blueprint.OpError{Reason: blueprint.ReasonInvalidInput,
			Fields: []blueprint.FieldError{{Field: "target", Code: CodeTargetUnsupported}}}
	}
	grp, err := store.GetGroup(ctx, s.o.DB, groupID)
	if err != nil {
		return records.Trace{}, err
	}
	set, err := s.o.Blueprints.Resolve(ctx, groupID, req.Workspace.Base, req.Workspace)
	if err != nil {
		return records.Trace{}, err
	}
	if set, err = s.checkTarget(ctx, groupID, set, req.Target); err != nil {
		return records.Trace{}, err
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
	in.Group, in.Set, in.MainID = grp, set, mainID
	if req.Sample.RunAt != nil {
		in.RunAt = *req.Sample.RunAt
	}
	return s.o.Runner.DryRun(ctx, in), nil
}

const CodeTargetUnsupported = "unsupported"

// checkTarget checks only the blueprints the run reaches, so a broken sub
// blueprint elsewhere in the workspace does not block it. Only the reached
// blueprints come back; that is all the run needs.
func (s *Service) checkTarget(ctx context.Context, groupID int64, set blueprint.Set, target string) (blueprint.Set, error) {
	reach := blueprint.Set{Base: set.Base, Folders: set.Folders,
		Blueprints: map[string]blueprint.SetBlueprint{target: set.Blueprints[target]}}
	reach, res, err := s.o.Blueprints.ValidateRun(ctx, groupID, reach)
	if err != nil {
		return blueprint.Set{}, err
	}
	if res.HasErrors() {
		return blueprint.Set{}, &blueprint.OpError{Reason: blueprint.ReasonGraphInvalid, Issues: &res}
	}
	return reach, nil
}
