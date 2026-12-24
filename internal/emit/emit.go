package emit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	yamlv3 "gopkg.in/yaml.v3"
	"sigs.k8s.io/yaml"

	"github.com/laecet/rasm/v2/internal/atomicfile"
	"github.com/laecet/rasm/v2/internal/model"
)

// Paths are keyed by instance, not component: one component may be deployed
// twice on a cluster under two instance names.
// ComponentDir is where an instance's manifests go. slug is the instance's
// path under components/: group/instance when grouped (model.Instance.Slug).
func ComponentDir(base, slug string) string {
	return filepath.Join("deploy", base, "components", slug)
}

// KustomizationPath is where an instance with applicationSource "kustomize"
// gets the kustomization.yaml that makes Argo CD treat its directory as a
// Kustomize app. Resource files sit three levels below, so it cannot collide.
func KustomizationPath(base, slug string) string {
	return filepath.Join(ComponentDir(base, slug), "kustomization.yaml")
}

// Kustomization lists the instance's rendered files, relative to its
// directory, sorted so the file is stable across renders.
func Kustomization(files []string) ([]byte, error) {
	res := append([]string{}, files...)
	for n := range res {
		res[n] = filepath.ToSlash(res[n])
	}
	sort.Strings(res)
	return yaml.Marshal(map[string]any{
		"apiVersion": "kustomize.config.k8s.io/v1beta1",
		"kind":       "Kustomization",
		"resources":  res,
	})
}

func ApplicationPath(base, slug string) string {
	return filepath.Join("deploy", base, "applications", slug+".application.gen.yaml")
}

// GroupApplicationPath is where a group's parent Application goes, beside
// the ungrouped Applications so the root app-of-apps picks it up; its
// children sit in applications/<group>/ below it.
func GroupApplicationPath(base, group string) string {
	return ApplicationPath(base, group)
}

const sep = "\n---\n"

// Doc is one rendered Kubernetes object. Text is the document as the renderer
// produced it, unless rasm had to edit it or take it out of a List.
type Doc struct {
	Kind      string
	Group     string
	Namespace string
	Name      string
	Text      string
}

type docMeta struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
}

func parseDoc(text string) (Doc, error) {
	var m docMeta
	if err := yaml.Unmarshal([]byte(text), &m); err != nil {
		return Doc{}, fmt.Errorf("parse document: %w", err)
	}
	group := ""
	if i := strings.Index(m.APIVersion, "/"); i >= 0 {
		group = m.APIVersion[:i]
	}
	return Doc{
		Kind:      m.Kind,
		Group:     group,
		Namespace: m.Metadata.Namespace,
		Name:      m.Metadata.Name,
		Text:      text,
	}, nil
}

// IsResource reports whether the document declares an object. Helm emits
// comment-only documents (e.g. "# Source: .../crds/foo.yaml"); Parse drops
// them, as normalisation would.
func (d Doc) IsResource() bool { return d.Kind != "" }

// Docs flattens a component's rendered output into individual documents,
// preserving declared order: every chart, then every kustomization, then bare
// resources.
func Docs(inst model.Instance, rendered []string) ([]Doc, error) {
	var docs []Doc
	for _, out := range rendered {
		ds, err := Parse(out)
		if err != nil {
			return nil, err
		}
		docs = append(docs, ds...)
	}
	for _, r := range slices.Concat(inst.Unchecked, inst.Resources) {
		y, err := yaml.JSONToYAML(r)
		if err != nil {
			return nil, fmt.Errorf("resource: %w", err)
		}
		ds, err := Parse(string(y))
		if err != nil {
			return nil, err
		}
		docs = append(docs, ds...)
	}
	return docs, nil
}

// Parse splits a multi-document stream into documents, dropping empty ones
// and replacing a List with its items.
func Parse(stream string) ([]Doc, error) {
	var docs []Doc
	for _, text := range splitDocs(stream) {
		t := strings.TrimSpace(text)
		if t == "" {
			continue
		}
		d, err := parseDoc(t)
		if err != nil {
			return nil, err
		}
		if !d.IsResource() {
			continue
		}
		ds, err := expandList(d)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", d.Kind, d.Name, err)
		}
		docs = append(docs, ds...)
	}
	return docs, nil
}

