package render

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"

	"sigs.k8s.io/kustomize/api/konfig"
	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/kyaml/filesys"
	"sigs.k8s.io/yaml"

	"github.com/laecet/rasm/v2/internal/cache"
	"github.com/laecet/rasm/v2/internal/model"
)

func kustomizeKey(k json.RawMessage) string {
	return cache.Key("kustomize", k)
}

func (r *Renderer) Kustomize(k8n json.RawMessage) (string, error) {
	r.warnUnpinnedResources(k8n)
	return r.cached(
		func() (string, error) { return kustomizeKey(k8n), nil },
		counters{&r.stats.KustRendered, &r.stats.KustMem, &r.stats.KustDisk},
		func() (string, bool, error) { return r.buildKustomize(k8n) },
	)
}

// kustomization decodes a kustomization and gives it the apiVersion and kind
// it may leave out.
func kustomization(raw json.RawMessage) (map[string]any, error) {
	var kmap map[string]any
	if err := json.Unmarshal(raw, &kmap); err != nil {
		return nil, fmt.Errorf("kustomize: %w", err)
	}
	if _, ok := kmap["apiVersion"]; !ok {
		kmap["apiVersion"] = "kustomize.config.k8s.io/v1beta1"
	}
	if _, ok := kmap["kind"]; !ok {
		kmap["kind"] = "Kustomization"
	}
	return kmap, nil
}

// buildKustomize builds a kustomization as if it sat at the module root; local
// reports whether it read a file of the module, which keeps it off the disk.
func (r *Renderer) buildKustomize(raw json.RawMessage) (out string, local bool, err error) {
	kmap, err := kustomization(raw)
	if err != nil {
		return "", false, err
	}
	body, err := yaml.Marshal(kmap)
	if err != nil {
		return "", false, fmt.Errorf("kustomize: %w", err)
	}
	return r.buildAtRoot(body, nil)
}

// The rendered chart, as the one resource of a chart's kustomization.
const renderedChart = "rendered-chart.yaml"

// overlay builds a chart's kustomization over its rendered output, served
// from memory as the one resource; the rest it reads is the module's.
func (r *Renderer) overlay(c model.Chart, rendered string) (out string, local bool, err error) {
	kmap, err := kustomization(c.Kustomize)
	if err != nil {
		return "", false, fmt.Errorf("chart %s: %w", c.Name, err)
	}
	kmap["resources"] = []string{renderedChart}
	body, err := yaml.Marshal(kmap)
	if err != nil {
		return "", false, fmt.Errorf("chart %s: kustomize: %w", c.Name, err)
	}
	out, local, err = r.buildAtRoot(body, map[string][]byte{renderedChart: []byte(rendered)})
	if err != nil {
		return "", false, fmt.Errorf("chart %s: %w", c.Name, err)
	}
	return out, local, nil
}

// buildAtRoot builds the kustomization body as if it sat at the module
// root, with files served from memory beside it.
func (r *Renderer) buildAtRoot(body []byte, files map[string][]byte) (out string, local bool, err error) {
	dir := r.ModuleRoot
	if dir == "" {
		if dir, err = os.MkdirTemp("", "rasm-kustomize-"); err != nil {
			return "", false, err
		}
		defer os.RemoveAll(dir)
	}
	disk := filesys.MakeFsOnDisk()
	root, _, err := disk.CleanedAbs(dir)
	if err != nil {
		return "", false, fmt.Errorf("kustomize: %w", err)
	}
	vfs := &rootedKustomization{FileSystem: disk, root: root.String(), body: body, files: files}

	opts := krusty.MakeDefaultOptions()
	opts.Reorder = krusty.ReorderOptionLegacy
	res, err := krusty.MakeKustomizer(opts).Run(vfs, root.String())
	if err != nil {
		return "", false, fmt.Errorf("kustomize build: %w", err)
	}
	b, err := res.AsYaml()
	if err != nil {
		return "", false, fmt.Errorf("kustomize yaml: %w", err)
	}
	return string(b), vfs.local.Load(), nil
}

// rootedKustomization serves body as the one kustomization file at root, files
// from memory beside it, and notes whether any other file under root is read.
type rootedKustomization struct {
	filesys.FileSystem
	root  string
	body  []byte
	files map[string][]byte
	local atomic.Bool
}

// inMemory returns the file served from memory at path, if any.
func (v *rootedKustomization) inMemory(path string) ([]byte, bool) {
	if filepath.Dir(path) != v.root {
		return nil, false
	}
	b, ok := v.files[filepath.Base(path)]
	return b, ok
}

func (v *rootedKustomization) ReadFile(path string) ([]byte, error) {
	if filepath.Dir(path) == v.root {
		switch base := filepath.Base(path); {
		case base == konfig.DefaultKustomizationFileName():
			return v.body, nil
		case isKustomizationName(base):
			return nil, fmt.Errorf("%s: %w", path, fs.ErrNotExist)
		}
	}
	if b, ok := v.inMemory(path); ok {
		return b, nil
	}
	if path == v.root || strings.HasPrefix(path, v.root+string(filepath.Separator)) {
		v.local.Store(true)
	}
	return v.FileSystem.ReadFile(path)
}

