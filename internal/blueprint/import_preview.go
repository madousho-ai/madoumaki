package blueprint

import (
	"context"
	"slices"
	"strings"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/store"
)

type ImportPreviewRequest struct {
	BundleID    string
	Keys        []string
	KVKeys      []string
	KVTemplates []string
}

type ImportedBlueprint struct {
	BundleKey string
	ID        int64
	Key       string
	Name      string
}

type ImportPreview struct {
	// KVCollisions are the given KV keys and templates the group's KV store already has keys for.
	KVCollisions []string
	Imported     []ImportedBlueprint
}

// KVKeys answers whether the group's KV store has a live key starting with prefix, or equal to it
// when exact is set.
type KVKeys interface {
	Has(ctx context.Context, groupID int64, prefix string, exact bool) (bool, error)
}

// PreviewImport is read only. kv is nil when the caller may not view the group's KV store: then no
// collision is listed, rather than leaking which keys exist.
func (s *Service) PreviewImport(ctx context.Context, groupID int64, req ImportPreviewRequest, kv KVKeys) (*ImportPreview, error) {
	switch {
	case req.BundleID == "":
		return nil, invalid("bundle_id", nodes.CodeRequired)
	case len(req.BundleID) > MaxBundleRef:
		return nil, invalid("bundle_id", nodes.CodeTooLong)
	}
	out := &ImportPreview{KVCollisions: []string{}, Imported: []ImportedBlueprint{}}
	if kv != nil {
		for _, k := range req.KVKeys {
			if k == "" || slices.Contains(out.KVCollisions, k) {
				continue
			}
			hit, err := kv.Has(ctx, groupID, k, true)
			if err != nil {
				return nil, err
			}
			if hit {
				out.KVCollisions = append(out.KVCollisions, k)
			}
		}
		for _, t := range req.KVTemplates {
			// A template collides when a key with its literal start exists; with no literal start it
			// would match every key, so it is not judged.
			prefix, _, _ := strings.Cut(t, "{{")
			if prefix == "" || slices.Contains(out.KVCollisions, t) {
				continue
			}
			hit, err := kv.Has(ctx, groupID, prefix, false)
			if err != nil {
				return nil, err
			}
			if hit {
				out.KVCollisions = append(out.KVCollisions, t)
			}
		}
	}
	rows, err := store.ListBlueprintsByBundle(ctx, s.o.DB, groupID, req.BundleID)
	if err != nil || len(rows) == 0 {
		return out, err
	}
	// Only what the head still has: a sub blueprint deleted since cannot be replaced.
	lc, err := s.head(ctx, s.o.DB, groupID)
	if err != nil || lc == nil {
		return out, err
	}
	for _, r := range rows {
		b, ok := lc.set.Blueprints[r.Key]
		if !ok || r.BundleKey == nil || (len(req.Keys) > 0 && !slices.Contains(req.Keys, *r.BundleKey)) {
			continue
		}
		out.Imported = append(out.Imported, ImportedBlueprint{BundleKey: *r.BundleKey, ID: r.ID, Key: r.Key, Name: b.Name})
	}
	slices.SortFunc(out.Imported, func(a, b ImportedBlueprint) int { return strings.Compare(a.BundleKey, b.BundleKey) })
	return out, nil
}
