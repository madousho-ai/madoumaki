package ops

import (
	"context"
	"net/http"
	"reflect"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"github.com/madousho-ai/madoumaki/internal/authz"
	"github.com/madousho-ai/madoumaki/internal/blueprint"
)

type CommitBlueprintsInput struct {
	GroupID int64 `path:"group_id"`
	Body    struct {
		WorkspaceBody

		Message string `json:"message" doc:"Commit message, at most 200 runes; may be empty"`
	}
}

type BlueprintCommitResult struct {
	Commit    *BlueprintCommitRef             `json:"commit" required:"false" doc:"The new commit; null when the workspace equals the head and nothing was committed"`
	TurnedOff map[string][]BlueprintTurnedOff `json:"turned_off" doc:"Switches turned off because the group is not granted them, by blueprint key"`
	Issues    map[string]BlueprintIssues      `json:"issues" doc:"Warnings of each checked blueprint, by key; there are no errors"`
}

type BlueprintCommitResultOutput struct {
	Status int
	Body   BlueprintCommitResult
}

type BlueprintCommitPathInput struct {
	GroupID  int64 `path:"group_id"`
	CommitID int64 `path:"commit_id"`
}

type CommittedBlueprint struct {
	ID      int64           `json:"id"`
	Key     string          `json:"key"`
	IsMain  bool            `json:"is_main"`
	Name    string          `json:"name"`
	Folder  *string         `json:"folder" nullable:"true"`
	Graph   blueprint.Graph `json:"graph"`
	Version int             `json:"version"`
}

type BlueprintCommitDetail struct {
	Commit     BlueprintCommitRef    `json:"commit"`
	Folders    []BlueprintFolderItem `json:"folders"`
	Blueprints []CommittedBlueprint  `json:"blueprints"`
}

type BlueprintCommitDetailOutput struct{ Body BlueprintCommitDetail }

func RegisterBlueprintCommits(api huma.API, svc *blueprint.Service) {
	errs := []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusServiceUnavailable}
	const base = "/api/groups/{group_id}/blueprint-commits"

	commit := Action(huma.Operation{
		OperationID: "commitBlueprints", Method: http.MethodPost, Path: base,
		Summary: "Commit a workspace", Tags: []string{"blueprints"}, DefaultStatus: http.StatusCreated,
		Errors:       append(slices.Clone(errs), http.StatusConflict, http.StatusGone, http.StatusRequestEntityTooLarge),
		MaxBodyBytes: workspaceMaxBody,
	}, authz.ActionGroupBlueprintsManage)
	huma.Register(api, commit,
		func(ctx context.Context, in *CommitBlueprintsInput) (*BlueprintCommitResultOutput, error) {
			r, err := svc.Commit(ctx, grantedGroupID(ctx, in.GroupID), callerID(ctx), in.Body.toBlueprint(), in.Body.Message)
			if err != nil {
				return nil, mapErr(err)
			}
			out := &BlueprintCommitResultOutput{Status: http.StatusCreated, Body: BlueprintCommitResult{
				Commit: commitRef(r.Commit), TurnedOff: turnedOff(r.TurnedOff), Issues: issues(r.Result),
			}}
			if r.Commit == nil {
				out.Status = http.StatusOK
			}
			return out, nil
		})
	created := api.OpenAPI().Paths[base].Post
	created.Responses["200"] = &huma.Response{Description: "Nothing changed; no commit was written", Content: created.Responses["201"].Content}
	documentGraphInvalid(api, created)

	huma.Register(api, Action(huma.Operation{
		OperationID: "getBlueprintCommit", Method: http.MethodGet, Path: base + "/{commit_id}",
		Summary: "Get the whole blueprint set of a commit", Tags: []string{"blueprints"}, Errors: errs,
	}, authz.ActionGroupBlueprintsView),
		func(ctx context.Context, in *BlueprintCommitPathInput) (*BlueprintCommitDetailOutput, error) {
			v, err := svc.GetCommit(ctx, grantedGroupID(ctx, in.GroupID), in.CommitID)
			if err != nil {
				return nil, mapErr(err)
			}
			out := BlueprintCommitDetail{Commit: *commitRef(&v.Commit), Folders: folderItems(v.Folders), Blueprints: make([]CommittedBlueprint, len(v.Blueprints))}
			for i, b := range v.Blueprints {
				out.Blueprints[i] = CommittedBlueprint{ID: b.ID, Key: b.Key, IsMain: b.IsMain, Name: b.Name, Folder: folderPtr(b.Folder), Graph: b.Graph, Version: b.Version}
			}
			return &BlueprintCommitDetailOutput{Body: out}, nil
		})
}

// documentGraphInvalid runs after huma.Register: huma always documents 422
// with the plain error schema, which lacks the issues of graph_invalid. huma
// also documents only the default status, so commitBlueprints adds its 200 the
// same way.
func documentGraphInvalid(api huma.API, o *huma.Operation) {
	schema := api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[GraphInvalidError](), true, "GraphInvalidError")
	if r := o.Responses["422"]; r != nil {
		for _, mt := range r.Content {
			mt.Schema = schema
		}
	}
}
