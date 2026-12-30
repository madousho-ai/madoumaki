//go:build integration

package data_test

import (
	"net/http"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/testutil"
)

type retentionView struct {
	Effective struct {
		Records *int `json:"records"`
		Days    *int `json:"days"`
	} `json:"effective"`
	Cap struct {
		Records *int `json:"records"`
	} `json:"cap"`
	CapCustom bool `json:"cap_custom"`
	Own       struct {
		Records *int `json:"records"`
		Days    *int `json:"days"`
	} `json:"own"`
	Capped struct {
		Records bool `json:"records"`
		Days    bool `json:"days"`
	} `json:"capped"`
}

func intp(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

// DATA-5: the owner's retention may not be wider than Root's exception; Root narrowing it later caps
// the owner's value without changing it; admins cannot set it.
func TestDATA5_RetentionLayers(t *testing.T) {
	t.Parallel()
	e := start(t, testutil.AppOptions{}, testutil.GroupOptions{Admins: []int64{11}})
	root := e.Root(t)
	capPath := "/api/root/groups/" + id(e.G.ID) + "/retention-cap"
	own := testutil.GroupPath(e.G.ID, "retention")

	root.Put(t, capPath, map[string]any{"records": 500, "days": 30}).MustStatus(t, http.StatusOK)
	r := e.Owner.Put(t, own, map[string]any{"records": 1000, "days": nil}).MustReason(t, http.StatusUnprocessableEntity, "invalid_input")
	var problem struct {
		Errors []struct {
			Location string `json:"location"`
			Message  string `json:"message"`
		} `json:"errors"`
	}
	r.JSON(t, &problem)
	if len(problem.Errors) != 1 || problem.Errors[0].Location != "body.records" || problem.Errors[0].Message != "out_of_range" {
		t.Errorf("422 errors = %+v, want one body.records out_of_range", problem.Errors)
	}

	var v retentionView
	e.Owner.Put(t, own, map[string]any{"records": 200, "days": nil}).MustStatus(t, http.StatusOK).JSON(t, &v)
	if intp(v.Effective.Records) != 200 || intp(v.Effective.Days) != 30 || intp(v.Own.Records) != 200 || v.Capped.Records {
		t.Errorf("after owner set 200: %+v, want effective 200/30, own 200, not capped", v)
	}

	root.Put(t, capPath, map[string]any{"records": 100, "days": 30}).MustStatus(t, http.StatusOK)
	e.Owner.Get(t, own).MustStatus(t, http.StatusOK).JSON(t, &v)
	if intp(v.Effective.Records) != 100 || intp(v.Own.Records) != 200 || !v.Capped.Records || intp(v.Cap.Records) != 100 || !v.CapCustom {
		t.Errorf("after Root narrowed to 100: %+v, want effective 100, own 200, capped, cap 100 custom", v)
	}

	e.Login(t, 11).Put(t, own, map[string]any{"records": 50, "days": nil}).MustStatus(t, http.StatusForbidden)
	e.Owner.Get(t, own).MustStatus(t, http.StatusOK).JSON(t, &v)
	if intp(v.Own.Records) != 200 {
		t.Errorf("own records after the admin's refused PUT = %v, want 200", intp(v.Own.Records))
	}
}
