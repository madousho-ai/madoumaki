package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/actions"
	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/condexpr"
	"github.com/madousho-ai/madoumaki/internal/enrich"
	"github.com/madousho-ai/madoumaki/internal/grants"
	"github.com/madousho-ai/madoumaki/internal/groupkv"
	"github.com/madousho-ai/madoumaki/internal/imaging"
	"github.com/madousho-ai/madoumaki/internal/intake"
	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/llmclient"
	"github.com/madousho-ai/madoumaki/internal/llmupstreams"
	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/queue"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
)

type Bots interface {
	Resolve(ctx context.Context, groupID, botID, epoch int64) (ownerTgID int64, err error)
}

type Records interface {
	WriteRecord(ctx context.Context, t records.Trace) error
	WriteTrace(ctx context.Context, t records.Trace, keptFor string) error
	WriteSubTrace(ctx context.Context, t records.Trace, blueprintID int64, keptFor string) error
}

type QuotaMarks interface {
	MarkQuotaFailure(ctx context.Context, f records.QuotaFailure) error
}

type Grants interface {
	For(ctx context.Context, g *store.Group) (grants.Set, error)
	BudgetFor(ctx context.Context, g *store.Group) (grants.Budget, error)
}

type LLMUpstreams interface {
	Invoke(ctx context.Context, req llmupstreams.InvokeRequest) (llmupstreams.InvokeResult, error)
	AcceptsImages(ctx context.Context, groupID int64, ref llmupstreams.LLMUpstreamRef) (bool, error)
}

type Actions interface {
	Do(ctx context.Context, req actions.Request) actions.Result
}

type Planner interface {
	Plan(ctx context.Context, req actions.Request) actions.Result
}

type Images interface {
	Put(ctx context.Context, key string, img imaging.Image, paired bool) error
}

type Options struct {
	DB             *gorm.DB
	KV             *kv.Store
	Bots           Bots
	Records        Records
	QuotaMarks     QuotaMarks
	Enrich         *enrich.Service
	Grants         Grants
	LLMUpstreams   LLMUpstreams
	Actions        Actions
	Plan           Planner
	Images         Images
	PublicURL      string
	Clock          func() time.Time
	TaskTimeout    time.Duration
	CleanupTimeout time.Duration
	PutTimeout     time.Duration
	MaxWait        time.Duration
	Slots          int
	SlotWait       time.Duration
	KVWaitPerGroup int
	KVWaitTotal    int
	GroupKV        *groupkv.Service
	Log            *slog.Logger
	ImageRef       func() string
}

type Runner struct {
	o     Options
	slots *slots
	root  context.Context
	stop  context.CancelFunc
	wg    sync.WaitGroup

	mu         sync.Mutex
	active     int
	waitGroups map[int64]int
	waitTotal  int
}

func New(o Options) *Runner {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.ImageRef == nil {
		o.ImageRef = newImageRef
	}
	if o.TaskTimeout == 0 {
		o.TaskTimeout = 2 * time.Minute
	}
	if o.CleanupTimeout == 0 {
		o.CleanupTimeout = 5 * time.Second
	}
	if o.PutTimeout == 0 {
		o.PutTimeout = 10 * time.Second
	}
	if o.Slots <= 0 {
		o.Slots = 1
	}
	if o.SlotWait == 0 {
		o.SlotWait = 30 * time.Second
	}
	if o.KVWaitPerGroup == 0 {
		o.KVWaitPerGroup = 600
	}
	if o.KVWaitTotal == 0 {
		o.KVWaitTotal = 1000
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Enrich == nil {
		o.Enrich = enrich.New(enrich.Options{})
	}
	root, stop := context.WithCancel(context.Background())
	return &Runner{o: o, slots: newSlots(o.Slots), root: root, stop: stop, waitGroups: map[int64]int{}}
}

func (r *Runner) Active() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active
}

func (r *Runner) start(ctx context.Context, body func(context.Context, *execution)) bool {
	wctx, cancel := context.WithTimeout(ctx, r.o.SlotWait)
	err := r.slots.acquire(wctx, false)
	cancel()
	if err != nil {
		return false
	}
	x := &execution{held: true, parked: make(chan struct{}), done: make(chan struct{})}
	r.mu.Lock()
	r.active++
	r.mu.Unlock()
	r.wg.Add(1)
	go r.exec(x, body)
	select {
	case <-x.done:
	case <-x.parked:
	}
	return true
}