// expandList returns the items of a List, RoleList and the like, and any other
// object as it is. The canonical pass does the same, by the same rule, but
// only after namespaces and CRD scopes have been worked out.
func expandList(d Doc) ([]Doc, error) {
	if !strings.HasSuffix(d.Kind, "List") {
		return []Doc{d}, nil
	}
	root, err := decodeObject(d.Text)
	if err != nil {
		return nil, err
	}
	items := value(withoutAliases(root), "items")
	if items == nil || items.Kind != yamlv3.SequenceNode {
		return []Doc{d}, nil
	}
	var docs []Doc
	for n, item := range items.Content {
		if item.Tag == "!!null" || len(item.Content) == 0 && item.Kind == yamlv3.MappingNode {
			continue
		}
		text, err := encodeObject(item)
		if err != nil {
			return nil, fmt.Errorf("items[%d]: %w", n, err)
		}
		it, err := parseDoc(text)
		if err != nil {
			return nil, fmt.Errorf("items[%d]: %w", n, err)
		}
		if !it.IsResource() {
			return nil, fmt.Errorf("items[%d]: no kind", n)
		}
		ds, err := expandList(it)
		if err != nil {
			return nil, fmt.Errorf("items[%d]: %w", n, err)
		}
		docs = append(docs, ds...)
	}
	return docs, nil
}

// splitDocs splits a YAML stream at its document markers: a line starting
// with "---" followed by nothing, whitespace or a comment, or content that
// then opens the next document. A "..." line ends a document. CRLF line
// endings are accepted.
func splitDocs(stream string) []string {
	var docs []string
	var cur strings.Builder
	flush := func() {
		docs = append(docs, cur.String())
		cur.Reset()
	}
	for _, line := range strings.Split(strings.ReplaceAll(stream, "\r\n", "\n"), "\n") {
		switch {
		case line == "---" || strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "---\t"):
			flush()
			if rest := strings.TrimSpace(line[3:]); rest != "" && !strings.HasPrefix(rest, "#") {
				cur.WriteString(rest + "\n")
			}
		case strings.TrimRight(line, " \t") == "...":
			flush()
		default:
			cur.WriteString(line + "\n")
		}
	}
	flush()
	return docs
}

// Single concatenates documents into one multi-document stream.
func Single(docs []Doc) []byte {
	if len(docs) == 0 {
		return []byte{}
	}
	parts := make([]string, len(docs))
	for i, d := range docs {
		parts[i] = d.Text
	}
	return []byte(strings.Join(parts, sep) + "\n")
}

// safeSegment makes a path segment filesystem-safe. Kubernetes names forbid
// underscore, so mapping every unsafe byte onto it cannot collide with a legal
// name -- RBAC objects such as "cert-manager:leaderelection" are the realistic
// case. Names and groups are lowercased; kinds keep their case (kindSegment),
// since no two kinds in one directory ever differ only by case.
func safeSegment(s string) string {
	return segment(s, true)
}

func kindSegment(s string) string {
	return segment(s, false)
}

func segment(s string, lower bool) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '.':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			if lower {
				r += 'a' - 'A'
			}
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	if b.Len() == 0 {
		return "_"
	}
	return b.String()
}

// ClusterScoped is the directory of the objects without a namespace.
const ClusterScoped = "_cluster_scoped"

// ResourcePath locates one document within its component directory:
//
//	<namespace|_cluster_scoped>/<name>/<Kind>[.<group>].yaml
//
// Name first, kind last: the files that make up one thing -- its Deployment,
// Service and ServiceAccount -- sit in one directory and next to each other
// in a diff, the way a Helm chart's templates/ reads. Group is present
// whenever the object has one, because kind+namespace+name is not unique: two
// ClusterProviderConfig/default objects differ only by group
// (aws.m.upbound.io and kubernetes.m.crossplane.io).
func ResourcePath(d Doc) string {
	scope := ClusterScoped
	if d.Namespace != "" {
		scope = safeSegment(d.Namespace)
	}
	kind := kindSegment(d.Kind)
	if d.Group != "" {
		kind += "." + safeSegment(d.Group)
	}
	return filepath.Join(scope, safeSegment(d.Name), kind+".yaml")
}

