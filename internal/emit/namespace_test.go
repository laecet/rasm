package emit

import (
	"slices"
	"strings"
	"testing"

	yamlv3 "gopkg.in/yaml.v3"
	"sigs.k8s.io/kustomize/kyaml/openapi"
	"sigs.k8s.io/kustomize/kyaml/yaml"
)

// A namespaced object that names no namespace gets the instance's; cluster
// kinds, unknown kinds and objects with a namespace of their own keep theirs.
func TestWithNamespaceFillsOnlyNamespacedObjects(t *testing.T) {
	stream := `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: widgets.a.io}
spec: {group: a.io, scope: Namespaced, names: {kind: Widget}}
---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: gizmos.a.io}
spec: {group: a.io, scope: Cluster, names: {kind: Gizmo}}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
---
apiVersion: v1
kind: Service
metadata: {name: web, namespace: other}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: reader}
---
apiVersion: v1
kind: Namespace
metadata: {name: app}
---
apiVersion: a.io/v1
kind: Widget
metadata: {name: w}
---
apiVersion: a.io/v1
kind: Gizmo
metadata: {name: g}
---
apiVersion: b.io/v1
kind: Unknown
metadata: {name: u}
---
apiVersion: resource.k8s.io/v1
kind: ResourceClaim
metadata: {name: claim}
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicy
metadata: {name: policy}
`
	docs, err := Parse(stream)
	if err != nil {
		t.Fatal(err)
	}
	docs, unknown, err := WithNamespace(docs, "app", CRDScopes(docs))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(unknown, []string{"b.io/Unknown"}) {
		t.Errorf("unknown kinds %q, want [b.io/Unknown]", unknown)
	}
	want := map[string]string{
		"CustomResourceDefinition/widgets.a.io": "", "CustomResourceDefinition/gizmos.a.io": "",
		"Deployment/web": "app", "Service/web": "other", "ClusterRole/reader": "", "Namespace/app": "",
		"Widget/w": "app", "Gizmo/g": "", "Unknown/u": "",
		"ResourceClaim/claim": "app", "ValidatingAdmissionPolicy/policy": "",
	}
	for _, d := range docs {
		key := d.Kind + "/" + d.Name
		if got, ok := want[key]; !ok || d.Namespace != got {
			t.Errorf("%s: namespace %q, want %q", key, d.Namespace, got)
		}
		if d.Namespace == "app" && !strings.Contains(d.Text, "namespace: app") {
			t.Errorf("%s: the text does not carry the namespace:\n%s", key, d.Text)
		}
	}
}

func namespacedDocs(t *testing.T, stream string) []Doc {
	t.Helper()
	docs, err := Parse(stream)
	if err != nil {
		t.Fatal(err)
	}
	docs, unknown, err := WithNamespace(docs, "app", CRDScopes(docs))
	if err != nil {
		t.Fatal(err)
	}
	if len(unknown) != 0 {
		t.Errorf("unknown kinds %q, want none", unknown)
	}
	return docs
}

// Filling in a namespace changes no multi-line value: not its final newline,
// not a leading blank line.
func TestWithNamespaceKeepsMultilineValues(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"final newline":      {"  id: |\n    KEY\n    END", "KEY\nEND\n"},
		"no final newline":   {"  id: |-\n    KEY\n    END", "KEY\nEND"},
		"leading blank line": {"  id: |2\n\n    a\n    b\n  z: end", "\na\nb\n"},
		"folded":             {"  id: >\n    a\n    b\n\n    c", "a b\nc\n"},
	} {
		docs := namespacedDocs(t, "apiVersion: v1\nkind: Secret\nmetadata:\n  name: s\nstringData:\n"+c.body+"\n")
		var got struct {
			StringData map[string]string `yaml:"stringData"`
		}
		if err := yamlv3.Unmarshal(Single(docs), &got); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.StringData["id"] != c.want {
			t.Errorf("%s: %q, want %q", name, got.StringData["id"], c.want)
		}
	}
}