func (r *Runner) exec(x *execution, body func(context.Context, *execution)) {
	// Not derived from asynq's ctx: Handle returns as soon as the execution first parks, and asynq cancels that ctx right after.
	ctx, cancel := context.WithTimeout(r.root, r.o.TaskTimeout)
	defer func() {
		cancel()
		if p := recover(); p != nil {
			r.o.Log.Error("runner execution panicked", "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
		}
		if x.held {
			r.slots.release()
		}
		r.mu.Lock()
		r.active--
		r.mu.Unlock()
		r.wg.Done()
		close(x.done)
	}()
	body(ctx, x)
}

// Drain waits for every execution to end. Those still running at the deadline can only be dropped, not put back: asynq recorded their tasks
// as done when Handle returned and will not hand them out again.
func (r *Runner) Drain(deadline time.Time) bool {
	if r.Active() == 0 {
		return true
	}
	done := make(chan struct{})
	go func() { r.wg.Wait(); close(done) }()
	t := time.NewTimer(time.Until(deadline))
	defer t.Stop()
	select {
	case <-done:
		return true
	case <-t.C:
	}
	n := r.Active()
	r.stop()
	c := time.NewTimer(r.o.CleanupTimeout)
	defer c.Stop()
	select {
	case <-done:
	case <-c.C:
	}
	r.o.Log.Warn("runner dropped executions at shutdown", "count", n, "still_running", r.Active())
	return false
}

func (r *Runner) Handle(ctx context.Context, t queue.Task) {
	var p queue.EventPayload
	if err := json.Unmarshal(t.Payload, &p); err != nil {
		r.o.Log.WarnContext(ctx, "runner bad payload", "task_id", t.ID, "err", err)
		return
	}
	taskID := p.TaskID
	if taskID == "" {
		taskID = t.ID
	}
	log := r.o.Log.With("task_id", taskID, "group_id", p.GroupID)
	if r.start(ctx, func(ctx context.Context, x *execution) {
		defer r.cleanup(taskID, log)
		r.process(ctx, x, taskID, p, log)
	}) {
		return
	}
	defer r.cleanup(taskID, log)
	r.process(ctx, nil, taskID, p, log)
}

func (r *Runner) process(ctx context.Context, x *execution, taskID string, p queue.EventPayload, log *slog.Logger) {
	if p.BotID == 0 {
		log.DebugContext(ctx, "runner drop task without bot")
		return
	}
	raw, found, err := r.o.KV.GetBytes(ctx, kv.TaskKey(taskID))
	if err != nil {
		log.WarnContext(ctx, "runner read staging failed", "err", err)
		return
	}
	if !found {
		log.WarnContext(ctx, "runner staging missing", "reason", ReasonStagingMissing)
		return
	}
	var st intake.Staged
	if err := json.Unmarshal(raw, &st); err != nil {
		log.WarnContext(ctx, "runner bad staging", "err", err)
		return
	}

	g, err := store.GetGroup(ctx, r.o.DB, p.GroupID)
	if errors.Is(err, store.ErrNotFound) {
		return
	}
	if err != nil {
		log.WarnContext(ctx, "runner read group failed", "err", err)
		return
	}
	// Disabled after the event was queued: dropped without a trace, like intake drops it.
	if g.MainBlueprintDisabled {
		evID, _ := intake.EventID(st.Snapshot)
		r.o.Log.DebugContext(ctx, "runner dropped task", "task_id", taskID, "group_id", g.ID, "event_id", evID, "reason", intake.ReasonMainDisabled)
		return
	}
	owner, err := r.o.Bots.Resolve(ctx, g.ID, p.BotID, p.Epoch)
	if err != nil {
		log.DebugContext(ctx, "runner drop task", "reason", err)
		return
	}
	bot := &records.TraceBot{ID: p.BotID}
	if owner != 0 {
		bot.OwnerTgID = &owner
	}
	if g.HeadCommitID == nil {
		log.DebugContext(ctx, "runner drop task", "reason", intake.ReasonNotWired)
		return
	}
	mainBP, err := store.GetMainBlueprint(ctx, r.o.DB, g.ID)
	if err != nil {
		log.ErrorContext(ctx, "runner read main blueprint failed", "err", err)
		return
	}
	trigger := p.Trigger
	if trigger == "" {
		trigger = records.TriggerAuto
	}
	tr := r.newTrace(taskID, trigger, g.ID, &st)
	tr.Bot = bot
	tr.Commit = new(*g.HeadCommitID)
	debugOn := mainBP.DebugUntil != nil && mainBP.DebugUntil.After(r.o.Clock())
	tr.Main.Blueprint = records.FrameBlueprint{ID: mainBP.ID, Key: mainBP.Key}
	graph, items, err := r.loadMain(ctx, g.ID, *g.HeadCommitID, mainBP, &tr.Main.Blueprint)
	if queued := r.o.Clock().Sub(st.AcceptedAt); x == nil || (r.o.MaxWait > 0 && queued > r.o.MaxWait) {
		r.expire(ctx, tr, queued, log)
		return
	}
	if err != nil {
		log.ErrorContext(ctx, "runner read main blueprint version failed", "blueprint_id", mainBP.ID, "commit_id", *g.HeadCommitID, "err", err)
		r.failNoVersion(&tr)
		r.finish(&tr, debugOn, nil, log)
		return
	}
	s := newExecState(r, taskID, g, &tr, log)
	s.loadSub = r.commitSubs(g.ID, items)
	if bs, err := store.ListBypasses(ctx, r.o.DB, g.ID); err != nil {
		log.ErrorContext(ctx, "runner read bypasses failed", "err", err)
	} else {
		s.bypasses = make(map[string]int64, len(bs))
		for _, b := range bs {
			s.bypasses[b.NodeID] = b.CalleeBlueprintID
		}
	}
	s.exec = x
	s.botID, s.epoch, s.ownerTgID = p.BotID, p.Epoch, owner
	r.prepareTask(ctx, s, g, p.BotID, log)
	r.runMain(ctx, s, graph, log)
	r.finish(&tr, debugOn, s, log)
}

// loadMain reads the main blueprint's version in the given commit; the whole execution uses this commit even
// if someone commits meanwhile.
func (r *Runner) loadMain(ctx context.Context, groupID, commitID int64, b *store.Blueprint, fb *records.FrameBlueprint) (*blueprint.Graph, []store.BlueprintCommitItem, error) {
	_, items, err := store.GetCommit(ctx, r.o.DB, groupID, commitID)
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(items, func(it store.BlueprintCommitItem) bool { return it.BlueprintID == b.ID })
	if i < 0 {
		return nil, nil, fmt.Errorf("commit %d has no main blueprint", commitID)
	}
	fb.Name = items[i].Name
	v, err := store.GetVersionByID(ctx, r.o.DB, groupID, items[i].VersionID)
	if err != nil {
		return nil, nil, err
	}
	fb.Version = v.Version
	g, err := blueprint.DecodeGraph([]byte(v.Graph), true)
	if err != nil {
		return nil, nil, err
	}
	return &g, items, nil
}

// commitSubs loads sub blueprints from the execution's commit; a version is read only when a call reaches it.
func (r *Runner) commitSubs(groupID int64, items []store.BlueprintCommitItem) subLoader {
	return func(ctx context.Context, key string) (*subGraph, error) {
		b, err := store.GetBlueprintByKey(ctx, r.o.DB, groupID, key)
		if err != nil {
			return nil, fmt.Errorf("sub blueprint %q: %w", key, err)
		}
		i := slices.IndexFunc(items, func(it store.BlueprintCommitItem) bool { return it.BlueprintID == b.ID })
		if i < 0 || (b.IsMain != nil && *b.IsMain) {
			return nil, fmt.Errorf("sub blueprint %q is not in the commit", key)
		}
		v, err := store.GetVersionByID(ctx, r.o.DB, groupID, items[i].VersionID)
		if err != nil {
			return nil, err
		}
		g, err := blueprint.DecodeGraph([]byte(v.Graph), false)
		if err != nil {
			return nil, err
		}
		sg, err := newSubGraph(records.FrameBlueprint{ID: b.ID, Key: b.Key, Name: items[i].Name, Version: v.Version}, &g)
		if err == nil {
			sg.debug = b.DebugUntil != nil && b.DebugUntil.After(r.o.Clock())
		}
		return sg, err
	}
}

func (r *Runner) expire(ctx context.Context, tr records.Trace, queued time.Duration, log *slog.Logger) {
	tr.Outcome = records.OutcomeExpired
	if r.o.Records != nil {
		wctx, cancel := context.WithTimeout(context.Background(), r.o.CleanupTimeout)
		err := r.o.Records.WriteTrace(wctx, tr, records.KeptForExpired)
		cancel()
		if err != nil {
			log.ErrorContext(ctx, "runner write trace failed", "blueprint_id", tr.Main.Blueprint.ID, "err", err)
		}
	}
	log.InfoContext(ctx, "runner task expired", "queued_ms", queued.Milliseconds())
}

func (r *Runner) cleanup(taskID string, log *slog.Logger) {
	// The task's context has usually expired by now (that is often why we are here), and using it would make the delete fail outright.
	ctx, cancel := context.WithTimeout(context.Background(), r.o.CleanupTimeout)
	defer cancel()
	if err := r.o.KV.Del(ctx, kv.TaskKey(taskID)); err != nil {
		log.Warn("runner delete staging failed", "err", err)
	}
}

func (r *Runner) newTrace(taskID, trigger string, groupID int64, st *intake.Staged) records.Trace {
	edited := st.Snapshot.Message != nil && st.Snapshot.Message.EditDate != 0
	tr := records.Trace{
		V:         records.TraceVersion,
		Task:      taskID,
		GroupID:   groupID,
		Event:     st.Snapshot.Event,
		Trigger:   trigger,
		Edited:    edited,
		StartedAt: r.now(),
		Snapshot:  st.Snapshot,
		Labels:    []string{},
		Recorded:  []records.RecordedAt{},
		Profiles:  []records.ProfileUse{},
		Main:      records.Frame{Steps: []records.Step{}},
	}
	if !st.AcceptedAt.IsZero() {
		q := tr.StartedAt.Sub(st.AcceptedAt).Milliseconds()
		tr.QueuedMS = &q
	}
	if edited {
		d := time.Unix(int64(st.Snapshot.Message.EditDate), 0).UTC()
		tr.EditDate = &d
	}
	return tr
}

func (r *Runner) now() time.Time { return r.o.Clock().UTC() }

func (r *Runner) failNoVersion(tr *records.Trace) {
	e := internalErr()
	tr.Main.Steps = append(tr.Main.Steps, records.Step{StartedAt: r.now(), Status: records.StatusFailed, Error: &e})
	tr.Outcome = records.OutcomeFailed
}

// runMain walks the main blueprint from the event source of this event. Any node failing in the main
// blueprint fails the whole execution.
func (r *Runner) runMain(ctx context.Context, s *execState, g *blueprint.Graph, log *slog.Logger) {
	tr := s.tr
	src, en, ok := sourceOf(g, tr.Event)
	if !ok {
		log.ErrorContext(ctx, "runner graph has no source", "blueprint_id", tr.Main.Blueprint.ID, "version", tr.Main.Blueprint.Version, "event", tr.Event)
		r.failNoVersion(tr)
		return
	}
	f := s.newFrame(tr.Main.Blueprint, g, true, en, &tr.Main)
	s.startImageStorage()
	switch r.walk(ctx, f, src, log) {
	case frameReturned, frameStopped:
		tr.Outcome = records.OutcomeOK
	case frameAborted:
		tr.Outcome = records.OutcomeAborted
	case frameFailed:
		tr.Outcome = records.OutcomeFailed
	}
}

// sourceOf finds the event source the main blueprint starts from for this event, with its enrichment settings.
func sourceOf(g *blueprint.Graph, event string) (*blueprint.GraphNode, nodes.Enrich, bool) {
	id := blueprint.SourceNodeID(event)
	i := slices.IndexFunc(g.Nodes, func(n blueprint.GraphNode) bool { return n.ID == id })
	if i < 0 || g.Nodes[i].Kind != nodes.KindEventSource {
		return nil, nodes.Enrich{}, false
	}
	n := &g.Nodes[i]
	k, _ := nodes.Get(nodes.KindEventSource)
	c, errs := k.ParseConfig(n.Config)
	sc, ok := c.(*nodes.EventSourceConfig)
	if len(errs) > 0 || !ok {
		return n, nodes.Enrich{}, true
	}
	return n, sc.Enrich, true
}

// walk runs one frame from node until an execution output with no edge, or a node fails. Every frame has its
// own step limit (its node count); the task timeout is the execution's.
func (r *Runner) walk(ctx context.Context, f *frame, node *blueprint.GraphNode, log *slog.Logger) frameEnd {
	g := f.graph
	byID := make(map[string]*blueprint.GraphNode, len(g.Nodes))
	for i := range g.Nodes {
		byID[g.Nodes[i].ID] = &g.Nodes[i]
	}
	type out struct{ node, port string }
	next := make(map[out]string, len(g.Edges))
	for _, e := range g.Edges {
		next[out{e.From, e.Port}] = e.To
	}
	for steps := 1; ; steps++ {
		step := records.Step{NodeID: node.ID, Kind: node.Kind, Name: node.Name, StartedAt: r.now()}
		if steps > len(g.Nodes) {
			log.ErrorContext(ctx, "runner step limit exceeded", "blueprint_id", f.bp.ID, "node_id", node.ID)
			r.fail(f, step, internalErr())
			return frameFailed
		}
		f.node = node
		res, inputs, err := r.run(ctx, f, node, log)
		step.DurationMS = r.now().Sub(step.StartedAt).Milliseconds()
		step.Inputs = stepInputs(inputs)
		step.Call, f.call = f.call, nil
		if res.Var != nil {
			f.vars[node.Ref] = res.Var
		}
		recordStepOutput(&step, res, err == nil, f.tr)
		if err != nil {
			return r.failNode(ctx, f, node, step, err, log)
		}
		step.Status = records.StatusOK
		if res.Port != "" {
			p := res.Port
			step.Port = &p
		}
		f.rec.Steps = append(f.rec.Steps, step)
		if node.Kind == nodes.KindRecordSink {
			f.tr.Recorded = append(f.tr.Recorded, records.RecordedAt{Blueprint: f.bp.Key, Node: node.ID})
			if res.Step.RecordSubject != "" {
				f.tr.Subject = res.Step.RecordSubject
			}
			if res.Step.RecordSubjectMissing {
				f.rec.Steps[len(f.rec.Steps)-1].Record = &records.StepRecord{SubjectMissing: true}
			}
			f.recordImageStorage(node)
			if ids := f.recordImages(ctx); len(ids) > 0 {
				st := &f.rec.Steps[len(f.rec.Steps)-1]
				if st.Record == nil {
					st.Record = &records.StepRecord{}
				}
				st.Record.Images = ids
			}
		}
		if f.dry {
			dryStep(f.tr, node, &f.rec.Steps[len(f.rec.Steps)-1])
		}
		if res.Stop {
			return frameStopped
		}
		to, ok := next[out{node.ID, res.Port}]
		if !ok || byID[to] == nil {
			// A failed output left unconnected fails this frame; the failed step itself is the one the output stands for.
			if res.Port == nodes.PortFailed {
				return frameFailed
			}
			return frameReturned
		}
		node = byID[to]
	}
}

func hasFailedOutput(k nodes.Kind, c nodes.Config) bool {
	return slices.ContainsFunc(k.Ports(c), func(p nodes.Port) bool { return p.Kind == nodes.PortExecOut && p.Name == nodes.PortFailed })
}

func stepInputs(in map[string]nodes.InputTrace) map[string]records.StepInput {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]records.StepInput, len(in))
	for name, t := range in {
		out[name] = records.StepInput{Ref: t.Ref, Const: t.Const,
			Got: records.InputGot{Snapshot: t.Got.Snapshot, Nil: t.Got.Nil, Value: t.Got.Value}}
	}
	return out
}

