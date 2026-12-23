package model

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/build"
	"cuelang.org/go/cue/format"
	"cuelang.org/go/cue/load"
)

// sourceHashes hashes, for each module-relative package directory, every CUE
// file in the package and in its import closure, plus rasm's own schema. Two
// renders with equal hashes evaluate identically, which is what lets an
// instance's evaluation be cached across runs.
func sourceHashes(mod, entryRel string, rels []string) (map[string]string, error) {
	// With the overlay, so the registry's imports -- the vendored schemas
	// -- are in the closure and a re-vendored schema invalidates the cache.
	ov, err := overlayFor(mod, entryRel, rels, true)
	if err != nil {
		return nil, err
	}
	args := packageArgs(rels)
	bis := load.Instances(args, &load.Config{Dir: mod, ModuleRoot: mod, Overlay: ov.sources})
	if len(bis) != len(rels) {
		return nil, fmt.Errorf("loaded %d packages for %d directories", len(bis), len(rels))
	}
	entryDir := filepath.Join(mod, entryRel)
	var entryOnly map[string]bool
	for i, bi := range bis {
		if rels[i] == entryRel && bi.Err == nil {
			entryOnly = clustersOnlyImports(filesIn(bi.Files, entryDir))
		}
	}
	memo := map[string]string{}
	var hashOf func(bi *build.Instance, top bool) (string, error)
	hashOf = func(bi *build.Instance, top bool) (string, error) {
		if h, ok := memo[bi.Dir]; ok && !top {
			return h, nil
		}
		if bi.Err != nil {
			return "", bi.Err
		}
		// See skipImports: an instance keyed this way also carries its
		// cluster's value in its key (clusterHash).
		skip := map[string]bool{}
		if top {
			skip = skipImports(bi, entryDir, entryOnly)
		}
		h := sha256.New()
		names := make([]string, 0, len(bi.Files))
		for _, f := range bi.Files {
			names = append(names, f.Filename)
		}
		sort.Strings(names)
		for _, name := range names {
			// Overlay files are not on disk; cue/load may report them by
			// the name given or relative to the instance directory.
			b, ok := ov.bytes[name]
			if !ok {
				b, ok = ov.bytes[filepath.Join(bi.Dir, filepath.Base(name))]
			}
			if !ok {
				if b, err = os.ReadFile(name); err != nil {
					return "", err
				}
			}
			fmt.Fprintf(h, "%s\x00%d\x00", name, len(b))
			h.Write(b)
		}
		embeds, err := embeddedFiles(bi.Files)
		if err != nil {
			return "", err
		}
		for _, name := range embeds {
			b, err := os.ReadFile(name)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(h, "embed\x00%s\x00%d\x00", name, len(b))
			h.Write(b)
		}
		imps := append([]*build.Instance(nil), bi.Imports...)
		sort.Slice(imps, func(a, b int) bool { return imps[a].ImportPath < imps[b].ImportPath })
		for _, imp := range imps {
			if skip[imp.ImportPath] {
				fmt.Fprintf(h, "%s\x00per-cluster\x00", imp.ImportPath)
				continue
			}
			ih, err := hashOf(imp, false)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(h, "%s\x00%s\x00", imp.ImportPath, ih)
		}
		sum := hex.EncodeToString(h.Sum(nil))
		if !top {
			memo[bi.Dir] = sum
		}
		return sum, nil
	}
	out := make(map[string]string, len(rels))
	for i, bi := range bis {
		h, err := hashOf(bi, true)
		if err != nil {
			return nil, err
		}
		out[rels[i]] = h
	}
	return out, nil
}

// clustersOnlyImports lists the import paths the given files use only inside
// a top-level `clusters` field, or returns nil when anything outside that
// field refers to `clusters`.
func clustersOnlyImports(files []*ast.File) map[string]bool {
	inside := map[string]bool{}
	outside := map[string]bool{}
	for _, f := range files {
		specs := map[*ast.ImportSpec]string{}
		for _, d := range f.Imports {
			if p, err := strconv.Unquote(d.Path.Value); err == nil {
				specs[d] = p
			}
		}
		for _, d := range f.Decls {
			switch d.(type) {
			case *ast.ImportDecl, *ast.Package:
				continue // their names can resolve to an import spec
			}
			in := isClustersField(d)
			escapes := false
			walkRefs(d, func(id *ast.Ident) {
				if p, ok := specs[importOf(id)]; ok {
					if in {
						inside[p] = true
					} else {
						outside[p] = true
					}
				}
				if !in && id.Name == "clusters" {
					escapes = true
				}
			})
			if escapes {
				return nil
			}
		}
	}
	out := map[string]bool{}
	for p := range inside {
		if !outside[p] {
			out[p] = true
		}
	}
	return out
}

