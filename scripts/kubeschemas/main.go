// Command kubeschemas writes internal/schema/kubernetes.json.gz: the API
// definitions of each Kubernetes release rasm checks objects against, reduced
// to what a check reads. Add a release below and run, from the repo root:
//
//	go run ./scripts/kubeschemas
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
)

// releases are the tags read, one per minor version.
var releases = []string{"v1.30.0", "v1.31.0", "v1.32.0", "v1.33.0", "v1.34.0", "v1.35.0", "v1.36.0"}

const source = "https://raw.githubusercontent.com/kubernetes/kubernetes/%s/api/openapi-spec/swagger.json"

type gvk struct{ Group, Version, Kind string }

type swagger struct {
	Paths       map[string]map[string]json.RawMessage
	Definitions map[string]map[string]any
}

// out is the file's shape: every distinct definition once, and per minor
// version which of them each name and each kind refers to.
type out struct {
	Defs     []json.RawMessage     `json:"defs"`
	Versions map[string]outVersion `json:"versions"`
}

type outVersion struct {
	Names map[string]int    `json:"names"`
	Kinds map[string]string `json:"kinds"` // "apps/v1/Deployment" -> definition name
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	specs := make([]swagger, len(releases))
	errs := make([]error, len(releases))
	var wg sync.WaitGroup
	for i, tag := range releases {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = fetch(fmt.Sprintf(source, tag), &specs[i])
		}()
	}
	wg.Wait()
	o := out{Versions: map[string]outVersion{}}
	index := map[string]int{}
	for i, tag := range releases {
		if errs[i] != nil {
			return fmt.Errorf("%s: %w", tag, errs[i])
		}
		v, err := reduce(specs[i], &o, index)
		if err != nil {
			return fmt.Errorf("%s: %w", tag, err)
		}
		o.Versions[strings.TrimPrefix(tag[:strings.LastIndex(tag, ".")], "v")] = v
	}
	raw, err := json.Marshal(o)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	z, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	z.Write(raw)
	if err := z.Close(); err != nil {
		return err
	}
	fmt.Printf("%d definitions, %d KB, %d KB compressed\n", len(o.Defs), len(raw)>>10, b.Len()>>10)
	return os.WriteFile("internal/schema/kubernetes.json.gz", b.Bytes(), 0o644)
}

func fetch(url string, into any) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, into)
}

var named = regexp.MustCompile(`\{name\}$`)

// reduce adds a release's definitions to o. The kinds are those with an
// object of their own to replace, which leaves out lists, reviews and
// subresources.
func reduce(s swagger, o *out, index map[string]int) (outVersion, error) {
	v := outVersion{Names: map[string]int{}, Kinds: map[string]string{}}
	stored := map[gvk]bool{}
	for p, ops := range s.Paths {
		if !named.MatchString(p) || ops["put"] == nil {
			continue
		}
		var op struct {
			GVK gvk `json:"x-kubernetes-group-version-kind"`
		}
		if err := json.Unmarshal(ops["put"], &op); err != nil {
			return v, err
		}
		stored[op.GVK] = true
	}
	var queue []string
	for name, d := range s.Definitions {
		b, _ := json.Marshal(d["x-kubernetes-group-version-kind"])
		var ks []gvk
		_ = json.Unmarshal(b, &ks)
		for _, k := range ks {
			if stored[k] {
				v.Kinds[strings.TrimPrefix(k.Group+"/"+k.Version+"/"+k.Kind, "/")] = short(name)
				queue = append(queue, name)
			}
		}
	}
	queue = append(queue, "io.k8s.apimachinery.pkg.apis.meta.v1.ObjectMeta")
	sort.Strings(queue)
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if _, done := v.Names[short(name)]; done {
			continue
		}
		d, ok := s.Definitions[name]
		if !ok {
			return v, fmt.Errorf("no definition %s", name)
		}
		b, err := json.Marshal(trim(d, func(ref string) { queue = append(queue, ref) }))
		if err != nil {
			return v, err
		}
		n, seen := index[string(b)]
		if !seen {
			n = len(o.Defs)
			index[string(b)] = n
			o.Defs = append(o.Defs, b)
		}
		v.Names[short(name)] = n
	}
	return v, nil
}

// kept are the keywords a check reads (internal/schema, Schema).
var kept = []string{"type", "format", "required", "enum", "x-kubernetes-preserve-unknown-fields", "x-kubernetes-int-or-string"}

func trim(d map[string]any, ref func(string)) map[string]any {
	t := map[string]any{}
	for _, k := range kept {
		if v, ok := d[k]; ok && (k != "format" || v == "int-or-string") {
			t[k] = v
		}
	}
	if v, ok := d["default"]; ok {
		t["default"] = v
	}
	if r, ok := d["$ref"].(string); ok {
		name := strings.TrimPrefix(r, "#/definitions/")
		ref(name)
		t["$ref"] = short(name)
	}
	for _, k := range []string{"items", "additionalProperties"} {
		if m, ok := d[k].(map[string]any); ok {
			t[k] = trim(m, ref)
		}
	}
	if props, ok := d["properties"].(map[string]any); ok {
		m := map[string]any{}
		for _, k := range slices.Sorted(maps.Keys(props)) {
			m[k] = trim(props[k].(map[string]any), ref)
		}
		t["properties"] = m
	}
	return t
}

// short drops what every definition name starts with.
func short(name string) string {
	name = strings.TrimPrefix(name, "io.k8s.")
	name = strings.TrimPrefix(name, "api.")
	return strings.Replace(name, "apimachinery.pkg.", "", 1)
}
