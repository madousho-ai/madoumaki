package ops

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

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

type ListBlueprintCommitsInput struct {
	PageInput

	GroupID int64 `path:"group_id"`
}

type BlueprintHistoryEntry struct {
	ID           int64                  `json:"id"`
	Kind         string                 `json:"kind" enum:"normal,merge,mine,restore,import"`
	CommittedBy  RootRef                `json:"committed_by"`
	CreatedAt    time.Time              `json:"created_at"`
	Message      string                 `json:"message"`
	Changed      []string               `json:"changed" doc:"Keys of the blueprints this commit changed against its first parent, deleted ones included"`
	RestoredFrom *int64                 `json:"restored_from" nullable:"true" doc:"The old commit a restore commit took its content from"`
	Mine         *BlueprintHistoryEntry `json:"mine,omitempty" required:"false" doc:"Only on a merge commit: the commit of the committer's own changes it merged, unless GC removed it"`
}

type BlueprintHistoryOutput struct{ Body Page[BlueprintHistoryEntry] }

type BlueprintFieldChange struct {
	Field    string          `json:"field" doc:"name, folder, kind, ref, description, pos, config/<key>, config/<list>/<item ID>, inputs/<name>"`
	Before   json.RawMessage `json:"before,omitempty" required:"false" doc:"Absent where the path did not exist"`
	After    json.RawMessage `json:"after,omitempty" required:"false" doc:"Absent where the path no longer exists"`
	Position bool            `json:"position,omitempty" doc:"The node's position"`
	Order    bool            `json:"order,omitempty" doc:"The order of a list kept by ID; the values are ID arrays"`
}

type BlueprintNodeDiff struct {
	ID     string                 `json:"id"`
	Kind   string                 `json:"kind"`
	Change string                 `json:"change" enum:"added,removed,changed"`
	Fields []BlueprintFieldChange `json:"fields"`
}

type BlueprintEdgeDiff struct {
	From   string  `json:"from"`
	Port   string  `json:"port"`
	Change string  `json:"change" enum:"added,removed,changed"`
	Before *string `json:"before" nullable:"true" doc:"Target node before; null for an added edge"`
	After  *string `json:"after" nullable:"true" doc:"Target node after; null for a removed edge"`
}

type BlueprintDiffItem struct {
	Key    string                 `json:"key"`
	Change string                 `json:"change" enum:"added,removed,changed"`
	Fields []BlueprintFieldChange `json:"fields" doc:"The blueprint's name and folder"`
	Nodes  []BlueprintNodeDiff    `json:"nodes"`
	Edges  []BlueprintEdgeDiff    `json:"edges"`
}

type BlueprintFolderDiff struct {
	Key    string  `json:"key"`
	Change string  `json:"change" enum:"added,removed,changed"`
	Before *string `json:"before" nullable:"true"`
	After  *string `json:"after" nullable:"true"`
}

type BlueprintCommitDiff struct {
	Commit     BlueprintCommitRef    `json:"commit"`
	Parent     *int64                `json:"parent" nullable:"true" doc:"First parent; null for the group's first commit"`
	ParentGone bool                  `json:"parent_gone" doc:"The first parent was removed by GC; the diff is then against an empty set"`
	Folders    []BlueprintFolderDiff `json:"folders"`
	Blueprints []BlueprintDiffItem   `json:"blueprints" doc:"Only the blueprints that differ, by key"`
}

type BlueprintCommitDiffOutput struct{ Body BlueprintCommitDiff }

type RestoreBlueprintCommitInput struct {
	GroupID  int64 `path:"group_id"`
	CommitID int64 `path:"commit_id"`
	Body     struct {
		SeenHead int64 `json:"seen_head" doc:"The head commit the user saw; another head gives 409 head_moved"`
	}
}

