package records

import (
	"reflect"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/material"
)

func failedStep(node, name, category, reason string) Step {
	return Step{NodeID: node, Kind: "ban", Name: name, Status: StatusFailed, Error: &StepError{Category: category, Reason: reason}}
}

func portStep(s Step, port string) Step {
	s.Port = &port
	return s
}

func startStep() Step {
	return portStep(Step{NodeID: "st", Kind: "start", Status: StatusOK}, "out")
}

// summaryOf builds the summary of a trace with no event in its snapshot, so only Failed can differ.
func summaryOf(outcome string, steps ...Step) Summary {
	return BuildSummary(Trace{V: TraceVersion, Task: "t1", Outcome: outcome, Main: Frame{Blueprint: mainBP, Steps: steps}}, material.Chat{})
}

func assertFailed(t *testing.T, got Summary, want *FailedSummary) {
	t.Helper()
	if !reflect.DeepEqual(got, Summary{Answers: []AnswerSummary{}, Failed: want}) {
		t.Fatalf("summary = %+v (failed %+v), want failed %+v", got, got.Failed, want)
	}
}

// impl-notes「US2 裁定」: an abort inside a sub blueprint fails its call node as well, which Walk visits
// first; the summary names the step inside that went wrong.
func TestBuildSummaryNamesTheInnermostStepOfAnAbortedCall(t *testing.T) {
	inner := &Frame{Blueprint: adBP, Steps: []Step{
		startStep(),
		step("a1"),
		failedStep("a2", "封禁", "service_bot_changed", "bot_replaced"),
	}}
	call := Step{NodeID: "c1", Kind: "call_blueprint", Name: "调用", Status: StatusFailed,
		Error: &StepError{Category: "service_bot_changed", Reason: "bot_replaced"}, Call: &Call{End: CallAborted, Frame: inner}}

	got := summaryOf(OutcomeAborted, step("m1"), call)

	assertFailed(t, got, &FailedSummary{Blueprint: "k3f9a2", Node: "封禁", Category: "service_bot_changed", Reason: "bot_replaced"})
}

// A sub blueprint failure whose call node has no failed edge fails the execution; the failed step is
// the one inside the sub blueprint, the call step itself only took its failed output.
func TestBuildSummaryNamesTheSubBlueprintStepOfAnUncaughtFailure(t *testing.T) {
	inner := &Frame{Blueprint: adBP, Steps: []Step{startStep(), failedStep("a1", "封禁", "action", "not_enough_rights")}}
	call := portStep(Step{NodeID: "c1", Kind: "call_blueprint", Name: "调用", Status: StatusOK, Call: &Call{End: CallFailed, Frame: inner}}, "failed")

	got := summaryOf(OutcomeFailed, step("m1"), call)

	assertFailed(t, got, &FailedSummary{Blueprint: "k3f9a2", Node: "封禁", Category: "action", Reason: "not_enough_rights"})
}

// A failure the call node's failed output caught leaves the execution ok: the summary names no failed
// node, and a later failure in the main blueprint is the one named.
func TestBuildSummaryLeavesOutAFailureTheFailedOutputCaught(t *testing.T) {
	caught := func() Step {
		inner := &Frame{Blueprint: adBP, Steps: []Step{startStep(), failedStep("a1", "封禁", "action", "not_enough_rights")}}
		return portStep(Step{NodeID: "c1", Kind: "call_blueprint", Name: "调用", Status: StatusOK, Call: &Call{End: CallFailed, Frame: inner}}, "failed")
	}
	t.Run("execution ok", func(t *testing.T) {
		got := summaryOf(OutcomeOK, caught(), step("m2"))

		assertFailed(t, got, nil)
	})
	t.Run("a main blueprint node fails afterwards", func(t *testing.T) {
		got := summaryOf(OutcomeFailed, caught(), failedStep("m2", "踢出", "action", "user_not_found"))

		assertFailed(t, got, &FailedSummary{Blueprint: "main", Node: "踢出", Category: "action", Reason: "user_not_found"})
	})
}
