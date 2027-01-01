package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/enrich"
	"github.com/madousho-ai/madoumaki/internal/intake"
	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
)

type DryRunInput struct {
	Group *store.Group
	BotID int64
	// Set is the resolved workspace, holding the target and, for the main blueprint, the sub blueprints it calls.
	Set blueprint.Set
	// Target is the key of the blueprint to run: main walks the whole path, a sub blueprint is run alone from
	// its start node with Inputs (by plain input ID, as on a call node) read against the sample's evt.
	Target string
	Inputs map[string]nodes.Input
	// MainID is the main blueprint's row ID, 0 when the group never committed.
	MainID   int64
	Snapshot material.Snapshot
	Seed     enrich.Seed
	RunAt    int64
}

// DryRun walks the workspace from the target. Workspace graphs carry no version: a frame of a blueprint
// changed in the workspace has version 0 (and row ID 0 if it was never committed), and the trace's commit is
// the workspace's base (nil when there is none). Bypasses apply as they are set; main_blueprint_disabled
// does not.
func (r *Runner) DryRun(ctx context.Context, in DryRunInput) records.Trace {
	var b [8]byte
	_, _ = rand.Read(b[:])
	taskID := "dry-" + hex.EncodeToString(b[:])
	log := r.o.Log.With("task_id", taskID, "group_id", in.Group.ID)
	tr := r.newTrace(taskID, records.TriggerDryRun, in.Group.ID, &intake.Staged{Snapshot: in.Snapshot})
	tr.DryRun, tr.Workspace = true, true
	if in.Set.Base != nil {
		tr.Commit = new(*in.Set.Base)
	}

	s := newExecState(r, taskID, in.Group, &tr, log)
	s.loadSub = r.workspaceSubs(in.Group.ID, in.Set)
	s.botID, s.dry = in.BotID, true
	if in.RunAt != 0 {
		s.runAt = in.RunAt
	}
	if bs, err := store.ListBypasses(ctx, r.o.DB, in.Group.ID); err != nil {
		log.ErrorContext(ctx, "runner read bypasses failed", "err", err)
	} else {
		s.bypasses = make(map[string]int64, len(bs))
		for _, b := range bs {
			s.bypasses[b.NodeID] = b.CalleeBlueprintID
		}
	}
	r.prepareTask(ctx, s, in.Group, in.BotID, log)
	s.session.Seed(in.Seed)
	s.session.ReadOnly()
	if in.Target == blueprint.MainKey || in.Target == "" {
		main := in.Set.Blueprints[blueprint.MainKey]
		g := main.Graph
		tr.Main.Blueprint = records.FrameBlueprint{ID: in.MainID, Key: blueprint.MainKey, Name: main.Name}
		r.runMain(ctx, s, &g, log)
	} else {
		r.dryRunSub(ctx, s, in.Target, in.Inputs, log)
	}
	tr.DurationMS = r.now().Sub(tr.StartedAt).Milliseconds()
	return tr
}

// BindSubInputs binds a dry run's plain inputs for the sub blueprint key with signature sig the way a call
// node of the main blueprint would bind them: references are read against evt only, text, number and bool are
// constants.
func BindSubInputs(key string, sig nodes.Signature, inputs map[string]nodes.Input) (nodes.Config, []nodes.FieldError) {
	k, _ := nodes.Get(nodes.KindCallBlueprint)
	raw, _ := json.Marshal(map[string]string{"blueprint": key})
	cfg, errs := k.ParseConfig(raw)
	if len(errs) > 0 {
		return nil, errs
	}
	pctx := nodes.ParseContext{Event: sig.Event, Callees: map[string]nodes.Signature{key: sig}}
	return cfg, nodes.Bind(nodes.KindCallBlueprint, cfg, pctx, inputs)
}

