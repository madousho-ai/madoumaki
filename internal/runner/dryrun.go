package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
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
	// Set is the resolved workspace; only its main blueprint is walked for now.
	Set blueprint.Set
	// MainID is the main blueprint's row ID, 0 when the group never committed.
	MainID   int64
	Snapshot material.Snapshot
	Seed     enrich.Seed
	RunAt    int64
}

// DryRun walks the workspace's main blueprint. Workspace graphs carry no
// version, so the frame's version is 0 and the trace's commit is the
// workspace's base (nil when there is none).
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
	main := in.Set.Blueprints[blueprint.MainKey]
	g := main.Graph
	tr.Main.Blueprint = records.FrameBlueprint{ID: in.MainID, Key: blueprint.MainKey, Name: main.Name}

	s := newExecState(r, taskID, in.Group, &tr, log)
	s.loadSub = workspaceSubs(in.Set)
	s.botID, s.dry = in.BotID, true
	if in.RunAt != 0 {
		s.runAt = in.RunAt
	}
	r.prepareTask(ctx, s, in.Group, in.BotID, log)
	s.session.Seed(in.Seed)
	s.session.ReadOnly()
	r.runMain(ctx, s, &g, log)
	tr.DurationMS = r.now().Sub(tr.StartedAt).Milliseconds()
	return tr
}

func dryStep(tr *records.Trace, node *blueprint.GraphNode, step *records.Step) {
	switch node.Kind {
	case nodes.KindRecordSink:
		rec := &records.StepRecord{WouldRecord: true, Labels: slices.Clone(tr.Labels), ImageStorage: records.ImageStorageMetadata}
		if rec.Labels == nil {
			rec.Labels = []string{}
		}
		if is := tr.ImageStore; is != nil {
			rec.ImageStorage, rec.Downgraded = is.Actual, is.Downgraded
		}
		step.Record = rec
	}
}

// workspaceSubs reads sub blueprints from the workspace. Their frames carry ID 0 and version 0: an uncommitted
// sub blueprint has neither, and a dry run writes nothing that would need them.
func workspaceSubs(set blueprint.Set) subLoader {
	return func(_ context.Context, key string) (*subGraph, error) {
		b, ok := set.Blueprints[key]
		if !ok || key == blueprint.MainKey {
			return nil, fmt.Errorf("sub blueprint %q is not in the workspace", key)
		}
		g := b.Graph
		return newSubGraph(records.FrameBlueprint{Key: key, Name: b.Name}, &g)
	}
}
