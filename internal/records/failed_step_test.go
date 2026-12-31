package records

import (
	"reflect"
	"testing"
)

type failedView struct {
	Blueprint, Node string
}

func failedStepOf(steps ...Step) (failedView, bool) {
	bp, st, ok := FailedStep(Trace{V: TraceVersion, Task: "t1", Main: Frame{Blueprint: mainBP, Steps: steps}})
	if !ok {
		return failedView{}, false
	}
	return failedView{bp.Key, st.NodeID}, true
}

func assertFailedStep(t *testing.T, got failedView, ok bool, want failedView, wantOK bool) {
	t.Helper()
	if got != want || ok != wantOK {
		t.Fatalf("FailedStep = %+v, %v; want %+v, %v", got, ok, want, wantOK)
	}
}

// The branches BuildSummary's tests do not reach: nothing failed; a plain main blueprint failure; a call
// node that failed before entering its sub blueprint (no frame); an aborted call whose frame has no failed
// step, which leaves the call step itself; a failed status without an error, which is not a failure.
func TestFailedStepNamesNothingWhenNoStepFailed(t *testing.T) {
	got, ok := failedStepOf(startStep(), step("m1"), callStep("c1", CallReturned, &Frame{Blueprint: adBP, Steps: []Step{startStep(), step("a1")}}))

	assertFailedStep(t, got, ok, failedView{}, false)
}

func TestFailedStepNamesAMainBlueprintStep(t *testing.T) {
	got, ok := failedStepOf(step("m1"), failedStep("m2", "封禁", "action", "not_enough_rights"))

	assertFailedStep(t, got, ok, failedView{"main", "m2"}, true)
}

func TestFailedStepNamesACallStepThatEnteredNoFrame(t *testing.T) {
	call := Step{NodeID: "c1", Kind: "call_blueprint", Status: StatusFailed, Error: &StepError{Category: "input", Reason: "nil_input"}}

	got, ok := failedStepOf(step("m1"), call)

	assertFailedStep(t, got, ok, failedView{"main", "c1"}, true)
}

func TestFailedStepNamesTheAbortedCallStepWhenNothingInsideFailed(t *testing.T) {
	call := Step{NodeID: "c1", Kind: "call_blueprint", Status: StatusFailed, Error: &StepError{Category: "timeout", Reason: "task_timeout"},
		Call: &Call{End: CallAborted, Frame: &Frame{Blueprint: adBP, Steps: []Step{startStep(), step("a1")}}}}

	got, ok := failedStepOf(step("m1"), call)

	assertFailedStep(t, got, ok, failedView{"main", "c1"}, true)
}

func TestFailedStepIgnoresAFailedStatusWithoutAnError(t *testing.T) {
	noErr := Step{NodeID: "m2", Kind: "ban", Status: StatusFailed}

	got, ok := failedStepOf(step("m1"), noErr)
	assertFailedStep(t, got, ok, failedView{}, false)

	got, ok = failedStepOf(noErr, failedStep("m3", "踢出", "action", "user_not_found"))
	assertFailedStep(t, got, ok, failedView{"main", "m3"}, true)
}

// listedFailure is what the temporary execution log list says about the failure.
type listedFailure struct {
	Node, Blueprint *string
	Error           *StepError
}

func strp(s string) *string { return &s }

// The log list names the failure the way the summary does (FailedStep): the step inside an aborted call, not
// the call; nothing for a failure the failed output caught; and the trace's own error when no step failed.
func TestListTracesNamesTheFailureTheWayTheSummaryDoes(t *testing.T) {
	timeout := &StepError{Category: "timeout", Reason: "task_timeout"}
	rights := &StepError{Category: "action", Reason: "not_enough_rights"}
	caught := func() Step {
		inner := &Frame{Blueprint: adBP, Steps: []Step{startStep(), failedStep("a1", "封禁", "action", "not_enough_rights")}}
		return portStep(Step{NodeID: "c1", Kind: "call_blueprint", Status: StatusOK, Call: &Call{End: CallFailed, Frame: inner}}, "failed")
	}
	cases := []struct {
		name    string
		outcome string
		err     *StepError
		steps   []Step
		want    listedFailure
	}{
		{"aborted inside a call", OutcomeAborted, nil, []Step{step("m1"), {NodeID: "c1", Kind: "call_blueprint", Status: StatusFailed, Error: timeout,
			Call: &Call{End: CallAborted, Frame: &Frame{Blueprint: adBP, Steps: []Step{startStep(), failedStep("a2", "封禁", "timeout", "task_timeout")}}}}},
			listedFailure{strp("a2"), strp("k3f9a2"), timeout}},
		{"uncaught in a call", OutcomeFailed, nil, []Step{step("m1"), caught()},
			listedFailure{strp("a1"), strp("k3f9a2"), rights}},
		{"caught, execution ok", OutcomeOK, nil, []Step{caught(), step("m2")}, listedFailure{}},
		{"caught, then the trace's own error", OutcomeAborted, timeout, []Step{caught(), step("m2")}, listedFailure{nil, nil, timeout}},
		{"a step's error wins over the trace's", OutcomeFailed, timeout, []Step{failedStep("m1", "封禁", "action", "not_enough_rights")},
			listedFailure{strp("m1"), strp("main"), rights}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newTraceService(t)
			tr := Trace{V: TraceVersion, Task: traceTask, GroupID: 3, Event: "message", Outcome: c.outcome, Error: c.err,
				Main: Frame{Blueprint: mainBP, Steps: c.steps}}
			if err := s.WriteTrace(t.Context(), tr, KeptForFailed); err != nil {
				t.Fatalf("WriteTrace: %v", err)
			}

			list, total, err := s.ListTraces(t.Context(), mainBP.ID, "", 0, 50)

			if err != nil || total != 1 || len(list) != 1 {
				t.Fatalf("ListTraces = %d items, total %d, err %v; want 1", len(list), total, err)
			}
			got := listedFailure{list[0].FailedNode, list[0].FailedBlueprint, list[0].Error}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("listed failure = node %v blueprint %v error %+v; want node %v blueprint %v error %+v",
					deref(got.Node), deref(got.Blueprint), got.Error, deref(c.want.Node), deref(c.want.Blueprint), c.want.Error)
			}
		})
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}