// A namespace key that is there but empty is set, not repeated.
func TestWithNamespaceFillsAnEmptyNamespace(t *testing.T) {
	for _, empty := range []string{`""`, "", "null"} {
		docs := namespacedDocs(t, "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  namespace: "+empty+"\n  name: c\n")
		if n := strings.Count(docs[0].Text, "namespace:"); n != 1 || !strings.Contains(docs[0].Text, "namespace: app") {
			t.Errorf("namespace: %s became\n%s", empty, docs[0].Text)
		}
	}
}

// Built-in kinds are known in every API version, those newer than kyaml's
// schema included.
func TestWithNamespaceKnowsCurrentBuiltins(t *testing.T) {
	docs := namespacedDocs(t, `apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata: {name: web}
---
apiVersion: storage.k8s.io/v1
kind: CSIStorageCapacity
metadata: {name: c}
`)
	for _, d := range docs {
		if d.Namespace != "app" {
			t.Errorf("%s: namespace %q, want app", d.Kind, d.Namespace)
		}
	}
}

// A kind's scope does not depend on a schema another instance's kustomization
// loaded into kyaml's process-wide one.
func TestScopesIgnoreTheSharedSchema(t *testing.T) {
	t.Cleanup(openapi.ResetOpenAPI)
	if err := openapi.AddSchema([]byte(`{"paths": {"/apis/x.io/v1/namespaces/{namespace}/things/{name}": {"get": {
		"x-kubernetes-action": "get",
		"x-kubernetes-group-version-kind": {"group": "x.io", "kind": "Thing", "version": "v1"}}}}}`)); err != nil {
		t.Fatal(err)
	}
	if ns, found := openapi.IsNamespaceScoped(yaml.TypeMeta{APIVersion: "x.io/v1", Kind: "Thing"}); !ns || !found {
		t.Fatal("the schema was not loaded, so this test checks nothing")
	}
	if _, known := namespaced("x.io", "Thing", nil); known {
		t.Error("the scope came from the shared schema")
	}
}

// The items of a List get the namespace, and a CRD in one gives its scope.
func TestListsAreExpandedBeforeNamespaces(t *testing.T) {
	docs := namespacedDocs(t, `apiVersion: v1
kind: List
items:
- apiVersion: apiextensions.k8s.io/v1
  kind: CustomResourceDefinition
  metadata: {name: widgets.a.io}
  spec: {group: a.io, scope: Namespaced, names: {kind: Widget}}
- apiVersion: v1
  kind: Service
  metadata: {name: web, labels: &l {app: web}}
- apiVersion: v1
  kind: List
  items:
  - apiVersion: a.io/v1
    kind: Widget
    metadata: {name: w, labels: *l}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleList
items: []
---
apiVersion: a.io/v1
kind: Widget
metadata: {name: x}
`)
	var got []string
	for _, d := range docs {
		got = append(got, d.Kind+"/"+d.Name+"@"+d.Namespace)
	}
	if want := []string{"CustomResourceDefinition/widgets.a.io@", "Service/web@app", "Widget/w@app", "Widget/x@app"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if _, err := parseDoc(docs[2].Text); err != nil || !strings.Contains(docs[2].Text, "app: web") {
		t.Errorf("an alias to another item was lost (%v):\n%s", err, docs[2].Text)
	}
}

// A kind that only ends in List is no collection, and an item with no kind is
// an error rather than a dropped object.
func TestListsThatAreNotCollections(t *testing.T) {
	docs, err := Parse("apiVersion: a.io/v1\nkind: AllowList\nmetadata: {name: a}\nspec: {}\n")
	if err != nil || len(docs) != 1 || docs[0].Kind != "AllowList" {
		t.Errorf("got %v, %v", docs, err)
	}
	if _, err := Parse("apiVersion: v1\nkind: List\nitems:\n- metadata: {name: a}\n"); err == nil {
		t.Error("an item without a kind was dropped")
	}
}
