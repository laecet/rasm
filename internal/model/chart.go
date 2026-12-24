package model

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/laecet/rasm/v2/internal/safepath"
)

type ChartGit struct {
	URL  string `json:"url"`
	Ref  string `json:"ref"`
	Path string `json:"path"`
}

type Chart struct {
	Name      string          `json:"name"`
	Version   string          `json:"version"`
	Repo      string          `json:"repo"`
	URL       string          `json:"url"`
	Git       *ChartGit       `json:"git"`
	Path      string          `json:"path"`
	Release   string          `json:"release"`
	Namespace string          `json:"namespace"`
	Values    json.RawMessage `json:"values"`
	// A kustomization built over the rendered chart, which is its one
	// resource. Nil when the chart declares none.
	Kustomize json.RawMessage `json:"kustomize,omitempty"`

	KubeVersion string   `json:"-"`
	APIVersions []string `json:"-"`
}

// SourceID identifies where a chart's bytes come from. It keys both the
// in-process chart memo and the on-disk artifact cache, and feeds the render
// key, so switching source without touching values still invalidates.
func (c Chart) SourceID() string {
	switch {
	case c.Path != "":
		return "path\x00" + c.Path
	case c.URL != "":
		return "url\x00" + c.URL
	case c.Git != nil:
		return "git\x00" + c.Git.URL + "\x00" + c.Git.Ref + "\x00" + c.Git.Path
	default:
		return "repo\x00" + c.Repo + "\x00" + c.Name + "\x00" + c.Version
	}
}

// Source names a chart by name, version and origin, as in
// "cilium 1.20.1 (https://helm.cilium.io)". The CRD lock records it, so
// its form must not change.
func (c Chart) Source() string {
	from := ""
	switch {
	case c.Git != nil:
		from = fmt.Sprintf("git %s@%s %s", c.Git.URL, c.Git.Ref, c.Git.Path)
	case c.URL != "":
		from = c.URL
	case c.Repo != "":
		from = c.Repo
	case c.Path != "":
		from = c.Path
	}
	s := c.Name
	if c.Version != "" {
		s += " " + c.Version
	}
	return s + " (" + from + ")"
}

// PinnedRef reports whether a git ref is immutable. A branch name is not: the
// artifact cache would serve the first fetch forever.
func (g ChartGit) PinnedRef() bool {
	if len(g.Ref) == 40 {
		if _, err := hex.DecodeString(g.Ref); err == nil {
			return true
		}
	}
	return semverish.MatchString(g.Ref)
}

var semverish = regexp.MustCompile(`^v?[0-9]+\.[0-9]+(\.[0-9]+)?([-+][0-9A-Za-z.\-]+)?$`)

// validateChartSource enforces exactly one source and the per-source
// requirements. Version is only meaningful for repo/oci lookups; for the other
// sources the archive, ref or files on disk are themselves the pin.
func validateChartSource(n int, c *Chart, moduleRoot string) error {
	set := []string{}
	if c.Repo != "" {
		set = append(set, "repo")
	}
	if c.URL != "" {
		set = append(set, "url")
	}
	if c.Git != nil {
		set = append(set, "git")
	}
	if c.Path != "" {
		set = append(set, "path")
	}
	switch len(set) {
	case 1:
	case 0:
		return fmt.Errorf("charts[%d] (%s): needs exactly one source; set one of `repo`, `url`, `git` or `path`", n, c.Name)
	default:
		return fmt.Errorf("charts[%d] (%s): sources %s are mutually exclusive; set exactly one", n, c.Name, strings.Join(set, ", "))
	}

	for field, raw := range map[string]string{"repo": c.Repo, "url": c.URL} {
		if err := NoCredentials(raw); err != nil {
			return fmt.Errorf("charts[%d] (%s): `%s`: %w", n, c.Name, field, err)
		}
	}
	if c.Git != nil {
		if err := NoCredentials(c.Git.URL); err != nil {
			return fmt.Errorf("charts[%d] (%s): `git.url`: %w", n, c.Name, err)
		}
	}
	switch set[0] {
	case "repo":
		if c.Version == "" {
			return fmt.Errorf("charts[%d] (%s): `version` is required with `repo`", n, c.Name)
		}
		if !strings.HasPrefix(c.Repo, "oci://") && !strings.HasPrefix(c.Repo, "http://") && !strings.HasPrefix(c.Repo, "https://") {
			return fmt.Errorf("charts[%d] (%s): `repo` %q must start with https://, http:// or oci://", n, c.Name, c.Repo)
		}
	case "url":
		if !strings.HasPrefix(c.URL, "http://") && !strings.HasPrefix(c.URL, "https://") {
			return fmt.Errorf("charts[%d] (%s): `url` %q must start with https:// or http://", n, c.Name, c.URL)
		}
	case "git":
		if c.Git.URL == "" {
			return fmt.Errorf("charts[%d] (%s): `git.url` is required", n, c.Name)
		}
		if c.Git.Ref == "" {
			return fmt.Errorf("charts[%d] (%s): `git.ref` is required; pin a tag or commit so renders are reproducible", n, c.Name)
		}
		if safepath.HasParent(filepath.ToSlash(c.Git.Path)) {
			return fmt.Errorf("charts[%d] (%s): `git.path` %q must not contain %q", n, c.Name, c.Git.Path, "..")
		}
	case "path":
		if filepath.IsAbs(c.Path) {
			return fmt.Errorf("charts[%d] (%s): `path` %q must be relative to the module root, not absolute", n, c.Name, c.Path)
		}
		if safepath.HasParent(filepath.ToSlash(c.Path)) {
			return fmt.Errorf("charts[%d] (%s): `path` %q must not contain %q", n, c.Name, c.Path, "..")
		}
		if _, err := os.Stat(filepath.Join(moduleRoot, c.Path)); err != nil {
			return fmt.Errorf("charts[%d] (%s): `path` %q not found under the module root", n, c.Name, c.Path)
		}
	}
	return nil
}

