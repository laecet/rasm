package model

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/load"
	"cuelang.org/go/cue/parser"

	"github.com/laecet/rasm/v2/internal/crd"
	"github.com/laecet/rasm/v2/internal/schema"
)

// findModuleRoot walks up from dir to the directory holding cue.mod, which is
// what component paths and chart `path` sources are relative to.
func findModuleRoot(dir string) (string, error) {
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, "cue.mod", "module.cue")); err == nil {
			return d, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", fmt.Errorf("no cue.mod/module.cue at or above %s; run `cue mod init <module>` at the fleet's root", dir)
		}
		d = parent
	}
}

// packageName returns the package clause of the CUE files in dir, so the
// embedded schema can join the user's package whatever they called it.
func packageName(dir string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(dir, "*.cue"))
	if err != nil {
		return "", err
	}
	sort.Strings(matches)
	for _, m := range matches {
		f, err := parser.ParseFile(m, nil, parser.PackageClauseOnly)
		if err != nil {
			return "", err
		}
		if p := f.PackageName(); p != "" && p != "_" {
			return p, nil
		}
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("no .cue files in %s", dir)
	}
	return "", fmt.Errorf("no package clause in the .cue files under %s; add `package <name>` to each", dir)
}

// schemaFile parses the embedded schema into the given package.
func schemaFile(pkgName string) (*ast.File, error) {
	f, err := parser.ParseFile("rasm_schema.cue", schemaSrc, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("embedded schema: %w", err)
	}
	for _, d := range f.Decls {
		if p, ok := d.(*ast.Package); ok {
			p.Name.Name = pkgName
		}
	}
	return f, nil
}

// registeredKinds reads the `Kind?:` entries of a package's #Resources.
// Optional(true) lists those and not the [Kind=string] pattern, which is what
// makes the registry closed.
func registeredKinds(v cue.Value) (map[string]bool, error) {
	out := map[string]bool{}
	reg := v.LookupPath(cue.ParsePath("#Resources"))
	if !reg.Exists() {
		return out, nil
	}
	it, err := reg.Fields(cue.Optional(true))
	if err != nil {
		return nil, fmt.Errorf("#Resources: %w", err)
	}
	for it.Next() {
		if sel := it.Selector(); sel.LabelType() == cue.StringLabel {
			out[sel.Unquoted()] = true
		}
	}
	return out, nil
}

// loadPackages evaluates the packages at the given module-relative
// directories in one load, so imports they share (vendored schemas, config
// packages) are built once. Each gets the embedded schema overlaid under its
// own package name.
func (ev *evaluator) loadPackages(rels []string) (map[string]*pkg, error) {
	// Without Resources there is no registry either: no schema may fail
	// before the schemas are vendored, which is what this mode is for.
	ov, err := overlayFor(ev.ModuleRoot, ev.entryRel, rels, !ev.withoutResources)
	if err != nil {
		return nil, err
	}
	args := packageArgs(rels)
	// Both absolute: cue/load joins a relative ModuleRoot onto Dir, and then
	// never finds cue.mod, so every import fails.
	bis := load.Instances(args, &load.Config{Dir: ev.ModuleRoot, ModuleRoot: ev.ModuleRoot, Overlay: ov.sources})
	if len(bis) != len(rels) {
		return nil, fmt.Errorf("loaded %d packages for %d directories", len(bis), len(rels))
	}
	out := make(map[string]*pkg, len(rels))
	for i, bi := range bis {
		if bi.Err != nil {
			return nil, bi.Err
		}
		v := ev.ctx.BuildInstance(bi)
		if err := v.Err(); err != nil {
			return nil, explain(err)
		}
		reg, err := registeredKinds(v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rels[i], err)
		}
		out[rels[i]] = &pkg{rel: rels[i], value: v, registered: reg}
	}
	return out, nil
}

// overlay is what rasm adds to every package it loads: its own schema, and
// the #Resources registry generated from cue.mod/gen. Both are virtual
// files; bytes keeps their content for hashing, since they are not on disk.
type overlay struct {
	sources map[string]load.Source
	bytes   map[string][]byte
}

// overlayFor builds the overlay for the given module-relative directories.
// Each gets the schema under its own package name and the registry less the
// kinds registered by hand in that directory or in the entry package, whose
// files merge into every component package of the same name.
func overlayFor(mod, entryRel string, rels []string, registry bool) (*overlay, error) {
	ov := &overlay{sources: map[string]load.Source{}, bytes: map[string][]byte{}}
	entryManual, err := crd.ManualKinds(filepath.Join(mod, entryRel))
	if err != nil {
		return nil, err
	}
	for _, rel := range rels {
		dir := filepath.Join(mod, rel)
		pkgName, err := packageName(dir)
		if err != nil {
			return nil, err
		}
		file, err := schemaFile(pkgName)
		if err != nil {
			return nil, err
		}
		ov.sources[filepath.Join(dir, "rasm_schema.cue")] = load.FromFile(file)
		ov.bytes[filepath.Join(dir, "rasm_schema.cue")] = []byte(schemaSrc)

		if !registry {
			continue
		}
		manual, err := crd.ManualKinds(dir)
		if err != nil {
			return nil, err
		}
		for k := range entryManual {
			manual[k] = true
		}
		reg, _, err := crd.RegistrySource(mod, pkgName, manual)
		if err != nil {
			return nil, err
		}
		if reg != nil {
			ov.sources[filepath.Join(dir, "rasm_resources.cue")] = load.FromBytes(reg)
			ov.bytes[filepath.Join(dir, "rasm_resources.cue")] = reg
		}
	}
	return ov, nil
}

func packageArgs(rels []string) []string {
	args := make([]string, 0, len(rels))
	for _, rel := range rels {
		if rel == "." {
			args = append(args, ".")
		} else {
			args = append(args, "./"+filepath.ToSlash(rel))
		}
	}
	return args
}

// pkg is one evaluated CUE package: the entry package, or a component
// directory. Each carries its own #Resources registry, because the root
// registry reaches a component package only through CUE's ancestor-directory
// merge, which is per package name.
type pkg struct {
	rel        string
	value      cue.Value
	registered map[string]bool
}

// RegisteredKinds lists the kinds this package's #Resources accepts besides
// Kubernetes' own, sorted.
func (p *pkg) RegisteredKinds() []string {
	builtins := schema.Builtins()
	out := make([]string, 0, len(p.registered))
	for k := range p.registered {
		if builtins[k] == nil {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// The entry package's `clusters` field is where rasm reads each cluster from,
// and the value it fills into an instance's `cluster` is hashed into that
// instance's key on its own (clusterHash). An import the entry package uses
// only to build that field -- the fleet's cluster definitions, typically --
// therefore need not be hashed by source as well: editing one cluster would
// otherwise re-evaluate every instance of every cluster.
//
// That holds only while nothing else can read the field, so it is all or
// nothing. clustersOnlyImports returns nil when an entry file refers to
// `clusters` outside the field, and skipImports keeps every import of a
// package whose own files refer to it, or that imports it from a file of
// its own: a component reading the whole fleet still keys on all of it.

// ModuleRoot returns the CUE module root holding dir: the nearest ancestor
// with cue.mod/module.cue.
func ModuleRoot(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	return findModuleRoot(abs)
}