func recordStepOutput(step *records.Step, res nodes.Result, ok bool, tr *records.Trace) {
	if res.Step.Decision != nil {
		step.Decision = decisionStep(res.Step.Decision, ok)
		step.Decision.Images = decisionImages(res.Step.Images)
	}
	if c := res.Step.Condition; c != nil {
		step.Condition = conditionStep(c)
	}
	if a := res.Step.Action; a != nil {
		step.Action = actionStep(a)
	}
	if res.Step.Labels != nil {
		step.Labels = mergeLabels(tr, res.Step.Labels)
	}
	if k := res.Step.KV; k != nil {
		step.KV = kvStep(k)
	}
	if q := res.Step.Quick; q != nil {
		step.Result, step.Unmet = nodes.PortNo, q.Unmet
		if q.Result {
			step.Result = nodes.PortYes
		}
	}
	if s := res.Step.Switch; s != nil {
		step.Branch = s.Branch
		step.Evals = make([]records.SwitchEval, len(s.Evals))
		for i, ev := range s.Evals {
			step.Evals[i] = records.SwitchEval{Branch: ev.Branch, Value: ev.Value, Reads: reads(ev.Reads)}
			if e := ev.Error; e != nil {
				step.Evals[i].Error = &records.ExprIssue{Code: e.Code, From: e.From, To: e.To, Param: e.Param, Detail: e.Detail}
			}
		}
	}
}