// Kustomization keys that add objects to a build. A chart may not set them:
// rasm injects the rendered chart as the sole resource. `crds` stays allowed;
// it adds no object, only the merge keys a strategic patch of a CRD type needs.
var chartKustomizeTreeFields = []string{
	"resources", "bases", "components", "helmCharts", "helmChartInflationGenerator",
	"configMapGenerator", "secretGenerator", "generators",
}

func validateChartKustomize(n int, c *Chart) error {
	if len(c.Kustomize) == 0 || string(c.Kustomize) == "null" {
		c.Kustomize = nil
		return nil
	}
	var k map[string]json.RawMessage
	if err := json.Unmarshal(c.Kustomize, &k); err != nil {
		return fmt.Errorf("charts[%d] (%s): `kustomize`: %w", n, c.Name, err)
	}
	for _, field := range chartKustomizeTreeFields {
		if len(k[field]) == 0 {
			continue
		}
		if field == "resources" {
			return fmt.Errorf("charts[%d] (%s): `kustomize.resources` is rasm's to set: the rendered chart is the one resource", n, c.Name)
		}
		return fmt.Errorf("charts[%d] (%s): `kustomize.%s` is not allowed: the rendered chart is the one resource", n, c.Name, field)
	}
	return nil
}

// localChartsExist reports whether every `path` chart of a cached instance is
// still on disk; when one is gone the instance is evaluated again, which
// reports it.
func localChartsExist(moduleRoot string, inst Instance) bool {
	for _, c := range inst.Charts {
		if c.Path == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(moduleRoot, filepath.FromSlash(c.Path))); err != nil {
			return false
		}
	}
	return true
}

// restoreCharts refills the chart fields that are not serialised into the
// evaluation cache because they derive from the cluster.
func restoreCharts(inst *Instance) {
	for i := range inst.Charts {
		inst.Charts[i].KubeVersion = inst.Cluster.KubernetesVersion
		inst.Charts[i].APIVersions = inst.Cluster.APIVersions
	}
}

// NoCredentials rejects a source that carries a login in its URL. A fleet is
// committed, so a token there is a leak, and it would also land in cache
// keys, the lock file and error messages. An ssh user (git@host) is fine;
// a password, or any userinfo on an http(s) or oci URL, is not. Logins
// belong to git, `helm repo add` or `helm registry login`.
func NoCredentials(raw string) error {
	if raw == "" || !strings.Contains(raw, "@") {
		return nil
	}
	s := strings.TrimPrefix(raw, "git::")
	u, err := url.Parse(s)
	if err != nil || u.User == nil { // scp-like git@host:path is no URL and has no password
		return nil
	}
	if _, hasPassword := u.User.Password(); hasPassword {
		return fmt.Errorf("%q carries a password; keep it out of the fleet (git, `helm repo add` or `helm registry login` hold logins)", redact(u))
	}
	switch u.Scheme {
	case "http", "https", "oci":
		return fmt.Errorf("%q carries a login in the URL; keep it out of the fleet (git, `helm repo add` or `helm registry login` hold logins)", redact(u))
	}
	return nil
}

func redact(u *url.URL) string {
	c := *u
	c.User = url.User("…")
	return c.String()
}
