package ops

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/madousho-ai/madoumaki/internal/authz"
	"github.com/madousho-ai/madoumaki/internal/blueprint"
)

type ReportBlueprintPresenceInput struct {
	GroupID int64 `path:"group_id"`
	Body    struct {
		Tab   string   `json:"tab" pattern:"^[A-Za-z0-9_-]{1,32}$" doc:"Random ID of the browser tab, one per page load"`
		Open  *string  `json:"open" nullable:"true" pattern:"^[A-Za-z0-9_-]{1,16}$" doc:"Key of the blueprint the tab shows; null when none"`
		Dirty []string `json:"dirty" maxItems:"1001" doc:"Keys of the blueprints with uncommitted changes in this tab"`
	}
}

type BlueprintEditor struct {
	User  RootRef   `json:"user"`
	Tab   string    `json:"tab"`
	Open  *string   `json:"open" nullable:"true"`
	Dirty []string  `json:"dirty"`
	At    time.Time `json:"at" doc:"When the tab last reported"`
}

type BlueprintPresence struct {
	Editors []BlueprintEditor   `json:"editors" doc:"The other tabs that reported in the last 60 seconds, this tab left out; empty when Valkey is unavailable"`
	Head    *BlueprintCommitRef `json:"head" required:"false" doc:"null until the group's first commit"`
}

type BlueprintPresenceOutput struct{ Body BlueprintPresence }

func RegisterBlueprintPresence(api huma.API, svc *blueprint.Service, st blueprint.EditorStore) {
	huma.Register(api, Action(huma.Operation{
		OperationID: "reportBlueprintPresence", Method: http.MethodPut, Path: "/api/groups/{group_id}/blueprint-presence",
		Summary: "Report which blueprints this tab has open and unsaved, and see the other editors and the head",
		Tags:    []string{"blueprints"},
		Errors:  []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, authz.ActionGroupBlueprintsManage),
		func(ctx context.Context, in *ReportBlueprintPresenceInput) (*BlueprintPresenceOutput, error) {
			open := ""
			if in.Body.Open != nil {
				open = *in.Body.Open
			}
			for _, k := range in.Body.Dirty {
				if !blueprintKey(k) {
					return nil, invalidInput("body.dirty", "invalid_chars")
				}
			}
			v, err := svc.ReportPresence(ctx, st, grantedGroupID(ctx, in.GroupID), callerID(ctx), in.Body.Tab, open, in.Body.Dirty)
			if err != nil {
				return nil, mapErr(err)
			}
			out := &BlueprintPresenceOutput{Body: BlueprintPresence{Editors: []BlueprintEditor{}, Head: commitRef(v.Head)}}
			for _, e := range v.Editors {
				dirty := e.Dirty
				if dirty == nil {
					dirty = []string{}
				}
				out.Body.Editors = append(out.Body.Editors, BlueprintEditor{User: actorRef(e.User), Tab: e.Tab, Open: folderPtr(e.Open), Dirty: dirty, At: e.At.UTC()})
			}
			return out, nil
		})
}

func blueprintKey(k string) bool {
	if k == "" || len(k) > 16 {
		return false
	}
	for _, r := range k {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}
