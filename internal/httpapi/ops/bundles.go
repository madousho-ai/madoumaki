package ops

import (
	"context"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"github.com/madousho-ai/madoumaki/internal/authz"
	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/groupkv"
)

type ExportBlueprintsInput struct {
	GroupID int64 `path:"group_id"`
	Body    struct {
		Commit     int64    `json:"commit" doc:"The commit to export; what is not committed is never exported"`
		Kind       string   `json:"kind" enum:"subs,fragment,group"`
		Blueprints []string `json:"blueprints,omitempty" required:"false" maxItems:"1001" doc:"subs: the sub blueprint keys to export"`
		Nodes      []string `json:"nodes,omitempty" required:"false" maxItems:"50" doc:"fragment: IDs of the selected main blueprint nodes"`
		KVPrefix   string   `json:"kv_prefix,omitempty" required:"false" maxLength:"64" doc:"Added in front of every KV node's key; each prefixed key must still be a valid key"`
	}
}

type ExportBlueprintsOutput struct{ Body blueprint.Bundle }

type PreviewBlueprintImportInput struct {
	GroupID int64 `path:"group_id"`
	Body    struct {
		BundleID    string   `json:"bundle_id" maxLength:"64"`
		Keys        []string `json:"keys" maxItems:"1001" doc:"Keys of the bundle's sub blueprints; empty matches all of them"`
		KVKeys      []string `json:"kv_keys" maxItems:"2000" doc:"Literal KV keys the bundle's KV nodes use"`
		KVTemplates []string `json:"kv_templates" maxItems:"2000" doc:"KV keys the bundle builds from a template; judged by their literal start"`
	}
}

type ImportedBlueprintItem struct {
	BundleKey string `json:"bundle_key"`
	ID        int64  `json:"id"`
	Key       string `json:"key" doc:"The sub blueprint's key in this group"`
	Name      string `json:"name" doc:"Its name in the head commit"`
}

type BlueprintImportPreview struct {
	KVCollisions []string                `json:"kv_collisions" doc:"The given KV keys and templates this group's KV store already has keys for; always empty when the caller may not view the group KV store"`
	Imported     []ImportedBlueprintItem `json:"imported" doc:"Sub blueprints in the head commit created by an earlier import of this bundle"`
}

type BlueprintImportPreviewOutput struct{ Body BlueprintImportPreview }

type groupKVKeys struct{ kv *groupkv.Service }

func (g groupKVKeys) Has(ctx context.Context, groupID int64, prefix string, exact bool) (bool, error) {
	es, _, err := g.kv.List(ctx, groupID, prefix, 0, 1)
	if err != nil || len(es) == 0 {
		return false, err
	}
	return !exact || es[0].Name == prefix, nil
}

func RegisterBundles(api huma.API, svc *blueprint.Service, kv *groupkv.Service) {
	errs := []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusServiceUnavailable}
	op := func(id, path, summary, action string) huma.Operation {
		return Action(huma.Operation{
			OperationID: id, Method: http.MethodPost, Path: "/api/groups/{group_id}" + path, Summary: summary,
			Tags: []string{"blueprints"}, Errors: errs,
		}, action)
	}

	huma.Register(api, op("exportBlueprints", "/blueprint-export", "Export a bundle of one commit", authz.ActionGroupBlueprintsView),
		func(ctx context.Context, in *ExportBlueprintsInput) (*ExportBlueprintsOutput, error) {
			b, err := svc.Export(ctx, grantedGroupID(ctx, in.GroupID), blueprint.ExportRequest{
				Commit: in.Body.Commit, Kind: in.Body.Kind, Blueprints: in.Body.Blueprints, Nodes: in.Body.Nodes, KVPrefix: in.Body.KVPrefix,
			})
			if err != nil {
				return nil, mapErr(err)
			}
			return &ExportBlueprintsOutput{Body: *b}, nil
		})

	huma.Register(api, op("previewBlueprintImport", "/blueprint-import-preview", "Check a bundle against the group before importing it", authz.ActionGroupBlueprintsManage),
		func(ctx context.Context, in *PreviewBlueprintImportInput) (*BlueprintImportPreviewOutput, error) {
			var keys blueprint.KVKeys
			if kv != nil && mayViewKV(ctx) {
				keys = groupKVKeys{kv: kv}
			}
			p, err := svc.PreviewImport(ctx, grantedGroupID(ctx, in.GroupID), blueprint.ImportPreviewRequest{
				BundleID: in.Body.BundleID, Keys: in.Body.Keys, KVKeys: in.Body.KVKeys, KVTemplates: in.Body.KVTemplates,
			}, keys)
			if err != nil {
				return nil, mapErr(err)
			}
			out := BlueprintImportPreview{KVCollisions: p.KVCollisions, Imported: make([]ImportedBlueprintItem, len(p.Imported))}
			for i, b := range p.Imported {
				out.Imported[i] = ImportedBlueprintItem{BundleKey: b.BundleKey, ID: b.ID, Key: b.Key, Name: b.Name}
			}
			return &BlueprintImportPreviewOutput{Body: out}, nil
		})
}

func mayViewKV(ctx context.Context) bool {
	c, ok := Caller(ctx)
	g, gok := Granted(ctx)
	if !ok || !gok {
		return false
	}
	return slices.Contains(authz.AllowedActions(c, g.AdminType, g.Group), authz.ActionGroupKVView)
}