// skipImports returns the imports of bi that only its entry-directory files
// declare and that entryOnly lists, unless a file of bi's own refers to
// `clusters`.
func skipImports(bi *build.Instance, entryDir string, entryOnly map[string]bool) map[string]bool {
	if len(entryOnly) == 0 {
		return nil
	}
	own := map[string]bool{}
	for _, f := range bi.Files {
		if filepath.Dir(f.Filename) == entryDir {
			continue
		}
		for _, d := range f.Imports {
			if p, err := strconv.Unquote(d.Path.Value); err == nil {
				own[p] = true
			}
		}
		refers := false
		walkRefs(f, func(id *ast.Ident) {
			if id.Name == "clusters" {
				refers = true
			}
		})
		if refers {
			return nil
		}
	}
	out := map[string]bool{}
	for p := range entryOnly {
		if !own[p] {
			out[p] = true
		}
	}
	return out
}

func filesIn(files []*ast.File, dir string) []*ast.File {
	var out []*ast.File
	for _, f := range files {
		if filepath.Dir(f.Filename) == dir {
			out = append(out, f)
		}
	}
	return out
}

func isClustersField(d ast.Decl) bool {
	f, ok := d.(*ast.Field)
	if !ok {
		return false
	}
	name, _, err := ast.LabelName(f.Label)
	return err == nil && name == "clusters"
}

func importOf(id *ast.Ident) *ast.ImportSpec {
	s, _ := id.Node.(*ast.ImportSpec)
	return s
}

// walkRefs calls fn for every identifier under n that is a reference, not a
// field label or a selector's name.
func walkRefs(n ast.Node, fn func(*ast.Ident)) {
	names := map[*ast.Ident]bool{}
	ast.Walk(n, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Field:
			if id, ok := x.Label.(*ast.Ident); ok {
				names[id] = true
			}
		case *ast.SelectorExpr:
			if id, ok := x.Sel.(*ast.Ident); ok {
				names[id] = true
			}
		case *ast.Ident:
			if !names[x] {
				fn(x)
			}
		}
		return true
	}, nil)
}

// embeddedFiles returns, sorted, the regular files the @embed attributes of
// files name: cue/load lists only CUE files, and the embedded ones are read
// at evaluation time, so without them an edited embedded file would be served
// a stale evaluation. Paths resolve against the directory of the file holding
// the attribute, as the embed interpreter resolves them.
func embeddedFiles(files []*ast.File) ([]string, error) {
	seen := map[string]bool{}
	for _, f := range files {
		dir := filepath.Dir(f.Filename)
		var walkErr error
		ast.Walk(f, func(n ast.Node) bool {
			a, ok := n.(*ast.Attribute)
			if !ok || walkErr != nil {
				return walkErr == nil
			}
			key, body := a.Split()
			if key != "embed" {
				return true
			}
			for _, arg := range strings.Split(body, ",") {
				k, v, ok := strings.Cut(strings.TrimSpace(arg), "=")
				if !ok || (k != "file" && k != "glob") {
					continue
				}
				v = strings.TrimSpace(v)
				if u, err := strconv.Unquote(v); err == nil {
					v = u
				}
				matches, err := filepath.Glob(filepath.Join(dir, filepath.FromSlash(v)))
				if err != nil {
					walkErr = fmt.Errorf("%s: %s: %w", f.Filename, a.Text, err)
					return false
				}
				for _, m := range matches {
					if fi, err := os.Stat(m); err == nil && fi.Mode().IsRegular() {
						seen[m] = true
					}
				}
			}
			return true
		}, nil)
		if walkErr != nil {
			return nil, walkErr
		}
	}
	out := make([]string, 0, len(seen))
	for m := range seen {
		out = append(out, m)
	}
	sort.Strings(out)
	return out, nil
}

// clusterHash hashes the value an instance receives as `cluster`. It is in
// every evaluation key, which is what lets sourceHashes leave out the
// sources that only build the entry package's clusters.
func clusterHash(cv cue.Value) (string, error) {
	b, err := format.Node(cv.Syntax(cue.Final(), cue.Docs(false), cue.Attributes(true),
		cue.Optional(true), cue.Definitions(true), cue.Hidden(true)))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
