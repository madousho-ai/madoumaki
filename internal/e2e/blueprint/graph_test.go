//go:build integration

package blueprint_test

import (
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

type problem struct {
	Location string `json:"location"`
	Code     string `json:"code"`
	From     *int   `json:"from"`
	To       *int   `json:"to"`
	Param    string `json:"param"`
}

type blueprintIssues struct {
	Errors   []problem `json:"errors"`
	Warnings []problem `json:"warnings"`
}

type checkResult struct {
	Blueprints map[string]blueprintIssues `json:"blueprints"`
}

// graphInvalid is a rejected commit's 422 body: the check's issues by blueprint key.
type graphInvalid struct {
	Issues map[string]blueprintIssues `json:"issues"`
}

// BP-10 坏图提交不进去：环、必填输入没填、引用不存在的 LLM上游各自定位到节点，没接上的节点只是提示；
// head 不变。
func TestBP10_InvalidGraphRejected(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	first := bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, bp.Record())).Commit

	g := bp.Main(
		bp.On(bp.Message,
			bp.Condition(`evt.message.text == "x"`).Ref("c1"),
			bp.AddLabels("a").Ref("l1"),
			bp.Decision(bp.Platform(999999, f.Preset), bp.YesNo("money", "钱")).Ref("d9"),
			bp.Delete().Ref("m1").Input("message", ""),
			bp.Join("c1"),
		),
		bp.Loose(bp.AddLabels("b").Ref("l9")),
	)

	_, err := bp.TryCommit(t.Context(), f, bp.Set{Group: f.Group.ID, By: ownerID, Main: g})
	var oe *blueprint.OpError
	if !errors.As(err, &oe) || oe.Reason != blueprint.ReasonGraphInvalid || oe.Issues == nil {
		t.Fatalf("commit error %v, want an OpError %s with issues", err, blueprint.ReasonGraphInvalid)
	}
	res := oe.Issues.Blueprints[blueprint.MainKey]
	got := map[string][]string{}
	for _, e := range res.Errors {
		got[e.Code] = append(got[e.Code], e.Field)
	}
	want := map[string][]string{
		blueprint.CodeCycle:               {"nodes/c1", "nodes/l1", "nodes/d9", "nodes/m1"},
		"required":                        {"nodes/m1/inputs/message"},
		blueprint.CodeLLMUpstreamNotFound: {"nodes/d9/config/llm_upstream"},
	}
	for code, locs := range want {
		if !slices.Equal(got[code], locs) {
			t.Errorf("errors with code %s at %v, want %v (all errors %+v)", code, got[code], locs, res.Errors)
		}
	}
	if len(got) != len(want) {
		t.Errorf("error codes %v, want exactly %v", got, want)
	}
	var warned []string
	for _, w := range res.Warnings {
		if w.Code == blueprint.CodeUnreachable {
			warned = append(warned, w.Location)
		}
	}
	if !slices.Equal(warned, []string{"nodes/l9"}) {
		t.Errorf("unreachable warnings at %v, want [nodes/l9] (all warnings %+v)", warned, res.Warnings)
	}
	if h := f.list(t).Head; h == nil || h.ID != first {
		t.Fatalf("head %+v after the rejected commit, want %d", h, first)
	}
}

// BP-11 检查接口和提交接口对同一个表达式错误给出同样的定位（522e0ff：huma 曾清掉 from/to/param）。
func TestBP11_CheckAndCommitAgree(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	g := bp.Chain(bp.Message, f.money().Ref("d1"), bp.Condition("d1.mony.prob >= 0.5").Ref("c1"), bp.Record())

	chk := f.Owner.Post(t, f.path("blueprint-check"), bp.Body(nil).WithMain(g)).MustStatus(t, http.StatusOK)
	var cr checkResult
	chk.JSON(t, &cr)
	ces := cr.Blueprints["main"].Errors
	if len(ces) != 1 {
		t.Fatalf("check errors %+v, want exactly 1", ces)
	}
	ce := ces[0]
	if ce.Location != "nodes/c1/config/expr" || ce.Code != "expr_unknown_field" || ce.From == nil || *ce.From != 3 || ce.To == nil || *ce.To != 7 || ce.Param != "mony" {
		t.Fatalf("check error %+v (from %v to %v), want nodes/c1/config/expr expr_unknown_field 3-7 param mony", ce, deref(ce.From), deref(ce.To))
	}

	body := bp.Body(nil).WithMain(g).WithMessage("坏表达式")
	var rejected graphInvalid
	f.Owner.Post(t, f.path("blueprint-commits"), body).MustReason(t, http.StatusUnprocessableEntity, blueprint.ReasonGraphInvalid).JSON(t, &rejected)
	ses := rejected.Issues["main"].Errors
	if len(ses) != 1 {
		t.Fatalf("commit errors %+v, want exactly 1", ses)
	}
	se := ses[0]
	if se.Location != ce.Location || se.Code != ce.Code || se.From == nil || *se.From != 3 || se.To == nil || *se.To != 7 || se.Param != "mony" {
		t.Fatalf("commit error %+v (from %v to %v), want the check's %+v", se, deref(se.From), deref(se.To), ce)
	}
	if h := f.list(t).Head; h != nil {
		t.Fatalf("head %+v after the rejected first commit, want none", h)
	}
}
