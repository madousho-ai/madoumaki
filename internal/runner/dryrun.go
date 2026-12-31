package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
	Group     *store.Group
	BotID     int64
	Blueprint *store.Blueprint
	Graph     *blueprint.Graph
	Pending   []string
	Snapshot  material.Snapshot
	Seed      enrich.Seed
	RunAt     int64
}

// DryRun walks in.Graph as the main blueprint. Pending is ignored; the workspace-based dry run is T036.
func (r *Runner) DryRun(ctx context.Context, in DryRunInput) records.Trace {
	var b [8]byte
	_, _ = rand.Read(b[:])
	taskID := "dry-" + hex.EncodeToString(b[:])
	log := r.o.Log.With("task_id", taskID, "group_id", in.Group.ID)
	tr := r.newTrace(taskID, records.TriggerDryRun, in.Group.ID, &intake.Staged{Snapshot: in.Snapshot})
	tr.DryRun = true
	tr.Main.Blueprint = records.FrameBlueprint{ID: in.Blueprint.ID, Key: in.Blueprint.Key}

	s := newExecState(r, taskID, in.Group, &tr)
	s.botID, s.dry = in.BotID, true
	if in.RunAt != 0 {
		s.runAt = in.RunAt
	}
	r.prepareTask(ctx, s, in.Group, in.BotID, log)
	s.session.Seed(in.Seed)
	s.session.ReadOnly()
	r.runMain(ctx, s, in.Graph, log)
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