func historyEntry(e blueprint.HistoryEntry) BlueprintHistoryEntry {
	out := BlueprintHistoryEntry{
		ID: e.ID, Kind: e.Kind, CommittedBy: actorRef(e.CommittedBy), CreatedAt: e.CreatedAt.UTC(), Message: e.Message,
		Changed: e.Changed, RestoredFrom: e.RestoredFrom,
	}
	if out.Changed == nil {
		out.Changed = []string{}
	}
	if e.Mine != nil {
		m := historyEntry(*e.Mine)
		out.Mine = &m
	}
	return out
}

func fieldChanges(fs []blueprint.FieldChange) []BlueprintFieldChange {
	out := make([]BlueprintFieldChange, len(fs))
	for i, f := range fs {
		out[i] = BlueprintFieldChange{Field: f.Field, Before: f.Before, After: f.After, Position: f.Position, Order: f.Order}
	}
	return out
}

func strPtr(s string, present bool) *string {
	if !present {
		return nil
	}
	return &s
}

func commitDiff(d *blueprint.CommitDiff) BlueprintCommitDiff {
	out := BlueprintCommitDiff{
		Commit: *commitRef(&d.Commit), Parent: d.Parent, ParentGone: d.ParentGone,
		Folders: make([]BlueprintFolderDiff, len(d.Folders)), Blueprints: make([]BlueprintDiffItem, len(d.Blueprints)),
	}
	for i, f := range d.Folders {
		out.Folders[i] = BlueprintFolderDiff{Key: f.Key, Change: f.Change,
			Before: strPtr(f.Before, f.Change != blueprint.ChangeAdded), After: strPtr(f.After, f.Change != blueprint.ChangeRemoved)}
	}
	for i, b := range d.Blueprints {
		it := BlueprintDiffItem{Key: b.Key, Change: b.Change, Fields: fieldChanges(b.Fields),
			Nodes: make([]BlueprintNodeDiff, len(b.Nodes)), Edges: make([]BlueprintEdgeDiff, len(b.Edges))}
		for j, n := range b.Nodes {
			it.Nodes[j] = BlueprintNodeDiff{ID: n.ID, Kind: n.Kind, Change: n.Change, Fields: fieldChanges(n.Fields)}
		}
		for j, e := range b.Edges {
			it.Edges[j] = BlueprintEdgeDiff{From: e.From, Port: e.Port, Change: e.Change,
				Before: strPtr(e.Before, e.Change != blueprint.ChangeAdded), After: strPtr(e.After, e.Change != blueprint.ChangeRemoved)}
		}
		out.Blueprints[i] = it
	}
	return out
}

func commitResult(r *blueprint.CommitResult) *BlueprintCommitResultOutput {
	out := &BlueprintCommitResultOutput{Status: http.StatusCreated, Body: BlueprintCommitResult{
		Commit: commitRef(r.Commit), TurnedOff: turnedOff(r.TurnedOff), Issues: issues(r.Result),
	}}
	if r.Commit == nil {
		out.Status = http.StatusOK
	}
	return out
}