func reads(rs []condexpr.Read) []records.Read {
	out := make([]records.Read, len(rs))
	for i, r := range rs {
		out[i] = records.Read{Path: r.Path, Nil: r.Nil, NilAt: r.NilAt, Value: r.Value}
	}
	return out
}

// failNode records a failed step. Quota and group KV busy marks go on the blueprint the node is in.
func (r *Runner) failNode(ctx context.Context, f *frame, node *blueprint.GraphNode, step records.Step, err error, log *slog.Logger) frameEnd {
	e := classify(ctx, err)
	if e.Category == CategoryInternal && !errors.Is(err, errPanic) {
		log.ErrorContext(ctx, "runner node failed", "blueprint_id", f.bp.ID, "node_id", node.ID, "err", err)
	}
	if e.Category == CategoryQuota && !f.dry {
		r.markQuota(f.bp.ID, &step, err, log)
	}
	if e.Category == CategoryGroupKV && e.Reason == groupkv.ReasonBusy && !f.dry {
		r.markBusy(f.bp.ID, f.group.ID, &step, log)
	}
	r.fail(f, step, e)
	if e.Category == CategoryServiceBotChanged {
		f.botChanged = true
	}
	if aborted(e) {
		return frameAborted
	}
	return frameFailed
}

// aborted is R8's "中止": the execution stops in every frame instead of a call node taking its failed output.
func aborted(e records.StepError) bool {
	return e.Category == CategoryServiceBotChanged || e.Category == CategoryTimeout && e.Reason == ReasonTaskTimeout
}

