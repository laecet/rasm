package crd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/load"
	"cuelang.org/go/cue/parser"
)

// k8sGroups maps the Go package under k8s.io/api to its API group, for the
// core schemas `cue get go` writes, whose definitions do not pin apiVersion.
var k8sGroups = map[string]string{
	"core":                  "",
	"apps":                  "apps",
	"batch":                 "batch",
	"autoscaling":           "autoscaling",
	"policy":                "policy",
	"rbac":                  "rbac.authorization.k8s.io",
	"networking":            "networking.k8s.io",
	"storage":               "storage.k8s.io",
	"admissionregistration": "admissionregistration.k8s.io",
	"coordination":          "coordination.k8s.io",
	"discovery":             "discovery.k8s.io",
	"events":                "events.k8s.io",
	"flowcontrol":           "flowcontrol.apiserver.k8s.io",
	"node":                  "node.k8s.io",
	"scheduling":            "scheduling.k8s.io",
	"certificates":          "certificates.k8s.io",
	"resource":              "resource.k8s.io",
}

var discovered sync.Map // module root -> []Schema

// Vendored lists every object schema the module's cue.mod/gen holds: each
// definition of each package there that pins `kind` and `apiVersion` (what
// the CRD importer writes, and what cue.mod/usr adds to a `cue get go`
// package), plus, for the k8s.io/api packages, each definition shaped like
// an object -- kind, apiVersion, metadata -- with the apiVersion the package
// path implies. Packages that fail to load are not schemas and are skipped.
// The result is memoised per module root for the life of the process.
func Vendored(moduleRoot string) ([]Schema, error) {
	if v, ok := discovered.Load(moduleRoot); ok {
		return v.([]Schema), nil
	}
	out, err := discover(moduleRoot)
	if err != nil {
		return nil, err
	}
	discovered.Store(moduleRoot, out)
	return out, nil
}

// Forget drops the memoised schemas of a module, after cue.mod/gen changed.
func Forget(moduleRoot string) { discovered.Delete(moduleRoot) }

func discover(moduleRoot string) ([]Schema, error) {
	gen := filepath.Join(moduleRoot, "cue.mod", "gen")
	var paths []string
	err := filepath.WalkDir(gen, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && p != gen {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(p) == ".cue" {
			rel, _ := filepath.Rel(gen, filepath.Dir(p))
			paths = append(paths, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil || len(paths) == 0 {
		return nil, nil
	}
	sort.Strings(paths)
	paths = slices.Compact(paths)
	ctx := cuecontext.New()
	bis := load.Instances(paths, &load.Config{Dir: moduleRoot, ModuleRoot: moduleRoot})
	var out []Schema
	failed := 0
	var firstErr error
	var broken []error
	for i, bi := range bis {
		importPath := paths[i]
		if bi.Err != nil {
			failed++
			if firstErr == nil {
				firstErr = bi.Err
			}
			if holdsGenerated(gen, importPath) {
				broken = append(broken, fmt.Errorf("cue.mod/gen/%s: %w", importPath, bi.Err))
			}
			continue
		}
		v := ctx.BuildInstance(bi)
		if err := v.Err(); err != nil {
			if holdsGenerated(gen, importPath) {
				broken = append(broken, fmt.Errorf("cue.mod/gen/%s: %w", importPath, err))
			}
			continue
		}
		it, err := v.Fields(cue.Definitions(true))
		if err != nil {
			continue
		}
		for it.Next() {
			sel := it.Selector()
			if !sel.IsDefinition() {
				continue
			}
			name := strings.TrimPrefix(sel.String(), "#")
			def := it.Value()
			kindV, apiV := def.LookupPath(cue.ParsePath("kind")), def.LookupPath(cue.ParsePath("apiVersion"))
			kind, kerr := kindV.String()
			api, aerr := apiV.String()
			// `cue get go` leaves kind, apiVersion and metadata optional.
			opt := func(f string) bool {
				return def.LookupPath(cue.MakePath(cue.Str(f).Optional())).Exists() || def.LookupPath(cue.ParsePath(f)).Exists()
			}
			switch {
			case kindV.Exists() && apiV.Exists() && kerr == nil && aerr == nil:
				out = append(out, Schema{ImportPath: importPath, Package: bi.PkgName, Kind: kind, APIVersion: api})
			case strings.HasPrefix(importPath, "k8s.io/api/") && opt("kind") && opt("apiVersion") && opt("metadata") && !strings.HasSuffix(name, "List"):
				api, ok := k8sAPIVersion(importPath)
				if !ok {
					continue
				}
				out = append(out, Schema{ImportPath: importPath, Package: bi.PkgName, Kind: name, APIVersion: api, Pin: true})
			}
		}
	}
	// One package failing to load is not a schema; every package failing
	// is the module (no language version in module.cue, say).
	if failed == len(bis) && firstErr != nil {
		return nil, fmt.Errorf("cue.mod/gen: %w", firstErr)
	}
	if len(broken) > 0 {
		return nil, errors.Join(broken...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ImportPath != out[j].ImportPath {
			return out[i].ImportPath < out[j].ImportPath
		}
		return out[i].Kind < out[j].Kind
	})
	return out, nil
}

// holdsGenerated reports whether a package under cue.mod/gen holds a schema
// rasm or cue get go generated, so that failing to build it is an error
// rather than a package that is simply not a schema.
func holdsGenerated(gen, importPath string) bool {
	entries, err := os.ReadDir(filepath.Join(gen, filepath.FromSlash(importPath)))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if n := e.Name(); n == "types_gen.cue" || strings.HasSuffix(n, "_go_gen.cue") {
			return true
		}
	}
	return false
}

// k8sAPIVersion derives the apiVersion of a k8s.io/api/<pkg>/<version> package.
func k8sAPIVersion(importPath string) (string, bool) {
	parts := strings.Split(importPath, "/")
	if len(parts) != 4 {
		return "", false
	}
	group, ok := k8sGroups[parts[2]]
	if !ok {
		return "", false
	}
	if group == "" {
		return parts[3], true
	}
	return group + "/" + parts[3], true
}

// Group is the API group of the schema ("" for core).
func (s Schema) Group() string {
	if i := strings.Index(s.APIVersion, "/"); i >= 0 {
		return s.APIVersion[:i]
	}
	return ""
}

// Term is the CUE expression that applies the schema to an object.
func (s Schema) Term() string {
	t := s.Alias() + "." + s.Definition()
	if s.Pin {
		return fmt.Sprintf("(%s & {apiVersion: %q, kind: %q})", t, s.APIVersion, s.Kind)
	}
	return t
}

// Imported lists the import paths the module's own CUE files use: every
// .cue file under moduleRoot outside cue.mod/, directories starting with a
// dot, and deploy/. A `"path:pkg"` import counts for its path.
func Imported(moduleRoot string) (map[string]bool, error) {
	out := map[string]bool{}
	err := filepath.WalkDir(moduleRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if p != moduleRoot && (name == "cue.mod" || name == "deploy" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(p) != ".cue" {
			return nil
		}
		f, err := parser.ParseFile(p, nil, parser.ImportsOnly)
		if err != nil {
			return nil
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if i := strings.LastIndex(path, ":"); i > 0 {
				path = path[:i]
			}
			out[path] = true
		}
		return nil
	})
	return out, err
}