func RegisterBlueprintCommits(api huma.API, svc *blueprint.Service) {
	errs := []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusServiceUnavailable}
	const base = "/api/groups/{group_id}/blueprint-commits"

	commit := Action(huma.Operation{
		OperationID: "commitBlueprints", Method: http.MethodPost, Path: base,
		Summary: "Commit a workspace", Tags: []string{"blueprints"}, DefaultStatus: http.StatusCreated,
		Errors:       append(slices.Clone(errs), http.StatusConflict, http.StatusGone, http.StatusRequestEntityTooLarge),
		MaxBodyBytes: blueprint.WorkspaceMaxBody,
	}, authz.ActionGroupBlueprintsManage)
	huma.Register(api, commit,
		func(ctx context.Context, in *CommitBlueprintsInput) (*BlueprintCommitResultOutput, error) {
			r, err := svc.Commit(ctx, grantedGroupID(ctx, in.GroupID), callerID(ctx), in.Body.toBlueprint(), in.Body.Message)
			if err != nil {
				return nil, mapErr(err)
			}
			return commitResult(r), nil
		})
	created := api.OpenAPI().Paths[base].Post
	created.Responses["200"] = &huma.Response{Description: "Nothing changed; no commit was written", Content: created.Responses["201"].Content}
	documentGraphInvalid(api, created)
	documentConflict(api, created)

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

	huma.Register(api, Action(huma.Operation{
		OperationID: "listBlueprintCommits", Method: http.MethodGet, Path: base,
		Summary: "List the commits along the head's first-parent chain, newest first", Tags: []string{"blueprints"}, Errors: errs,
	}, authz.ActionGroupBlueprintsView),
		func(ctx context.Context, in *ListBlueprintCommitsInput) (*BlueprintHistoryOutput, error) {
			var cursor *int64
			var c int64
			if ok, err := DecodeCursor(in.Cursor, &c); err != nil {
				return nil, err
			} else if ok {
				cursor = &c
			}
			p, err := svc.History(ctx, grantedGroupID(ctx, in.GroupID), cursor, in.Limit)
			if err != nil {
				return nil, mapErr(err)
			}
			out := Page[BlueprintHistoryEntry]{Items: make([]BlueprintHistoryEntry, len(p.Items))}
			for i, e := range p.Items {
				out.Items[i] = historyEntry(e)
			}
			if p.Next != nil {
				if out.NextCursor, err = EncodeCursor(*p.Next); err != nil {
					return nil, mapErr(err)
				}
			}
			return &BlueprintHistoryOutput{Body: out}, nil
		})

	huma.Register(api, Action(huma.Operation{
		OperationID: "diffBlueprintCommit", Method: http.MethodGet, Path: base + "/{commit_id}/diff",
		Summary: "Compare a commit with its first parent", Tags: []string{"blueprints"}, Errors: errs,
	}, authz.ActionGroupBlueprintsView),
		func(ctx context.Context, in *BlueprintCommitPathInput) (*BlueprintCommitDiffOutput, error) {
			d, err := svc.Diff(ctx, grantedGroupID(ctx, in.GroupID), in.CommitID)
			if err != nil {
				return nil, mapErr(err)
			}
			return &BlueprintCommitDiffOutput{Body: commitDiff(d)}, nil
		})

	restore := Action(huma.Operation{
		OperationID: "restoreBlueprintCommit", Method: http.MethodPost, Path: base + "/{commit_id}/restore",
		Summary: "Commit the content of an old commit again", Tags: []string{"blueprints"}, DefaultStatus: http.StatusCreated,
		Errors: append(slices.Clone(errs), http.StatusConflict, http.StatusUnprocessableEntity),
	}, authz.ActionGroupBlueprintsManage)
	huma.Register(api, restore,
		func(ctx context.Context, in *RestoreBlueprintCommitInput) (*BlueprintCommitResultOutput, error) {
			r, err := svc.Restore(ctx, grantedGroupID(ctx, in.GroupID), callerID(ctx), in.CommitID, in.Body.SeenHead)
			if err != nil {
				return nil, mapErr(err)
			}
			return commitResult(r), nil
		})
	restored := api.OpenAPI().Paths[base+"/{commit_id}/restore"].Post
	restored.Responses["200"] = &huma.Response{Description: "The old content equals the head; no commit was written", Content: restored.Responses["201"].Content}
	documentGraphInvalid(api, restored)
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

type MergeConflictItem struct {
	ID        string          `json:"id" doc:"c1, c2, … in this response"`
	Kind      string          `json:"kind" enum:"value,order,deleted,edge_target,callee" doc:"value: both sides changed it; order: both reordered a list kept by ID; deleted: one side deleted the node or blueprint the other changed; edge_target: an edge to a node the other side deleted; callee: a call to a sub blueprint the other side deleted"`
	Blueprint string          `json:"blueprint,omitempty" doc:"Blueprint key; empty for a folder"`
	Folder    string          `json:"folder,omitempty" doc:"Folder key, only for a folder name"`
	Node      string          `json:"node,omitempty"`
	Port      string          `json:"port,omitempty" doc:"Execution output, only for an edge"`
	Path      string          `json:"path,omitempty" doc:"Field within the node, blueprint or folder, segments joined by dots (config.questions.ad); empty for an edge"`
	Base      json.RawMessage `json:"base" nullable:"true" doc:"null when the item is not in the base"`
	Theirs    json.RawMessage `json:"theirs" nullable:"true" doc:"The head's value; null when the head has none (deleted)"`
	Mine      json.RawMessage `json:"mine" nullable:"true" doc:"null when mine has none (deleted)"`
	By        MergeActor      `json:"by" doc:"Who made the head commit"`
}

