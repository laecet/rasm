// Package crd vendors CRD schemas into cue.mod/gen (Vendor, with timoni's
// importer built in) and reads what is there, which is what rasm registers
// under #Resources.
package crd

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/literal"
	"cuelang.org/go/cue/parser"
	"cuelang.org/go/cue/token"
)

// Snapshot maps each .cue file under a gen directory to a content hash, so
// the files one vendoring run changed can be told apart from the ones already
// there. Content, not mtime: an unchanged schema is rewritten on every run.
type Snapshot map[string]string

// Take walks genDir. A missing directory is an empty snapshot, not an error:
// the first vendoring run creates it.
func Take(genDir string) (Snapshot, error) {
	s := Snapshot{}
	err := filepath.WalkDir(genDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) && p == genDir {
				return filepath.SkipAll
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".cue") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(genDir, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		s[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	return s, err
}

// Changed lists the files in after that are new or differ from before, sorted.
func (before Snapshot) Changed(after Snapshot) []string {
	var out []string
	for rel, sum := range after {
		if prev, ok := before[rel]; !ok || prev != sum {
			out = append(out, rel)
		}
	}
	sort.Strings(out)
	return out
}

// Schema is one generated kind: the package to import and the definition to
// register.
type Schema struct {
	ImportPath string // cilium.io/ciliumclusterwidenetworkpolicy/v2
	Package    string // v2
	Kind       string // CiliumClusterwideNetworkPolicy
	APIVersion string // cilium.io/v2
	// Pin marks a schema that does not pin apiVersion and kind itself (a
	// `cue get go` package); the registry pins them when applying it.
	Pin bool
}

// Parse reads one generated file and returns a Schema per top-level
// definition that pins `kind` to a string, which is how timoni marks the
// object type among the helper definitions it also emits.
func Parse(genDir, rel string) ([]Schema, error) {
	f, err := parser.ParseFile(filepath.Join(genDir, rel), nil)
	if err != nil {
		return nil, err
	}
	importPath := filepath.ToSlash(filepath.Dir(rel))
	var out []Schema
	for _, d := range f.Decls {
		fd, ok := d.(*ast.Field)
		if !ok {
			continue
		}
		id, ok := fd.Label.(*ast.Ident)
		if !ok || !strings.HasPrefix(id.Name, "#") {
			continue
		}
		st, ok := fd.Value.(*ast.StructLit)
		if !ok {
			continue
		}
		kind, apiVersion := stringField(st, "kind"), stringField(st, "apiVersion")
		if kind == "" {
			continue
		}
		out = append(out, Schema{ImportPath: importPath, Package: f.PackageName(), Kind: kind, APIVersion: apiVersion})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no definition with a literal `kind`; not a generated CRD schema?", rel)
	}
	return out, nil
}

func stringField(st *ast.StructLit, name string) string {
	for _, e := range st.Elts {
		fd, ok := e.(*ast.Field)
		if !ok {
			continue
		}
		if id, ok := fd.Label.(*ast.Ident); !ok || id.Name != name {
			continue
		}
		lit, ok := fd.Value.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return ""
		}
		s, err := literal.Unquote(lit.Value)
		if err != nil {
			return ""
		}
		return s
	}
	return ""
}

// Alias is a CUE import alias that cannot collide across vendored kinds: the
// default name would be the package, and every CRD at v1 is `package v1`. It
// spells the whole import path, so two groups sharing a first label, kind
// and version stay apart.
func (s Schema) Alias() string {
	var b strings.Builder
	for _, r := range s.ImportPath {
		if r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	a := b.String()
	if a == "" || !unicode.IsLetter(rune(a[0])) {
		a = "x" + a
	}
	return a
}

// Definition is the identifier timoni gives the object type.
func (s Schema) Definition() string { return "#" + s.Kind }