func (v *rootedKustomization) Exists(path string) bool {
	if _, ok := v.inMemory(path); ok {
		return true
	}
	return v.FileSystem.Exists(path)
}

func (v *rootedKustomization) IsDir(path string) bool {
	if _, ok := v.inMemory(path); ok {
		return false
	}
	return v.FileSystem.IsDir(path)
}

func (v *rootedKustomization) CleanedAbs(path string) (filesys.ConfirmedDir, string, error) {
	if filepath.Dir(path) == v.root && filepath.Base(path) == konfig.DefaultKustomizationFileName() {
		return filesys.ConfirmedDir(v.root), filepath.Base(path), nil
	}
	if _, ok := v.inMemory(path); ok {
		return filesys.ConfirmedDir(v.root), filepath.Base(path), nil
	}
	return v.FileSystem.CleanedAbs(path)
}

func isKustomizationName(base string) bool {
	for _, n := range konfig.RecognizedKustomizationFileNames() {
		if base == n {
			return true
		}
	}
	return false
}

// warnUnpinnedResources fires once per remote resource that tracks a branch
// or no ref: its build is cached by the kustomization's text and sticks.
func (r *Renderer) warnUnpinnedResources(k8n json.RawMessage) {
	var k struct {
		Resources []string `json:"resources"`
	}
	if json.Unmarshal(k8n, &k) != nil {
		return
	}
	for _, res := range k.Resources {
		ref, remote := remoteRef(res)
		if !remote || (ref != "" && (model.ChartGit{Ref: ref}).PinnedRef()) {
			continue
		}
		r.mu.Lock()
		seen := r.warned["kustomize\x00"+res]
		r.warned["kustomize\x00"+res] = true
		r.mu.Unlock()
		if seen {
			continue
		}
		what := fmt.Sprintf("tracks ref %q, which is not a tag or commit", ref)
		if ref == "" {
			what = "names no ref"
		}
		r.warn(fmt.Sprintf("kustomize resource %s %s; the build is cached indefinitely and will not follow upstream", res, what))
	}
}

// fileURLRef returns the ref a manifest URL is fetched at, from its path
// segments (host first), on the hosts whose layout is known; "" elsewhere.
func fileURLRef(seg []string) string {
	at := func(i int) string {
		if i < len(seg) {
			return seg[i]
		}
		return ""
	}
	switch {
	case seg[0] == "raw.githubusercontent.com":
		// <org>/<repo>/<ref>/..., or <org>/<repo>/refs/heads/<branch>/...
		if at(3) == "refs" {
			return at(5)
		}
		return at(3)
	case seg[0] == "github.com" && at(3) == "releases" && at(4) == "latest":
		return "latest" // releases/latest/download/<asset>
	case seg[0] == "github.com" && at(3) == "releases" && at(4) == "download":
		return at(5) // releases/download/<tag>/<asset>
	case seg[0] == "github.com" && at(3) == "raw":
		// raw/<ref>/..., or raw/refs/heads|tags/<ref>/... as the Raw button gives
		if at(4) == "refs" {
			return at(6)
		}
		return at(4)
	case seg[0] == "bitbucket.org" && at(3) == "raw":
		return at(4)
	}
	// GitLab, self-hosted included: <group>/.../<repo>/-/raw/<ref>/...
	for i := 1; i+2 < len(seg); i++ {
		if seg[i] == "-" && seg[i+1] == "raw" {
			return seg[i+2]
		}
	}
	return ""
}

// remoteRef reports whether a kustomize resource is a remote git repository
// and, if so, the ref it pins (query parameter ref or version).
func remoteRef(res string) (ref string, remote bool) {
	bare := res
	if i := strings.Index(bare, "://"); i >= 0 {
		bare = bare[i+3:]
	}
	// A URL to one manifest file is fetched as that file; its ref is judged
	// like a repository's where the host's layout says which part it is.
	if strings.HasPrefix(res, "https://") || strings.HasPrefix(res, "http://") {
		p := bare
		if i := strings.IndexAny(p, "?#"); i >= 0 {
			p = p[:i]
		}
		switch strings.ToLower(path.Ext(p)) {
		case ".yaml", ".yml", ".json":
			ref := fileURLRef(strings.Split(p, "/"))
			return ref, ref != ""
		}
	}
	repo := strings.HasPrefix(res, "git::") || strings.HasPrefix(res, "ssh://") ||
		strings.HasPrefix(res, "git@") || strings.HasPrefix(bare, "github.com/") ||
		strings.HasPrefix(bare, "gitlab.com/") || strings.HasPrefix(bare, "bitbucket.org/") ||
		strings.Contains(bare, "//") || strings.Contains(res, ".git")
	if !repo {
		return "", false
	}
	if i := strings.Index(res, "?"); i >= 0 {
		q, err := url.ParseQuery(res[i+1:])
		if err == nil {
			if v := q.Get("ref"); v != "" {
				return v, true
			}
			return q.Get("version"), true
		}
	}
	return "", true
}