func mergeLabels(tr *records.Trace, labels []string) *records.StepLabels {
	out := &records.StepLabels{Added: []string{}, Dropped: []string{}}
	for _, l := range labels {
		switch {
		case slices.Contains(tr.Labels, l):
		case len(tr.Labels) >= nodes.MaxLabelsPerRecord:
			out.Dropped = append(out.Dropped, l)
		default:
			tr.Labels = append(tr.Labels, l)
			out.Added = append(out.Added, l)
		}
	}
	return out
}

func (r *Runner) markQuota(blueprintID int64, step *records.Step, err error, log *slog.Logger) {
	var qe *llmupstreams.QuotaError
	if r.o.QuotaMarks == nil || !errors.As(err, &qe) {
		return
	}
	f := records.QuotaFailure{BlueprintID: blueprintID, At: r.now(), NodeID: step.NodeID, NodeName: step.Name, ResetAt: qe.ResetAt}
	if d := step.Decision; d != nil && d.LLMUpstream != nil {
		f.LLMUpstreamID, f.LLMUpstreamName = d.LLMUpstream.ID, d.LLMUpstream.Name
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.o.CleanupTimeout)
	defer cancel()
	if err := r.o.QuotaMarks.MarkQuotaFailure(ctx, f); err != nil {
		log.Error("runner mark quota failure failed", "blueprint_id", blueprintID, "err", err)
	}
}

func (r *Runner) markBusy(blueprintID, groupID int64, step *records.Step, log *slog.Logger) {
	if r.o.GroupKV == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.o.CleanupTimeout)
	defer cancel()
	if err := r.o.GroupKV.MarkBusy(ctx, blueprintID, groupID, step.NodeID, step.Name, r.now()); err != nil {
		log.Error("runner mark group kv busy failed", "blueprint_id", blueprintID, "err", err)
	}
}

func (r *Runner) fail(f *frame, step records.Step, e records.StepError) {
	step.Status = records.StatusFailed
	step.Error = &e
	f.rec.Steps = append(f.rec.Steps, step)
}

