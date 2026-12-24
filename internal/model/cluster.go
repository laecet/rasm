package model

import (
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"helm.sh/helm/v3/pkg/chartutil"

	"cuelang.org/go/cue"

	"github.com/laecet/rasm/v2/internal/safepath"
)

type Cluster struct {
	Name           string `json:"name"`
	Path           string `json:"path"`
	RepoURL        string `json:"repoURL"`
	Project        string `json:"project"`
	TargetRevision string `json:"targetRevision"`

	KubernetesVersion string   `json:"kubernetesVersion"`
	APIVersions       []string `json:"apiVersions"`
	// Applications is false when rasm writes no Argo CD Applications for the
	// cluster; nil means it does.
	Applications *bool `json:"applications,omitempty"`

	// Overrides for the root Application; nil when the cluster declares
	// none, in which case no root Application is written.
	Application json.RawMessage `json:"application,omitempty"`

	// Fields holds every concrete scalar field of the cluster, one level of
	// nesting included as "a.b" (environment.name, say), for --select.
	// Lists and the waves, parameters and application fields are left out.
	Fields map[string]string `json:"fields"`
}

// HasRootApplication reports whether the cluster asked for an app-of-apps.
// A cached evaluation written before `omitempty` holds JSON null for none.
func (c Cluster) HasRootApplication() bool {
	return len(c.Application) > 0 && string(c.Application) != "null"
}

// WritesApplications reports whether rasm writes Argo CD Applications for the
// cluster.
func (c Cluster) WritesApplications() bool { return c.Applications == nil || *c.Applications }

// RootApplicationName is the name of the cluster's root Application: the
// cluster's, unless its `application` overrides metadata.name.
func (c Cluster) RootApplicationName() string {
	if name := applicationNameIn(c.Application); name != "" {
		return name
	}
	return c.Name
}

// applicationNameIn returns metadata.name of an `application` value, or "".
func applicationNameIn(application json.RawMessage) string {
	var over struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
	}
	if len(application) == 0 || json.Unmarshal(application, &over) != nil {
		return ""
	}
	return over.Metadata.Name
}

func validatePath(name, p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("cluster %q: `path` is required (it determines the output directory under deploy/)", name)
	}
	if strings.HasPrefix(p, "/") || filepath.IsAbs(p) {
		return "", fmt.Errorf("cluster %q: `path` %q must be relative, not absolute", name, p)
	}
	if safepath.HasParent(p) {
		return "", fmt.Errorf("cluster %q: `path` %q must not contain %q", name, p, "..")
	}
	c := path.Clean(p)
	if c == "." {
		return "", fmt.Errorf("cluster %q: `path` %q resolves to the deploy root", name, p)
	}
	return c, nil
}

// validateKubernetesVersion rejects an empty or unparseable version. A wrong
// version is silent: charts gate features on semverCompare against it, so the
// only symptom is a field quietly missing from the rendered output.
func validateKubernetesVersion(name, v string) error {
	if v == "" {
		return fmt.Errorf("cluster %q: `kubernetesVersion` is required (Helm charts gate features on it via .Capabilities.KubeVersion); set it per cluster or fleet-wide, e.g. `kubernetesVersion: string | *\"v1.36.2\"`", name)
	}
	if _, err := chartutil.ParseKubeVersion(v); err != nil {
		return fmt.Errorf("cluster %q: `kubernetesVersion` %q is not a valid semantic version: %w", name, v, err)
	}
	return nil
}

func validateApplications(cl Cluster) error {
	switch {
	case !cl.WritesApplications() && cl.HasRootApplication():
		return fmt.Errorf("cluster %q: `application` asks for a root Application, but `applications: false` writes none; remove one of them", cl.Name)
	case cl.WritesApplications() && cl.RepoURL == "":
		return fmt.Errorf("cluster %q: `repoURL` is required (it is written into every Argo CD Application's spec.source.repoURL); set it per cluster or fleet-wide, e.g. `clusters: [_]: repoURL: \"https://github.com/you/fleet\"`, or set `applications: false` if Argo CD does not sync the cluster", cl.Name)
	}
	return nil
}

// clusterFields are the parts of a cluster rasm itself reads. Only these are
// decoded: #Cluster is open, and whatever else a fleet carries for its
// components (an environment record with optional or constrained fields) need
// not be concrete for rasm.
var clusterFields = []string{"name", "path", "repoURL", "project", "targetRevision", "kubernetesVersion", "apiVersions", "applications", "application"}

func (ev *evaluator) cluster(cv cue.Value) (Cluster, error) {
	known := ev.ctx.CompileString("{}")
	for _, name := range clusterFields {
		if x := cv.LookupPath(cue.ParsePath(name)); x.Exists() {
			known = known.FillPath(cue.ParsePath(name), x)
		}
	}
	var cl Cluster
	b, err := known.MarshalJSON()
	if err != nil {
		return cl, err
	}
	if err := json.Unmarshal(b, &cl); err != nil {
		return cl, err
	}
	cl.Fields = scalarFields(cv, "", 1)
	return cl, nil
}

// scalarFields flattens the concrete scalar fields of v, descending depth
// levels into structs with dotted keys.
func scalarFields(v cue.Value, prefix string, depth int) map[string]string {
	out := map[string]string{}
	it, err := v.Fields(cue.Concrete(true))
	if err != nil {
		return out
	}
	for it.Next() {
		name := it.Selector().Unquoted()
		if prefix == "" && (name == "waves" || name == "parameters" || name == "application") {
			continue
		}
		key := prefix + name
		x := it.Value()
		switch x.Kind() {
		case cue.StructKind:
			if depth > 0 {
				for k, s := range scalarFields(x, key+".", depth-1) {
					out[k] = s
				}
			}
		case cue.StringKind:
			s, _ := x.String()
			out[key] = s
		case cue.IntKind, cue.FloatKind, cue.NumberKind, cue.BoolKind:
			out[key] = fmt.Sprint(x)
		}
	}
	return out
}
