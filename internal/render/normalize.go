package render

import (
	"fmt"

	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/kyaml/filesys"

	"github.com/laecet/rasm/v2/internal/cache"
)

// Normalize runs a component's combined output -- every chart, every
// kustomization, every CUE resource -- through one kustomize build with no
// kustomization of its own. What comes out is kustomize's canonical form:
// keys sorted, comments dropped, documents in kustomize's legacy resource
// order (Namespace first, CRDs before what uses them, unknown kinds last).
// Output then no longer depends on which renderer produced a document, or on
// Helm's own serialisation changing between versions.
//
// Cached like a render: identical input across clusters normalises once.
func (r *Renderer) Normalize(combined string) (string, error) {
	return r.cached(
		func() (string, error) { return cache.Key("normalize", []byte(combined)), nil },
		counters{},
		func() (string, bool, error) {
			out, err := normalize(combined)
			return out, false, err
		},
	)
}

func normalize(combined string) (string, error) {
	if combined == "" {
		return "", nil
	}
	fs := filesys.MakeFsInMemory()
	if err := fs.WriteFile("/all.yaml", []byte(combined)); err != nil {
		return "", err
	}
	if err := fs.WriteFile("/kustomization.yaml", []byte("apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n- all.yaml\n")); err != nil {
		return "", err
	}
	opts := krusty.MakeDefaultOptions()
	opts.Reorder = krusty.ReorderOptionLegacy
	res, err := krusty.MakeKustomizer(opts).Run(fs, "/")
	if err != nil {
		return "", fmt.Errorf("normalize: %w", err)
	}
	out, err := res.AsYaml()
	if err != nil {
		return "", fmt.Errorf("normalize: %w", err)
	}
	return string(out), nil
}
