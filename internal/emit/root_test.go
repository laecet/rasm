package emit

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/laecet/rasm/v2/internal/model"
)

func TestParseDropsEmptyAndCommentOnlyDocuments(t *testing.T) {
	docs, err := Parse("---\n# Source: a\n---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n---\n\n---\napiVersion: v1\nkind: Secret\nmetadata:\n  name: b\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 || docs[0].Kind != "ConfigMap" || docs[1].Kind != "Secret" {
		t.Fatalf("docs = %+v", docs)
	}
}

func TestRootApplicationKeepsItsForm(t *testing.T) {
	cl := model.Cluster{
		Name: "aws-eu-dev", Path: "aws/eu-central-1/dev/aws-eu-dev",
		RepoURL:     "https://github.com/example/fleet",
		Application: json.RawMessage(`{"metadata":{"annotations":{"kargo.akuity.io/authorized-stage":"aws-eu-dev:dev"}},"spec":{"syncPolicy":{"retry":{"backoff":{"duration":"10s","factor":2,"maxDuration":"10m"},"limit":10}}}}`),
	}
	out, err := RootApplication(cl)
	if err != nil {
		t.Fatal(err)
	}
	want := `apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
    annotations:
        kargo.akuity.io/authorized-stage: aws-eu-dev:dev
    name: aws-eu-dev
    namespace: argocd
spec:
    destination:
        name: in-cluster
        namespace: argocd
    project: default
    source:
        path: deploy/aws/eu-central-1/dev/aws-eu-dev/applications
        repoURL: https://github.com/example/fleet
        targetRevision: HEAD
    syncPolicy:
        automated:
            prune: false
            selfHeal: true
        retry:
            backoff:
                duration: 10s
                factor: 2
                maxDuration: 10m
            limit: 10
`
	if string(out) != want {
		t.Errorf("root application:\n%s\nwant:\n%s", out, want)
	}
	if p := RootApplicationPath(cl.Path, cl.Name); p != "deploy/aws/eu-central-1/dev/aws-eu-dev/aws-eu-dev.gen.yaml" {
		t.Errorf("path = %s", p)
	}
	if !cl.HasRootApplication() || (model.Cluster{}).HasRootApplication() {
		t.Errorf("HasRootApplication follows the presence of overrides")
	}
}

func TestApplicationIsFourSpaceIndented(t *testing.T) {
	out, err := Application(model.Instance{
		Cluster:  model.Cluster{Name: "c", Path: "p", RepoURL: "https://example.com/r"},
		Instance: "x", Namespace: "n",
		Application: json.RawMessage(`{"spec":{"syncPolicy":{"syncOptions":["A=true","B=true"],"retry":{"limit":-1}}}}`),
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, frag := range []string{
		"metadata:\n    annotations:\n        argocd.argoproj.io/sync-wave: \"0\"\n    name: x\n",
		"        syncOptions:\n            - A=true\n            - B=true\n",
		"        retry:\n            limit: -1\n",
	} {
		if !strings.Contains(s, frag) {
			t.Errorf("missing %q in:\n%s", frag, s)
		}
	}
	if strings.Contains(s, "directory") {
		t.Errorf("single layout must not set directory.recurse")
	}
}

func TestParseSplitsAtEverySeparatorForm(t *testing.T) {
	cm := func(name string) string { return "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: " + name + "\n" }
	stream := "--- \n" + cm("trailing-space") +
		"--- # Source: chart/templates/b.yaml\n" + cm("comment") +
		"---\t\n" + cm("tab") +
		"---\r\n" + strings.ReplaceAll(cm("crlf"), "\n", "\r\n") +
		"...\n" +
		"--- " + `{"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "inline"}}` + "\n" +
		"---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: block\ndata:\n  script: |\n    echo a\n    ---\n    echo b\n"
	docs, err := Parse(stream)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range docs {
		names = append(names, d.Name)
	}
	if got, want := strings.Join(names, ","), "trailing-space,comment,tab,crlf,inline,block"; got != want {
		t.Fatalf("names = %s, want %s", got, want)
	}
	if !strings.Contains(docs[5].Text, "    ---\n    echo b") {
		t.Errorf("an indented --- inside a block scalar split the document:\n%s", docs[5].Text)
	}
}
