package records

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/madousho-ai/madoumaki/internal/store"
)

type TraceSummary struct {
	ID         string    `json:"id"`
	Task       string    `json:"task"`
	StartedAt  time.Time `json:"started_at"`
	Outcome    string    `json:"outcome"`
	KeptFor    string    `json:"kept_for"`
	Event      string    `json:"event"`
	Edited     bool      `json:"edited"`
	Recorded   bool      `json:"recorded"`
	FailedNode *string   `json:"failed_node"`
	// Key of the blueprint FailedNode is in; a main blueprint's log can fail inside a sub-blueprint.
	FailedBlueprint *string    `json:"failed_blueprint"`
	Error           *StepError `json:"error"`
	QueuedMS        *int64     `json:"queued_ms,omitempty"`
}

func (s *Service) WriteTrace(ctx context.Context, t Trace, keptFor string) error {
	return s.putTrace(ctx, t, t.Main.Blueprint.ID, t.Task, keptFor)
}

// WriteSubTrace files t under a sub-blueprint; t holds only what that blueprint may see.
func (s *Service) WriteSubTrace(ctx context.Context, t Trace, blueprintID int64, keptFor string) error {
	return s.putTrace(ctx, t, blueprintID, SubTraceID(t.Task, blueprintID), keptFor)
}

func (s *Service) putTrace(ctx context.Context, t Trace, blueprintID int64, traceID, keptFor string) error {
	t.KeptFor = keptFor
	if t.Labels == nil {
		t.Labels = []string{}
	}
	b, err := json.Marshal(t)
	if err != nil {
		return fmt.Errorf("trace: %w", err)
	}
	if err := s.o.KV.PutTrace(ctx, blueprintID, traceID, b, s.o.Clock(), s.o.TraceTTL, s.o.TraceCap, keptFor == KeptForFailed); err != nil {
		return err
	}
	refs := imageRefs(t)
	if len(refs) == 0 || s.o.DB == nil {
		return nil
	}
	exp := s.o.Clock().UTC().Add(traceImageTTL)
	for i := range refs {
		refs[i].ExpiresAt = &exp
	}
	if err := store.InsertImageRefs(ctx, s.o.DB, refs); err != nil {
		s.o.Log.ErrorContext(ctx, "records write trace image refs failed", "group_id", t.GroupID, "blueprint_id", blueprintID, "err", err)
	}
	return nil
}

const traceImageTTL = 24 * time.Hour

func (s *Service) ListTraces(ctx context.Context, blueprintID int64, event string, offset, limit int) ([]TraceSummary, int, error) {
	raws, err := s.o.KV.RecentTraces(ctx, blueprintID, s.o.TraceCap)
	if err != nil {
		return nil, 0, err
	}
	out := make([]TraceSummary, 0, len(raws))
	for _, r := range raws {
		t, err := DecodeTrace(r.Body)
		if err != nil {
			s.o.Log.WarnContext(ctx, "trace decode failed", "blueprint_id", blueprintID, "err", err)
			continue
		}
		if event != "" && t.Event != event {
			continue
		}
		ts := TraceSummary{ID: r.ID, Task: t.Task, StartedAt: t.StartedAt, Outcome: t.Outcome, KeptFor: t.KeptFor, Event: t.Event, Edited: t.Edited, Recorded: len(t.Recorded) > 0, QueuedMS: t.QueuedMS}
		Walk(t, func(bp FrameBlueprint, st Step) {
			if st.Status == StatusFailed && ts.FailedNode == nil {
				id, key := st.NodeID, bp.Key
				ts.FailedNode, ts.FailedBlueprint, ts.Error = &id, &key, st.Error
			}
		})
		if ts.Error == nil && t.Error != nil {
			ts.Error = t.Error
		}
		out = append(out, ts)
	}
	total := len(out)
	if offset >= total {
		return []TraceSummary{}, total, nil
	}
	return out[offset:min(total, offset+limit)], total, nil
}

func (s *Service) FailedTraceCounts(ctx context.Context, blueprintIDs []int64) (map[int64]int, error) {
	return s.o.KV.FailedTraceCounts(ctx, blueprintIDs, s.o.Clock(), s.o.TraceTTL)
}

func (s *Service) ClearTraces(ctx context.Context, blueprintID int64) error {
	return s.o.KV.ClearTraces(ctx, blueprintID)
}

func (s *Service) GetTrace(ctx context.Context, blueprintID int64, traceID string) (*Trace, error) {
	b, ok, err := s.o.KV.TraceInSet(ctx, blueprintID, traceID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, store.ErrNotFound
	}
	t, err := DecodeTrace(b)
	if err != nil {
		return nil, fmt.Errorf("trace %s: %w", traceID, err)
	}
	return &t, nil
}

func DecodeTrace(b []byte) (Trace, error) {
	var t Trace
	if err := json.Unmarshal(b, &t); err != nil {
		return Trace{}, err
	}
	if t.V != TraceVersion {
		return Trace{}, fmt.Errorf("trace version %d not supported", t.V)
	}
	if t.Labels == nil {
		t.Labels = []string{}
	}
	return t, nil
}
