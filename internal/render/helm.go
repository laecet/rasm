package render

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/registry"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/repo"

	"github.com/laecet/rasm/v2/internal/cache"
	"github.com/laecet/rasm/v2/internal/model"
)

// helmKey keys a render by its inputs. A chart read from local files, by
// `path` or found under --charts, is keyed by those files' contents too.
func (r *Renderer) helmKey(c model.Chart) (string, error) {
	src := c.SourceID()
	if p, ok := r.localChart(&c); ok {
		sum, err := r.hashChart(p)
		if err != nil {
			return "", fmt.Errorf("chart %s: %w", c.Name, err)
		}
		src = "local\x00" + p + "\x00" + sum
	}
	return cache.Key("helm",
		[]byte(c.Name), []byte(c.Version), []byte(src), []byte(c.Release),
		[]byte(c.Namespace), []byte(c.KubeVersion),
		[]byte(strings.Join(c.APIVersions, "\x00")), c.Values, c.Kustomize,
	), nil
}

// localChart returns the chart's location on disk when it is not fetched.
func (r *Renderer) localChart(c *model.Chart) (string, bool) {
	switch {
	case c.Path != "":
		return filepath.Join(r.ModuleRoot, filepath.FromSlash(c.Path)), true
	case c.URL != "" || c.Git != nil:
		return "", false
	}
	return r.inChartDirs(c)
}

func (r *Renderer) inChartDirs(c *model.Chart) (string, bool) {
	for _, d := range r.ChartDirs {
		for _, cand := range []string{
			filepath.Join(d, c.Name, "vendor", c.Version, c.Name),
			filepath.Join(d, c.Name, "vendor", c.Version, c.Name+"-"+c.Version+".tgz"),
			filepath.Join(d, c.Name+"-"+c.Version+".tgz"),
			filepath.Join(d, c.Name),
		} {
			if _, err := os.Stat(cand); err == nil {
				return cand, true
			}
		}
	}
	return "", false
}

// hashChart hashes a chart archive, or every file under a chart directory
// with its relative path, once per renderer.
func (r *Renderer) hashChart(p string) (string, error) {
	r.mu.Lock()
	e, ok := r.hashes[p]
	if !ok {
		e = &hashEntry{}
		r.hashes[p] = e
	}
	r.mu.Unlock()
	e.once.Do(func() { e.sum, e.err = hashTree(p) })
	return e.sum, e.err
}

