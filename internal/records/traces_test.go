package records

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/store"
)

const traceTask = "9f86d081884c7d659a2feaa0c55ad015"

var traceAt = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func newTraceService(t *testing.T) *Service {
	t.Helper()
	mr := miniredis.RunT(t)
	c := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { c.Close() })
	return New(Options{KV: kv.NewStore(c), Clock: func() time.Time { return traceAt }})
}

// The main blueprint's log holds the whole path; the sub-blueprint's log holds only its own frame,
// so the two bodies differ and a shared body would show up as the wrong frame.
func writeMainAndSubTraces(t *testing.T, s *Service) {
	t.Helper()
	main := Trace{V: TraceVersion, Task: traceTask, GroupID: 3, Event: "message", Outcome: OutcomeFailed, Main: Frame{Blueprint: mainBP, Steps: []Step{
		callStep("c1", CallFailed, &Frame{Blueprint: adBP, Steps: []Step{step("a1")}}),
	}}}
	sub := Trace{V: TraceVersion, Task: traceTask, GroupID: 3, Event: "message", Outcome: OutcomeOK, Main: Frame{Blueprint: adBP, Steps: []Step{step("a1")}}}
	if err := s.WriteTrace(t.Context(), main, KeptForFailed); err != nil {
		t.Fatalf("WriteTrace: %v", err)
	}
	if err := s.WriteSubTrace(t.Context(), sub, adBP.ID, KeptForFailed); err != nil {
		t.Fatalf("WriteSubTrace: %v", err)
	}
}

func traceIDs(t *testing.T, s *Service, blueprintID int64) []string {
	t.Helper()
	list, total, err := s.ListTraces(t.Context(), blueprintID, "", 0, 50)
	if err != nil {
		t.Fatalf("ListTraces(%d): %v", blueprintID, err)
	}
	ids := make([]string, len(list))
	for i, ts := range list {
		ids[i] = ts.ID
	}
	if total != len(ids) {
		t.Fatalf("ListTraces(%d) total %d, listed %d", blueprintID, total, len(ids))
	}
	return ids
}

func TestListTracesNamesTheMainLogByTaskAndTheSubLogByTaskDashBlueprint(t *testing.T) {
	s := newTraceService(t)
	writeMainAndSubTraces(t, s)
	if got, want := traceIDs(t, s, mainBP.ID), []string{traceTask}; !slices.Equal(got, want) {
		t.Errorf("main blueprint trace IDs = %v, want %v", got, want)
	}
	if got, want := traceIDs(t, s, adBP.ID), []string{traceTask + "-9"}; !slices.Equal(got, want) {
		t.Errorf("sub blueprint trace IDs = %v, want %v", got, want)
	}
}

func TestMainAndSubLogsKeepTheirOwnBodies(t *testing.T) {
	s := newTraceService(t)
	writeMainAndSubTraces(t, s)

	m, err := s.GetTrace(t.Context(), mainBP.ID, traceTask)
	if err != nil {
		t.Fatalf("GetTrace main: %v", err)
	}
	if m.Main.Blueprint != mainBP || m.Outcome != OutcomeFailed || len(m.Main.Steps) != 1 || m.Main.Steps[0].NodeID != "c1" {
		t.Errorf("main log body = %+v, want the main frame with step c1 and outcome failed", m.Main)
	}
	sub, err := s.GetTrace(t.Context(), adBP.ID, traceTask+"-9")
	if err != nil {
		t.Fatalf("GetTrace sub: %v", err)
	}
	if sub.Main.Blueprint != adBP || sub.Outcome != OutcomeOK || len(sub.Main.Steps) != 1 || sub.Main.Steps[0].NodeID != "a1" {
		t.Errorf("sub log body = %+v, want the 广告检测 frame with step a1 and outcome ended", sub.Main)
	}
}

func TestGetTraceDoesNotFindAnotherBlueprintsLog(t *testing.T) {
	s := newTraceService(t)
	writeMainAndSubTraces(t, s)
	if _, err := s.GetTrace(t.Context(), mainBP.ID, traceTask+"-9"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetTrace(main, sub id) err = %v, want ErrNotFound", err)
	}
	if _, err := s.GetTrace(t.Context(), adBP.ID, traceTask); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetTrace(sub, main id) err = %v, want ErrNotFound", err)
	}
}

// R18 / F9 / E16: clearing a sub-blueprint's log must not delete the main blueprint's body.
func TestClearingTheSubLogKeepsTheMainLog(t *testing.T) {
	s := newTraceService(t)
	writeMainAndSubTraces(t, s)
	if err := s.ClearTraces(t.Context(), adBP.ID); err != nil {
		t.Fatalf("ClearTraces: %v", err)
	}

	m, err := s.GetTrace(t.Context(), mainBP.ID, traceTask)
	if err != nil {
		t.Fatalf("GetTrace main after clearing the sub log: %v", err)
	}
	if m.Task != traceTask || m.Main.Blueprint != mainBP {
		t.Errorf("main log after clearing = task %q blueprint %+v, want task %q blueprint %+v", m.Task, m.Main.Blueprint, traceTask, mainBP)
	}
	if got, want := traceIDs(t, s, mainBP.ID), []string{traceTask}; !slices.Equal(got, want) {
		t.Errorf("main blueprint trace IDs = %v, want %v", got, want)
	}
	if got := traceIDs(t, s, adBP.ID); len(got) != 0 {
		t.Errorf("sub blueprint trace IDs after clearing = %v, want none", got)
	}
	if _, err := s.GetTrace(t.Context(), adBP.ID, traceTask+"-9"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetTrace(sub) after clearing err = %v, want ErrNotFound", err)
	}
}

func TestClearingTheMainLogKeepsTheSubLog(t *testing.T) {
	s := newTraceService(t)
	writeMainAndSubTraces(t, s)
	if err := s.ClearTraces(t.Context(), mainBP.ID); err != nil {
		t.Fatalf("ClearTraces: %v", err)
	}
	sub, err := s.GetTrace(t.Context(), adBP.ID, traceTask+"-9")
	if err != nil {
		t.Fatalf("GetTrace sub after clearing the main log: %v", err)
	}
	if sub.Main.Blueprint != adBP {
		t.Errorf("sub log blueprint = %+v, want %+v", sub.Main.Blueprint, adBP)
	}
	if got := traceIDs(t, s, mainBP.ID); len(got) != 0 {
		t.Errorf("main blueprint trace IDs after clearing = %v, want none", got)
	}
}