// Split maps each document to its own file. A collision is an error rather
// than a silent overwrite: it would drop a resource from the cluster.
func Split(docs []Doc) (map[string][]byte, error) {
	out := make(map[string][]byte, len(docs))
	owner := make(map[string]Doc, len(docs))
	for _, d := range docs {
		if !d.IsResource() {
			continue
		}
		p := ResourcePath(d)
		if prev, dup := owner[p]; dup {
			return nil, fmt.Errorf("%s/%s and %s/%s both map to %s; this would silently drop one resource",
				prev.Kind, prev.Name, d.Kind, d.Name, p)
		}
		owner[p] = d
		out[p] = []byte(d.Text + "\n")
	}
	return out, nil
}

// revisionAndProject are the cluster's targetRevision and project, with the
// fallbacks rasm supplies: HEAD and default.
func revisionAndProject(cl model.Cluster) (rev, project string) {
	rev, project = cl.TargetRevision, cl.Project
	if rev == "" {
		rev = "HEAD"
	}
	if project == "" {
		project = "default"
	}
	return rev, project
}

// Application renders an instance's Application; recurse has Argo CD read the
// directory tree, which a Kustomize source does not take.
func Application(inst model.Instance, recurse bool) ([]byte, error) {
	rev, project := revisionAndProject(inst.Cluster)
	source := map[string]any{
		"repoURL":        inst.Cluster.RepoURL,
		"path":           filepath.ToSlash(ComponentDir(inst.OutputBase(), inst.Slug())),
		"targetRevision": rev,
	}
	// Without this ArgoCD reads only the top level of the component directory
	// and silently syncs nothing, while still reporting Healthy.
	if recurse {
		source["directory"] = map[string]any{"recurse": true}
	}
	// Named by instance alone: every Application targets in-cluster, so an
	// Argo CD only ever holds its own cluster's children and a cluster prefix
	// would restate the cluster inside itself.
	app := map[string]any{
		"apiVersion": "argoproj.io/v1alpha1",
		"kind":       "Application",
		"metadata": map[string]any{
			"name":      inst.Instance,
			"namespace": "argocd",
			"annotations": map[string]any{
				"argocd.argoproj.io/sync-wave": fmt.Sprintf("%d", inst.SyncWave),
			},
		},
		"spec": map[string]any{
			"destination": map[string]any{"name": "in-cluster", "namespace": inst.Namespace},
			"project":     project,
			"source":      source,
			"syncPolicy": map[string]any{
				"automated":   map[string]any{"prune": false, "selfHeal": true},
				"syncOptions": []any{"CreateNamespace=true", "ServerSideApply=true"},
			},
		},
	}
	return applyOverrides(app, inst.Application)
}

// RootApplicationPath is where a cluster's root Application -- the one whose
// source is the cluster's applications/ directory -- is written:
//
//	deploy/<cluster.path>/<cluster.name>.gen.yaml
//
// Bootstrap tooling applies this one file by hand; everything else follows.
func RootApplicationPath(base, cluster string) string {
	return filepath.Join("deploy", base, cluster+".gen.yaml")
}

// RootApplication renders the app-of-apps for a cluster, when the cluster
// declares `application` (an empty struct is enough). It points Argo CD at the
// directory holding every child Application; the cluster's overrides are
// merged over it like a component's.
func RootApplication(cl model.Cluster) ([]byte, error) {
	return applyOverrides(appOfApps(cl, cl.Name, "applications", nil), cl.Application)
}