func (r *Runner) run(ctx context.Context, f *frame, n *blueprint.GraphNode, log *slog.Logger) (res nodes.Result, traces map[string]nodes.InputTrace, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.ErrorContext(ctx, "runner node panicked", "node_id", n.ID, "kind", n.Kind, "stack", string(debug.Stack()))
			res, err = nodes.Result{Step: res.Step}, errPanic
		}
	}()
	kind, ok := nodes.Get(n.Kind)
	if !ok {
		return nodes.Result{}, nil, fmt.Errorf("unknown node kind %q", n.Kind)
	}
	cfg, errs := kind.ParseConfig(n.Config)
	if cc, ok := cfg.(*nodes.CallConfig); ok && len(errs) == 0 && f.bypassed(ctx, n, cc) {
		// Bypass skips the inputs too: a required input reading nil must not send it to failed.
		f.call = &records.Call{End: records.CallBypassed}
		return nodes.Result{Port: nodes.PortOut}, nil, nil
	}
	if len(errs) == 0 {
		errs = nodes.Bind(n.Kind, cfg, f.parseContext(ctx, cfg), n.Inputs)
	}
	if len(errs) > 0 {
		return nodes.Result{}, nil, fmt.Errorf("bad config: %v", errs)
	}
	in, traces, err := nodes.ReadInputs(n.Kind, cfg, f.Frame(), n.Inputs)
	if ni, ok := errors.AsType[*nodes.NilInputError](err); ok && hasFailedOutput(kind, cfg) {
		// research R8: a required input reading nil sends the node to its failed output instead of failing it.
		f.call = &records.Call{End: records.CallFailed}
		return nodes.Result{Port: nodes.PortFailed}, map[string]nodes.InputTrace{ni.Input: {Ref: ni.Ref, Got: nodes.InputGot{Snapshot: f.nilSource(ni.Ref), Nil: true}}}, nil
	}
	if err != nil {
		return nodes.Result{}, traces, err
	}
	res, err = kind.Run(ctx, f, cfg, in)
	return res, traces, err
}

// finish writes what the execution leaves behind: the execution record, the main blueprint's temporary
// execution log, and the sub blueprints' (writeSubTraces).
func (r *Runner) finish(tr *records.Trace, debugOn bool, s *execState, log *slog.Logger) {
	tr.DurationMS = r.now().Sub(tr.StartedAt).Milliseconds()
	recorded := len(tr.Recorded) > 0
	// The contract lists no trace for an aborted execution; it is kept the way a failed one is, so it is not lost.
	failed := tr.Outcome == records.OutcomeFailed || tr.Outcome == records.OutcomeAborted
	if recorded || failed || debugOn {
		r.storeImages(tr, s, log)
	}
	if recorded && r.o.Records != nil {
		ctx, cancel := context.WithTimeout(context.Background(), r.o.CleanupTimeout)
		err := r.o.Records.WriteRecord(ctx, *tr)
		cancel()
		if err != nil {
			log.Error("runner write record failed", "blueprint_id", tr.Main.Blueprint.ID, "err", err)
			tr.Outcome = records.OutcomeFailed
			tr.Error = &records.StepError{Category: CategoryInternal, Reason: ReasonRecordWrite}
			failed = true
		}
	}
	if s != nil && r.o.Records != nil {
		r.writeSubTraces(tr, s.entered, log)
	}
	if (failed || debugOn) && r.o.Records != nil {
		kept := records.KeptForDebug
		if failed {
			kept = records.KeptForFailed
		}
		ctx, cancel := context.WithTimeout(context.Background(), r.o.CleanupTimeout)
		err := r.o.Records.WriteTrace(ctx, *tr, kept)
		cancel()
		if err != nil {
			log.Error("runner write trace failed", "blueprint_id", tr.Main.Blueprint.ID, "err", err)
		}
	}
	attrs := []any{"blueprint_id", tr.Main.Blueprint.ID, "version", tr.Main.Blueprint.Version, "outcome", tr.Outcome, "duration_ms", tr.DurationMS}
	if tr.Commit != nil {
		attrs = append(attrs, "commit_id", *tr.Commit)
	}
	if tr.QueuedMS != nil {
		attrs = append(attrs, "queued_ms", *tr.QueuedMS)
	}
	if failed && tr.Error != nil {
		attrs = append(attrs, "category", tr.Error.Category, "reason", tr.Error.Reason)
	} else if failed {
		var last *records.Step
		var in string
		records.Walk(*tr, func(bp records.FrameBlueprint, st records.Step) {
			if st.Error != nil {
				last, in = &st, bp.Key
			}
		})
		if last != nil {
			attrs = append(attrs, "category", last.Error.Category, "reason", last.Error.Reason, "blueprint", in, "node_id", last.NodeID)
		}
	}
	log.Info("runner executed", attrs...)
}

