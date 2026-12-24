package crd

import (
	"sort"
	"strings"
)

// KindKey is how Unused names an object type in use.
func KindKey(apiVersion, kind string) string { return apiVersion + "|" + kind }

// Unused lists the packages under the module's cue.mod/gen that nothing
// needs, sorted, and how many are kept. A package is kept when used holds
// the KindKey of any schema in it, a CUE file of the module imports it, or
// the lock knows it (a chart or kustomization ships it, or `rasm vendor crds -f`
// vendored it). The core Kubernetes schemas under k8s.io/ are never listed.
func Unused(moduleRoot string, used map[string]bool) (unused []string, kept int, err error) {
	lock, err := ReadLock(moduleRoot)
	if err != nil {
		return nil, 0, err
	}
	schemas, err := Vendored(moduleRoot)
	if err != nil {
		return nil, 0, err
	}
	imported, err := Imported(moduleRoot)
	if err != nil {
		return nil, 0, err
	}
	keep := map[string]bool{}
	pkgs := map[string]bool{}
	for _, s := range schemas {
		if strings.HasPrefix(s.ImportPath, "k8s.io/") {
			continue
		}
		pkgs[s.ImportPath] = true
		if _, inLock := lock.Schemas[s.ImportPath]; inLock || imported[s.ImportPath] || used[KindKey(s.APIVersion, s.Kind)] {
			keep[s.ImportPath] = true
		}
	}
	for p := range pkgs {
		if !keep[p] {
			unused = append(unused, p)
		}
	}
	sort.Strings(unused)
	return unused, len(keep), nil
}