// GroupApplication renders the parent Application of a group: the
// app-of-apps for applications/<group>/, syncing at the earliest wave of
// its members so it is applied no later than they would have been. The
// cluster's `application` overrides are merged over it like the root's.
func GroupApplication(cl model.Cluster, group string, wave int) ([]byte, error) {
	ann := map[string]any{"argocd.argoproj.io/sync-wave": fmt.Sprintf("%d", wave)}
	over, err := parseOverrides(cl.Application)
	if err != nil {
		return nil, err
	}
	// The root's name override is the root's alone: every group taking it
	// would give the cluster several Applications of one name.
	if md, ok := over["metadata"].(map[string]any); ok {
		delete(md, "name")
	}
	return mergeOverrides(appOfApps(cl, group, filepath.Join("applications", group), ann), over)
}

// appOfApps is an Application whose source is a directory of Applications
// under the cluster's tree.
func appOfApps(cl model.Cluster, name, dir string, annotations map[string]any) map[string]any {
	rev, project := revisionAndProject(cl)
	md := map[string]any{
		"name":      name,
		"namespace": "argocd",
	}
	if len(annotations) > 0 {
		md["annotations"] = annotations
	}
	return map[string]any{
		"apiVersion": "argoproj.io/v1alpha1",
		"kind":       "Application",
		"metadata":   md,
		"spec": map[string]any{
			"destination": map[string]any{"name": "in-cluster", "namespace": "argocd"},
			"project":     project,
			"source": map[string]any{
				"repoURL":        cl.RepoURL,
				"path":           filepath.ToSlash(filepath.Join("deploy", cl.Path, dir)),
				"targetRevision": rev,
			},
			"syncPolicy": map[string]any{
				"automated": map[string]any{"prune": false, "selfHeal": true},
			},
		},
	}
}

func applyOverrides(app map[string]any, overrides json.RawMessage) ([]byte, error) {
	over, err := parseOverrides(overrides)
	if err != nil {
		return nil, err
	}
	return mergeOverrides(app, over)
}

// parseOverrides decodes an `application` value; none is an empty map.
func parseOverrides(overrides json.RawMessage) (map[string]any, error) {
	var over map[string]any
	if len(overrides) > 0 {
		// yaml rather than json so numbers stay integers; JSON is YAML.
		if err := yamlv3.Unmarshal(overrides, &over); err != nil {
			return nil, fmt.Errorf("application: %w", err)
		}
	}
	return over, nil
}

func mergeOverrides(app, over map[string]any) ([]byte, error) {
	if len(over) > 0 {
		if err := checkTypes(app, over, ""); err != nil {
			return nil, fmt.Errorf("application: %w", err)
		}
		app = merge(app, over)
	}
	return encodeApplication(app)
}

// encodeApplication writes an Application with yaml.v3, four-space indent and
// sequences indented; manifests go through kustomize's two-space form instead.
func encodeApplication(app map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yamlv3.NewEncoder(&buf)
	enc.SetIndent(4)
	if err := enc.Encode(app); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// checkTypes rejects an override that replaces a scalar rasm sets with a
// scalar of another type, prune: "false" for prune: false, which Argo CD
// would reject or misread.
func checkTypes(base, over map[string]any, path string) error {
	for k, v := range over {
		at := k
		if path != "" {
			at = path + "." + k
		}
		switch b := base[k].(type) {
		case map[string]any:
			if om, ok := v.(map[string]any); ok {
				if err := checkTypes(b, om, at); err != nil {
					return err
				}
			}
		case bool, string, int:
			if v != nil && fmt.Sprintf("%T", v) != fmt.Sprintf("%T", b) {
				return fmt.Errorf("%s: want a %T like %v, got %T %v", at, b, b, v, v)
			}
		}
	}
	return nil
}

// merge deep-merges over into base: maps merge key by key, everything else
// (lists included) is replaced by over's value.
func merge(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		if bm, ok := out[k].(map[string]any); ok {
			if om, ok := v.(map[string]any); ok {
				out[k] = merge(bm, om)
				continue
			}
		}
		out[k] = v
	}
	return out
}

func Write(outRoot, rel string, data []byte) error {
	return atomicfile.WriteFile(filepath.Join(outRoot, rel), data, 0o644)
}