// writeSubTraces leaves sub blueprints their own temporary execution logs (contracts/execution.md §5), one per
// sub blueprint under {task}-{blueprint ID}: one whose debug mode is on gets every call of it this execution,
// merged into one frame; otherwise only the calls whose failure a failed output caught, and only when the
// execution ended normally. A caught failure counts toward that sub blueprint's failures, never the main
// blueprint's. The log holds the event and the sub blueprint's own steps, nothing of the main blueprint or
// other sub blueprints: no profiles, no images.
func (r *Runner) writeSubTraces(tr *records.Trace, entered []subFrame, log *slog.Logger) {
	ok := tr.Outcome == records.OutcomeOK
	var order []int64
	byBP := map[int64][]subFrame{}
	for _, e := range entered {
		if !e.sg.debug && (!ok || !e.caught) {
			continue
		}
		id := e.sg.bp.ID
		if _, seen := byBP[id]; !seen {
			order = append(order, id)
		}
		byBP[id] = append(byBP[id], e)
	}
	for _, id := range order {
		segs := byBP[id]
		failed := false
		var steps []records.Step
		for _, e := range segs {
			failed = failed || (ok && e.caught)
			steps = append(steps, e.frame.Steps...)
		}
		main := *segs[0].frame
		main.Steps = steps
		st := records.Trace{
			V: tr.V, Task: tr.Task, GroupID: tr.GroupID, Commit: tr.Commit, Event: tr.Event, Trigger: tr.Trigger,
			Edited: tr.Edited, EditDate: tr.EditDate, StartedAt: tr.StartedAt, DurationMS: tr.DurationMS,
			Snapshot: tr.Snapshot, Labels: []string{}, Recorded: []records.RecordedAt{}, Profiles: []records.ProfileUse{},
			Outcome: tr.Outcome, QueuedMS: tr.QueuedMS, Bot: tr.Bot, Main: main,
		}
		kept := records.KeptForDebug
		if failed {
			kept, st.Outcome = records.KeptForFailed, records.OutcomeFailed
		}
		ctx, cancel := context.WithTimeout(context.Background(), r.o.CleanupTimeout)
		err := r.o.Records.WriteSubTrace(ctx, st, id, kept)
		cancel()
		if err != nil {
			log.Error("runner write sub blueprint trace failed", "blueprint_id", id, "err", err)
		}
	}
}

