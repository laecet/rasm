package schema

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/Masterminds/semver/v3"
)

// Written by scripts/kubeschemas from the releases' own API definitions.
//
//go:embed kubernetes.json.gz
var bundled []byte

const (
	quantity   = "api.resource.Quantity"
	objectMeta = "apis.meta.v1.ObjectMeta"
)

type bundle struct {
	Defs     []*Schema `json:"defs"`
	Versions map[string]struct {
		Names map[string]int    `json:"names"`
		Kinds map[string]string `json:"kinds"`
	} `json:"versions"`
	minors []uint64 // of Versions, ascending
}

var load = sync.OnceValue(func() *bundle {
	var b bundle
	z, err := gzip.NewReader(bytes.NewReader(bundled))
	if err == nil {
		err = json.NewDecoder(z).Decode(&b)
	}
	if err != nil {
		panic(fmt.Sprintf("bundled Kubernetes schemas: %v", err))
	}
	for v := range b.Versions {
		b.minors = append(b.minors, semver.MustParse(v).Minor())
	}
	sort.Slice(b.minors, func(i, j int) bool { return b.minors[i] < b.minors[j] })
	return &b
})

// Release is the built-in kinds of one Kubernetes minor version.
type Release struct {
	Version string // "1.36"
	// Exact is false when the version asked for is not bundled and Version is
	// the nearest that is, which may lack a field or still have a removed one.
	Exact bool
	b     *bundle
}

// Kubernetes returns the release a cluster's kubernetesVersion names.
func Kubernetes(version string) (Release, error) {
	v, err := semver.NewVersion(version)
	if err != nil {
		return Release{}, fmt.Errorf("kubernetesVersion %q: %w", version, err)
	}
	b := load()
	minor := min(max(v.Minor(), b.minors[0]), b.minors[len(b.minors)-1])
	return Release{Version: fmt.Sprintf("1.%d", minor), Exact: v.Major() == 1 && minor == v.Minor(), b: b}, nil
}

func (r Release) def(name string) *Schema {
	if n, ok := r.b.Versions[r.Version].Names[name]; ok {
		return r.b.Defs[n]
	}
	return nil
}

// Kind returns the schema of a built-in kind, nil if this release does not
// serve it. builtin reports whether the API group is Kubernetes' own.
func (r Release) Kind(apiVersion, kind string) (s *Schema, builtin bool) {
	if name, ok := r.b.Versions[r.Version].Kinds[apiVersion+"/"+kind]; ok {
		d := *r.def(name)
		d.defs = r.def
		return &d, true
	}
	return nil, builtinGroups()[GroupOf(apiVersion)]
}

var builtinGroups = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for _, groups := range Builtins() {
		for g := range groups {
			out[g] = true
		}
	}
	return out
})

// Served lists the apiVersions this release serves a kind of group under.
func (r Release) Served(group, kind string) []string {
	var out []string
	for _, api := range Builtins()[kind][group] {
		if _, ok := r.b.Versions[r.Version].Kinds[api+"/"+kind]; ok {
			out = append(out, api)
		}
	}
	return out
}

// custom completes the schema of a custom object, whose apiVersion, kind and
// metadata a CRD does not spell out.
func (r Release) custom(s *Schema) *Schema {
	d := *s
	d.defs = func(name string) *Schema {
		if own := s.resolve(name); own != nil {
			return own
		}
		return r.def(name)
	}
	d.Properties = map[string]*Schema{}
	for k, p := range s.Properties {
		d.Properties[k] = p
	}
	d.Properties["apiVersion"], d.Properties["kind"] = &Schema{Type: "string"}, &Schema{Type: "string"}
	d.Properties["metadata"] = &Schema{Ref: objectMeta}
	if d.Properties["status"] == nil {
		d.Properties["status"] = &Schema{} // the CUE generator leaves it out
	}
	if len(s.Properties) == 0 {
		d.Preserve = true
	}
	return &d
}

func (s *Schema) resolve(name string) *Schema {
	if s.defs == nil {
		return nil
	}
	return s.defs(name)
}

// GroupOf is the API group of an apiVersion, "" for the core group.
func GroupOf(apiVersion string) string {
	if i := strings.Index(apiVersion, "/"); i >= 0 {
		return apiVersion[:i]
	}
	return ""
}

// Builtins lists every built-in kind of the bundled releases: kind -> group ->
// apiVersions, unordered.
var Builtins = sync.OnceValue(func() map[string]map[string][]string {
	out := map[string]map[string][]string{}
	seen := map[string]bool{}
	for _, v := range load().Versions {
		for key := range v.Kinds {
			if seen[key] {
				continue
			}
			seen[key] = true
			i := strings.LastIndex(key, "/")
			api, kind := key[:i], key[i+1:]
			if out[kind] == nil {
				out[kind] = map[string][]string{}
			}
			g := GroupOf(api)
			out[kind][g] = append(out[kind][g], api)
		}
	}
	for _, groups := range out {
		for _, apis := range groups {
			sort.Strings(apis)
		}
	}
	return out
})