type MergeActor struct {
	ID   int64  `json:"id" doc:"Telegram user ID"`
	Name string `json:"name" doc:"Display name; empty when unknown"`
}

type MergeHead struct {
	ID int64      `json:"id"`
	By MergeActor `json:"by"`
	At time.Time  `json:"at"`
}

type MergeRenamed struct {
	Blueprint string `json:"blueprint"`
	Kind      string `json:"kind" enum:"id,ref,name" doc:"A node ID, a node's ref name, or a new sub blueprint's name"`
	Node      string `json:"node,omitempty" doc:"The node's ID after the change"`
	From      string `json:"from"`
	To        string `json:"to"`
}

// MergeConflictError is the body of a commit's 409 conflict (contracts/commits.md §3.4).
type MergeConflictError struct {
	huma.ErrorModel

	Head      *MergeHead                 `json:"head"`
	Workspace *WorkspaceBody             `json:"workspace" doc:"The merge so far as changes on the head; my value at each conflict, the kept copy where one side deleted"`
	Conflicts []MergeConflictItem        `json:"conflicts"`
	Issues    map[string]BlueprintIssues `json:"issues" doc:"Check of the merged blueprints when it failed; empty otherwise"`
	Renamed   []MergeRenamed             `json:"renamed"`
}

func mergeConflict(e *blueprint.OpError) huma.StatusError {
	out := &MergeConflictError{Workspace: workspaceBody(e.Workspace),
		Conflicts: []MergeConflictItem{}, Issues: map[string]BlueprintIssues{}, Renamed: []MergeRenamed{}}
	if m, ok := huma.NewError(http.StatusConflict, "conflict").(*huma.ErrorModel); ok {
		out.ErrorModel = *m
	}
	if e.Issues != nil {
		out.Issues = issues(*e.Issues)
	}
	var by MergeActor
	if h := e.Merge.Head; h != nil {
		by = MergeActor{ID: h.CommittedBy.TelegramID}
		if n := h.CommittedBy.DisplayName; n != nil {
			by.Name = *n
		}
		out.Head = &MergeHead{ID: h.ID, By: by, At: h.CreatedAt.UTC()}
	}
	null := json.RawMessage("null")
	or := func(v json.RawMessage) json.RawMessage {
		if v == nil {
			return null
		}
		return v
	}
	for i, c := range e.Merge.Conflicts {
		it := MergeConflictItem{ID: "c" + strconv.Itoa(i+1), Kind: c.Kind, Blueprint: c.Path.Blueprint, Folder: c.Path.Folder, Node: c.Path.Node,
			Port: c.Path.Port, Path: strings.ReplaceAll(c.Path.Field, "/", "."), Base: or(c.Base), Theirs: or(c.Theirs), Mine: or(c.Mine), By: by}
		out.Conflicts = append(out.Conflicts, it)
	}
	for _, r := range e.Merge.Renamed {
		out.Renamed = append(out.Renamed, MergeRenamed(r))
	}
	return out
}

// documentConflict replaces the plain 409 schema: commitBlueprints' conflict carries the merge.
func documentConflict(api huma.API, o *huma.Operation) {
	schema := api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[MergeConflictError](), true, "MergeConflictError")
	if r := o.Responses["409"]; r != nil {
		for _, mt := range r.Content {
			mt.Schema = schema
		}
	}
}