func hashTree(root string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00", filepath.ToSlash(rel))
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		n, err := io.Copy(h, f)
		fmt.Fprintf(h, "\x00%d\x00", n)
		return err
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// resolveChart loads the chart anew on every call, since Helm's install
// mutates it (docs/design.md, "Rendering details"); locating it is done once.
func (r *Renderer) resolveChart(c *model.Chart) (*chart.Chart, error) {
	ck := c.SourceID()
	r.mu.Lock()
	e, ok := r.charts[ck]
	if !ok {
		e = &chartEntry{}
		r.charts[ck] = e
	}
	r.mu.Unlock()

	e.once.Do(func() { e.path, e.err = r.locate(c) })
	if e.err != nil {
		return nil, e.err
	}
	ch, err := loader.Load(e.path)
	if err != nil {
		return nil, fmt.Errorf("load chart %s: %w", e.path, err)
	}
	return ch, nil
}

// CRDKind is the kind of the objects HoldsCRDs looks for.
const CRDKind = "CustomResourceDefinition"

// HoldsCRDs reports whether the chart or a dependency holds a CRD: a file
// under crds/, or a template or other file that names the kind.
func (r *Renderer) HoldsCRDs(c model.Chart) (bool, error) {
	ch, err := r.resolveChart(&c)
	if err != nil {
		return false, err
	}
	return holdsCRDs(ch), nil
}

func holdsCRDs(ch *chart.Chart) bool {
	// Its own crds/ and those of every chart it depends on.
	if len(ch.CRDObjects()) > 0 {
		return true
	}
	for _, files := range [][]*chart.File{ch.Templates, ch.Files} {
		for _, f := range files {
			if bytes.Contains(f.Data, []byte(CRDKind)) {
				return true
			}
		}
	}
	return slices.ContainsFunc(ch.Dependencies(), holdsCRDs)
}

// locate turns a chart source into a path on disk, fetching if necessary.
func (r *Renderer) locate(c *model.Chart) (string, error) {
	switch {
	case c.Path != "":
		return filepath.Join(r.ModuleRoot, filepath.FromSlash(c.Path)), nil
	case c.URL != "":
		return r.fetchURL(c)
	case c.Git != nil:
		if !c.Git.PinnedRef() {
			r.warnUnpinned(c)
		}
		return r.fetchGit(c)
	}
	if p, ok := r.inChartDirs(c); ok {
		return p, nil
	}
	return r.pull(c)
}

// warnUnpinned fires once per chart: a branch ref is cached like any other, so
// the first fetch is served forever until `rasm cache clear`.
func (r *Renderer) warnUnpinned(c *model.Chart) {
	k := c.SourceID()
	r.mu.Lock()
	seen := r.warned[k]
	r.warned[k] = true
	r.mu.Unlock()
	if !seen {
		r.warn(fmt.Sprintf("chart %s tracks git ref %q, which is not a tag or commit; "+
			"the fetch is cached indefinitely and will not follow upstream", c.Name, c.Git.Ref))
	}
}

// pull caches chart tarballs by name and version, immutable for a pinned
// version and so kept even under --no-cache.
func (r *Renderer) pull(c *model.Chart) (string, error) {
	dir, err := r.chartDir()
	if err != nil {
		return "", err
	}
	dest := filepath.Join(dir, fmt.Sprintf("%s-%s-%s.tgz", c.Name, c.Version, shortHash(c.Repo)))
	if _, err := os.Stat(dest); err == nil {
		return dest, nil
	}
	// Helm writes <name>-<version>.tgz into DestDir: a private directory per
	// pull keeps two charts of one name and version, or two processes, apart.
	tmp, err := os.MkdirTemp(dir, ".pull-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	settings := cli.New()
	pull := action.NewPullWithOpts(action.WithConfig(&action.Configuration{}))
	pull.Settings = settings
	pull.Version = c.Version
	pull.DestDir = tmp
	pull.Untar = false

	// OCI registries take the chart as a full reference; RepoURL is for classic
	// HTTP repos only and makes the fetch fail with "invalid reference".
	arg := c.Name
	if strings.HasPrefix(c.Repo, "oci://") {
		// The logins of `helm registry login`, or $HELM_REGISTRY_CONFIG.
		rc, err := registry.NewClient(registry.ClientOptCredentialsFile(settings.RegistryConfig))
		if err != nil {
			return "", fmt.Errorf("oci registry client: %w", err)
		}
		pull.SetRegistryClient(rc)
		arg = strings.TrimSuffix(c.Repo, "/") + "/" + c.Name
	} else {
		pull.RepoURL = c.Repo
		if e := repoEntry(settings.RepositoryConfig, c.Repo); e != nil {
			pull.Username, pull.Password = e.Username, e.Password
			pull.CaFile, pull.CertFile, pull.KeyFile = e.CAFile, e.CertFile, e.KeyFile
			pull.InsecureSkipTLSverify, pull.PassCredentialsAll = e.InsecureSkipTLSverify, e.PassCredentialsAll
		}
	}

	if _, err := pull.Run(arg); err != nil {
		return "", fmt.Errorf("pull %s %s from %s: %w", c.Name, c.Version, c.Repo, err)
	}
	got, err := filepath.Glob(filepath.Join(tmp, "*.tgz"))
	if err != nil || len(got) != 1 {
		return "", fmt.Errorf("pull %s %s from %s: want one chart archive, found %d", c.Name, c.Version, c.Repo, len(got))
	}
	if err := os.Rename(got[0], dest); err != nil {
		return "", fmt.Errorf("pull %s: %w", c.Name, err)
	}
	return dest, nil
}

func (r *Renderer) Helm(c model.Chart) (string, error) {
	return r.cached(
		func() (string, error) { return r.helmKey(c) },
		counters{&r.stats.HelmRendered, &r.stats.HelmMem, &r.stats.HelmDisk},
		func() (string, bool, error) { return r.renderHelm(c) },
	)
}

// renderHelm renders the chart and builds its kustomization, if any, over
// the result. local reports whether that build read any file of the module.
func (r *Renderer) renderHelm(c model.Chart) (out string, local bool, err error) {
	ch, err := r.resolveChart(&c)
	if err != nil {
		return "", false, err
	}

	var vals map[string]any
	if err := json.Unmarshal(c.Values, &vals); err != nil {
		return "", false, fmt.Errorf("values: %w", err)
	}
	if vals == nil {
		vals = map[string]any{}
	}

	cfg := &action.Configuration{}
	a := action.NewInstall(cfg)
	a.DryRun = true
	a.ClientOnly = true
	a.ReleaseName = c.Release
	a.Namespace = c.Namespace
	a.IncludeCRDs = true
	kv, err := chartutil.ParseKubeVersion(c.KubeVersion)
	if err != nil {
		return "", false, fmt.Errorf("kubernetesVersion %q: %w", c.KubeVersion, err)
	}
	a.KubeVersion = kv
	a.APIVersions = chartutil.VersionSet(c.APIVersions)

	rel, err := a.Run(ch, vals)
	if err != nil {
		return "", false, fmt.Errorf("helm render %s: %w", c.Name, err)
	}

	out = rel.Manifest
	for _, hk := range rel.Hooks {
		// Test hooks are left out, as `helm template --skip-tests` does:
		// Argo CD ignores them, and their random suffixes churn the output.
		if isTestHook(hk) {
			continue
		}
		out += "\n---\n" + hk.Manifest
	}
	if c.Kustomize == nil {
		return out, false, nil
	}
	return r.overlay(c, out)
}

func isTestHook(hk *release.Hook) bool {
	for _, ev := range hk.Events {
		if ev == release.HookTest {
			return true
		}
	}
	return false
}

// repoEntry is the entry of Helm's repositories.yaml whose URL is repoURL,
// with its login and TLS files; nil when Helm does not know the repository.
func repoEntry(repositoriesFile, repoURL string) *repo.Entry {
	f, err := repo.LoadFile(repositoriesFile)
	if err != nil {
		return nil
	}
	want := strings.TrimSuffix(repoURL, "/")
	for _, e := range f.Repositories {
		if strings.TrimSuffix(e.URL, "/") == want {
			return e
		}
	}
	return nil
}
