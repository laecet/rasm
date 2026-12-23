package emit

import (
	"encoding/json"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/laecet/rasm/internal/model"
)

func TestApplicationMergesOverrides(t *testing.T) {
	inst := model.Instance{
		Cluster:   model.Cluster{Name: "c1", Path: "aws/c1", RepoURL: "https://example.com/repo"},
		Component: "app",
		Instance:  "test",
		Namespace: "app-test",
		SyncWave:  3,
		Application: json.RawMessage(`{
			"metadata": {"labels": {"layer": "app"}, "annotations": {"kargo.akuity.io/authorized-stage": "app:dev"}},
			"spec": {"syncPolicy": {"automated": {"prune": true}, "syncOptions": ["ServerSideApply=true"], "retry": {"limit": -1}}}
		}`),
	}
	out, err := Application(inst, true)
	if err != nil {
		t.Fatal(err)
	}
	var app map[string]any
	if err := yaml.Unmarshal(out, &app); err != nil {
		t.Fatal(err)
	}
	md := app["metadata"].(map[string]any)
	if md["name"] != "test" {
		t.Errorf("name = %v; want the bare instance", md["name"])
	}
	ann := md["annotations"].(map[string]any)
	if ann["argocd.argoproj.io/sync-wave"] != "3" || ann["kargo.akuity.io/authorized-stage"] != "app:dev" {
		t.Errorf("annotations = %v; want generated and overriding ones side by side", ann)
	}
	spec := app["spec"].(map[string]any)
	sp := spec["syncPolicy"].(map[string]any)
	auto := sp["automated"].(map[string]any)
	if auto["prune"] != true || auto["selfHeal"] != true {
		t.Errorf("automated = %v; want prune overridden and selfHeal kept", auto)
	}
	if opts := sp["syncOptions"].([]any); len(opts) != 1 {
		t.Errorf("syncOptions = %v; lists replace, not append", opts)
	}
	if sp["retry"].(map[string]any)["limit"] != float64(-1) {
		t.Errorf("retry = %v", sp["retry"])
	}
	if src := spec["source"].(map[string]any); src["path"] != "deploy/aws/c1/components/test" {
		t.Errorf("source.path = %v; want the instance directory", src["path"])
	}
	if !strings.Contains(string(out), "recurse: true") {
		t.Errorf("missing directory.recurse")
	}
}

func TestApplicationOverridesKeepScalarTypes(t *testing.T) {
	cl := model.Cluster{Name: "c", Path: "c", RepoURL: "https://example.com/fleet", Application: json.RawMessage(`{"spec": {"syncPolicy": {"automated": {"prune": "false"}}}}`)}
	_, err := RootApplication(cl)
	if err == nil || !strings.Contains(err.Error(), "spec.syncPolicy.automated.prune") {
		t.Fatalf("want a type error at the prune path, got %v", err)
	}
	cl.Application = json.RawMessage(`{"spec": {"syncPolicy": {"automated": {"prune": true}, "syncOptions": ["CreateNamespace=true"]}}}`)
	out, err := RootApplication(cl)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "prune: true") {
		t.Errorf("override not applied:\n%s", out)
	}
}

func TestGroupedApplicationLivesUnderItsGroup(t *testing.T) {
	inst := model.Instance{
		Cluster:   model.Cluster{Name: "c1", Path: "aws/c1", RepoURL: "https://example.com/repo"},
		Component: "app",
		Instance:  "test",
		Group:     "tenants",
		Namespace: "app-test",
		SyncWave:  3,
	}
	out, err := Application(inst, true)
	if err != nil {
		t.Fatal(err)
	}
	var app map[string]any
	if err := yaml.Unmarshal(out, &app); err != nil {
		t.Fatal(err)
	}
	if name := app["metadata"].(map[string]any)["name"]; name != "test" {
		t.Errorf("name = %v; want the bare instance, the group is a directory not a prefix", name)
	}
	if src := app["spec"].(map[string]any)["source"].(map[string]any); src["path"] != "deploy/aws/c1/components/tenants/test" {
		t.Errorf("source.path = %v; want the instance directory under its group", src["path"])
	}
	if p := ApplicationPath("aws/c1", inst.Slug()); p != "deploy/aws/c1/applications/tenants/test.application.gen.yaml" {
		t.Errorf("ApplicationPath = %s", p)
	}
	if p := ComponentPath("aws/c1", inst.Slug()); p != "deploy/aws/c1/components/tenants/test/test.gen.yaml" {
		t.Errorf("ComponentPath = %s", p)
	}
}

func TestGroupApplicationIsAnAppOfAppsOverTheGroupDirectory(t *testing.T) {
	cl := model.Cluster{Name: "c1", Path: "aws/c1", RepoURL: "https://example.com/repo", Project: "fleet",
		Application: json.RawMessage(`{"metadata": {"name": "root", "annotations": {"kargo.akuity.io/authorized-stage": "c1:dev"}}}`)}
	out, err := GroupApplication(cl, "tenants", 7)
	if err != nil {
		t.Fatal(err)
	}
	var app map[string]any
	if err := yaml.Unmarshal(out, &app); err != nil {
		t.Fatal(err)
	}
	md := app["metadata"].(map[string]any)
	if md["name"] != "tenants" || md["namespace"] != "argocd" {
		t.Errorf("metadata = %v", md)
	}
	ann := md["annotations"].(map[string]any)
	if ann["argocd.argoproj.io/sync-wave"] != "7" || ann["kargo.akuity.io/authorized-stage"] != "c1:dev" {
		t.Errorf("annotations = %v; want the members' earliest wave and the cluster's overrides", ann)
	}
	spec := app["spec"].(map[string]any)
	if src := spec["source"].(map[string]any); src["path"] != "deploy/aws/c1/applications/tenants" || src["repoURL"] != "https://example.com/repo" || src["targetRevision"] != "HEAD" {
		t.Errorf("source = %v", src)
	}
	if spec["project"] != "fleet" {
		t.Errorf("project = %v", spec["project"])
	}
	if dst := spec["destination"].(map[string]any); dst["namespace"] != "argocd" {
		t.Errorf("destination = %v; the children are Applications, which live in argocd", dst)
	}
	if strings.Contains(string(out), "recurse") {
		t.Errorf("a group directory is flat; recurse would read the ungrouped siblings' files too")
	}
	if p := GroupApplicationPath("aws/c1", "tenants"); p != "deploy/aws/c1/applications/tenants.application.gen.yaml" {
		t.Errorf("GroupApplicationPath = %s", p)
	}
}

func TestKustomizationListsFilesSortedAndSlashed(t *testing.T) {
	out, err := Kustomization([]string{"ns/web/Service.yaml", "_cluster_scoped/ns/Namespace.yaml", "ns/web/Deployment.apps.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	want := "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n" +
		"- _cluster_scoped/ns/Namespace.yaml\n- ns/web/Deployment.apps.yaml\n- ns/web/Service.yaml\n"
	if string(out) != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestKustomizationOfNoFilesIsStillValid(t *testing.T) {
	out, err := Kustomization(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "resources: []") {
		t.Errorf("an empty instance needs an explicit empty list, got:\n%s", out)
	}
}