func (r *Runner) storeImages(tr *records.Trace, s *execState, log *slog.Logger) {
	if s == nil {
		return
	}
	kept := tr.KeptImages()
	hasLast := map[string]bool{}
	for _, it := range tr.Images {
		if it.Kind == material.KindGIFLast && it.Status == enrich.StatusImageOK {
			hasLast[it.FileUniqueID] = true
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.o.PutTimeout)
	defer cancel()
	done := map[string]bool{}
	for i := range tr.Images {
		it := &tr.Images[i]
		img := s.pngs[it.ID]
		if it.Status != enrich.StatusImageOK || it.Key == nil || img == nil {
			continue
		}
		if !kept[it.ID] {
			// No Put here: it would refresh put_at and so keep the image longer on behalf of a group that does not store images.
			it.Stored = s.pooled[it.ID]
			continue
		}
		if r.o.Images == nil {
			continue
		}
		ok, tried := done[*it.Key]
		if !tried {
			// Images taken from the pool too: without a fresh put_at, cleanup could delete one before its ref is written.
			err := r.o.Images.Put(ctx, *it.Key, *img, it.Kind == material.KindGIFFirst && hasLast[it.FileUniqueID])
			if err != nil {
				log.Error("runner put image failed", "blueprint_id", tr.Main.Blueprint.ID, "image", it.ID, "err", err)
			}
			ok = err == nil
			done[*it.Key] = ok
		}
		it.Stored = ok
	}
}

func decisionStep(d *nodes.DecisionOutput, ok bool) *records.DecisionStep {
	ds := &records.DecisionStep{
		LLMUpstream:       &records.LLMUpstreamRef{Kind: d.LLMUpstream.Kind, ID: d.LLMUpstream.ID, Name: d.LLMUpstreamName},
		Model:             d.Model,
		KeyType:           d.KeyType,
		Requests:          d.Requests,
		InputTokens:       d.InputTokens,
		OutputTokens:      d.OutputTokens,
		Material:          d.Material,
		Response:          d.Response,
		ResponseTruncated: d.ResponseTruncated,
		Missing:           []records.Missing{},
		QuotaResetAt:      d.QuotaResetAt,
	}
	for _, m := range d.Missing {
		ds.Missing = append(ds.Missing, records.Missing{Kind: m.Kind, Status: m.Status})
	}
	for _, a := range d.Attempts {
		n := a.Requests
		ds.Attempts = append(ds.Attempts, records.Attempt{
			StartedAt:    a.StartedAt,
			DurationMS:   a.Duration.Milliseconds(),
			WaitedMS:     optMS(a.Waited),
			Outcome:      a.Outcome,
			Requests:     &n,
			RetryAfterMS: optMS(a.RetryAfter),
			Stop:         a.Stop,
		})
	}
	if ok && d.Answers != nil {
		ds.Answers = make(map[string]records.Answer, len(d.Answers))
		for q, a := range d.Answers {
			ds.Answers[q] = answer(a)
		}
	}
	return ds
}

func optMS(d time.Duration) *int64 {
	if d <= 0 {
		return nil
	}
	ms := d.Milliseconds()
	return &ms
}

func decisionImages(im *nodes.ImagesOutput) *records.DecisionImages {
	if im == nil {
		return nil
	}
	out := &records.DecisionImages{Sent: make([]records.SentImage, len(im.Sent)), Reason: im.Reason}
	for i, s := range im.Sent {
		out.Sent[i] = records.SentImage{Ref: s.Ref, Image: s.Image}
	}
	return out
}

func conditionStep(c *nodes.ConditionOutput) *records.ConditionStep {
	cs := &records.ConditionStep{Expr: c.Expr, Result: c.Result, Reads: make([]records.Read, len(c.Reads))}
	for i, r := range c.Reads {
		cs.Reads[i] = records.Read{Path: r.Path, Nil: r.Nil, NilAt: r.NilAt, Value: r.Value}
	}
	if e := c.Error; e != nil {
		cs.Error = &records.ExprIssue{Code: e.Code, From: e.From, To: e.To, Param: e.Param, Detail: e.Detail}
	}
	return cs
}

func kvStep(k *nodes.KVTrace) *records.KVStep {
	ks := &records.KVStep{Op: k.Op, Args: maps.Clone(k.Args), Write: k.Write, DryRun: k.DryRun, WaitedMS: k.Waited.Milliseconds()}
	if r := k.Result; r != nil {
		f := r.Fields
		out := &records.KVResult{Value: f["value"], Number: f["number"], Bool: f["bool"], Full: r.Full}
		if v, ok := f["exists"].(bool); ok {
			out.Exists = &v
		}
		if v, ok := f["ok"].(bool); ok {
			out.OK = &v
		}
		ks.Result = out
	}
	if e := k.Error; e != nil {
		ks.Error = &records.ExprIssue{Code: e.Code, From: e.From, To: e.To, Param: e.Param, Detail: e.Detail, Field: k.ErrorField}
	}
	return ks
}

func answer(a llmclient.Answer) records.Answer {
	out := records.Answer{Uncertain: a.Uncertain, Choice: a.Choice, Probability: a.Probability, Probabilities: a.Probabilities, Confidence: a.Confidence}
	if !a.Uncertain && a.Choice == "" {
		y := a.Yes
		out.Yes = &y
	}
	return out
}

func actionStep(a *nodes.ActionTrace) *records.ActionStep {
	as := &records.ActionStep{
		Action: a.Action, Result: a.Result, Reason: a.Reason, Raw: a.Raw, Effective: a.Effective,
		MessageID: a.MessageID, Seconds: a.Seconds, Text: a.Text, Truncated: a.Truncated,
		ReplyTo: a.ReplyTo, DeleteAfter: a.DeleteAfter,
	}
	if t := a.Target; t != nil {
		as.Target = &records.ActionTarget{ID: t.ID, Name: t.Name, Channel: t.IsChannel}
	}
	if a.Reads != nil {
		as.Reads = make([]records.Read, len(a.Reads))
		for i, r := range a.Reads {
			as.Reads[i] = records.Read{Path: r.Path, Nil: r.Nil, NilAt: r.NilAt, Value: r.Value}
		}
	}
	if e := a.Error; e != nil {
		as.Error = &records.ExprIssue{Code: e.Code, From: e.From, To: e.To, Param: e.Param, Detail: e.Detail}
	}
	for _, m := range a.Mentions {
		as.Mentions = append(as.Mentions, records.ActionMention{ID: m.TgID, Name: m.Name, Username: m.Username, Channel: m.IsChannel, Source: m.Source})
	}
	for _, rc := range a.Recipients {
		as.Recipients = append(as.Recipients, records.ActionRecipient{ID: rc.TgID, Name: rc.Name, Result: rc.Result, Reason: rc.Reason, Merged: rc.Merged, Text: rc.Text,
			Attempts: actionAttempts(rc.Attempts)})
	}
	as.Attempts = actionAttempts(a.Attempts)
	return as
}

func actionAttempts(in []actions.Attempt) []records.Attempt {
	if len(in) == 0 {
		return nil
	}
	out := make([]records.Attempt, len(in))
	for i, a := range in {
		out[i] = records.Attempt{StartedAt: a.StartedAt, DurationMS: a.Duration.Milliseconds(), Outcome: a.Outcome, Stop: a.Stop}
		if a.RetryAfter > 0 {
			ms := a.RetryAfter.Milliseconds()
			out[i].RetryAfterMS = &ms
		}
	}
	return out
}

func (r *Runner) prepareTask(ctx context.Context, task *execState, g *store.Group, botID int64, log *slog.Logger) {
	var lim enrich.Limit
	if r.o.Grants != nil {
		if set, err := r.o.Grants.For(ctx, g); err != nil {
			log.ErrorContext(ctx, "runner read grants failed", "err", err)
		} else {
			task.grants = set
		}
		if b, err := r.o.Grants.BudgetFor(ctx, g); err != nil {
			log.ErrorContext(ctx, "runner read lookup budget failed", "err", err)
		} else {
			lim = enrich.Limit{Lookups: b.Lookups, Window: b.Duration()}
		}
	}
	task.session = r.o.Enrich.Session(botID, lim)
}