// dryRunSub runs one sub blueprint alone. It is called from a main frame with no graph, the way a call node
// would call it, and the callee's frame becomes the trace's main frame; nothing of the host frame is kept.
func (r *Runner) dryRunSub(ctx context.Context, s *execState, key string, inputs map[string]nodes.Input, log *slog.Logger) {
	tr := s.tr
	host := s.newFrame(records.FrameBlueprint{Key: blueprint.MainKey}, &blueprint.Graph{}, true, nodes.Enrich{}, &records.Frame{})
	host.node = &blueprint.GraphNode{Kind: nodes.KindCallBlueprint}
	fail := func(e records.StepError) {
		tr.Outcome, tr.Error = records.OutcomeFailed, &e
	}
	sg, err := s.sub(ctx, key)
	if err != nil {
		log.ErrorContext(ctx, "runner dry run sub blueprint unreadable", "blueprint", key, "err", err)
		tr.Main.Blueprint = records.FrameBlueprint{Key: key}
		fail(internalErr())
		return
	}
	tr.Main = records.Frame{Blueprint: sg.bp, Steps: []records.Step{}}
	cfg, errs := BindSubInputs(key, sg.sig, inputs)
	if len(errs) > 0 {
		log.ErrorContext(ctx, "runner dry run inputs do not bind", "blueprint", key, "errs", fmt.Sprint(errs))
		fail(internalErr())
		return
	}
	k, _ := nodes.Get(nodes.KindCallBlueprint)
	in, _, err := nodes.ReadInputs(nodes.KindCallBlueprint, cfg, host.Frame(), inputs)
	if err != nil {
		fail(classify(ctx, err))
		return
	}
	res, err := k.Run(ctx, host, cfg, in)
	if host.call != nil && host.call.Frame != nil {
		tr.Main = *host.call.Frame
	}
	switch {
	case errors.As(err, new(*abortError)):
		tr.Outcome = records.OutcomeAborted
	case err != nil:
		fail(classify(ctx, err))
	case res.Port == nodes.PortFailed:
		tr.Outcome = records.OutcomeFailed
	default:
		tr.Outcome = records.OutcomeOK
	}
}

func dryStep(tr *records.Trace, node *blueprint.GraphNode, step *records.Step) {
	if node.Kind == nodes.KindRecordSink {
		rec := &records.StepRecord{WouldRecord: true, Labels: slices.Clone(tr.Labels), ImageStorage: records.ImageStorageMetadata}
		if step.Record != nil {
			rec.SubjectMissing = step.Record.SubjectMissing
			rec.Images = step.Record.Images
		}
		if rec.Labels == nil {
			rec.Labels = []string{}
		}
		if is := tr.ImageStore; is != nil {
			rec.ImageStorage, rec.Downgraded = is.Actual, is.Downgraded
		}
		step.Record = rec
	}
}

// workspaceSubs reads sub blueprints from the workspace. One taken unchanged from the base commit has its row ID
// and committed version; a changed one has version 0, and row ID 0 too if it was never committed.
func (r *Runner) workspaceSubs(groupID int64, set blueprint.Set) subLoader {
	return func(ctx context.Context, key string) (*subGraph, error) {
		b, ok := set.Blueprints[key]
		if !ok || key == blueprint.MainKey {
			return nil, fmt.Errorf("sub blueprint %q is not in the workspace", key)
		}
		fb := records.FrameBlueprint{Key: key, Name: b.Name}
		switch row, err := store.GetBlueprintByKey(ctx, r.o.DB, groupID, key); {
		case errors.Is(err, store.ErrNotFound):
		case err != nil:
			return nil, err
		default:
			fb.ID = row.ID
		}
		if b.VersionID != nil && fb.ID != 0 {
			v, err := store.GetVersionByID(ctx, r.o.DB, groupID, *b.VersionID)
			if err != nil {
				return nil, err
			}
			fb.Version = v.Version
		}
		g := b.Graph
		return newSubGraph(fb, &g)
	}
}
