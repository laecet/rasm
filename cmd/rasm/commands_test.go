package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/fsnotify/fsnotify"

	"github.com/laecet/rasm/internal/model"
)

func fixtureInstances() []model.Instance {
	dev := model.Cluster{Name: "aws-eu-dev", Path: "aws/eu-central-1/dev/aws-eu-dev", Fields: map[string]string{"name": "aws-eu-dev", "cloud": "aws", "env": "dev"}}
	prod := model.Cluster{Name: "aws-eu-prod", Path: "aws/eu-central-1/prod/aws-eu-prod", Fields: map[string]string{"name": "aws-eu-prod", "cloud": "aws", "env": "prod"}}
	return []model.Instance{
		{Cluster: dev, Component: "podinfo", Instance: "podinfo", Namespace: "podinfo", SyncWave: 2, Path: "components/podinfo"},
		{Cluster: dev, Component: "podinfo", Instance: "podinfo-canary", Namespace: "podinfo-canary", SyncWave: 3, Path: "components/podinfo"},
		{Cluster: prod, Component: "podinfo", Instance: "podinfo", Namespace: "podinfo", SyncWave: 2, Path: "components/podinfo"},
	}
}

func TestLocateResolvesDeployPaths(t *testing.T) {
	insts := fixtureInstances()
	for _, tc := range []struct {
		path                              string
		cluster, instance, kind, resource string
	}{
		{"deploy/aws/eu-central-1/dev/aws-eu-dev/components/podinfo-canary/_cluster_scoped/podinfo/Deployment.apps.yaml", "aws-eu-dev", "podinfo-canary", "resource", "_cluster_scoped/podinfo/Deployment.apps.yaml"},
		{"./deploy/aws/eu-central-1/prod/aws-eu-prod/applications/podinfo.application.gen.yaml", "aws-eu-prod", "podinfo", "application", ""},
		{"deploy/aws/eu-central-1/dev/aws-eu-dev/components/podinfo/podinfo.gen.yaml", "aws-eu-dev", "podinfo", "bundle", ""},
		{"deploy/aws/eu-central-1/dev/aws-eu-dev/components/podinfo", "aws-eu-dev", "podinfo", "directory", ""},
		{"deploy/aws/eu-central-1/dev/aws-eu-dev/aws-eu-dev.gen.yaml", "aws-eu-dev", "", "root-application", ""},
	} {
		ref, err := locate(tc.path, insts)
		if err != nil {
			t.Errorf("%s: %v", tc.path, err)
			continue
		}
		if ref.cluster.Name != tc.cluster || ref.instance != tc.instance || string(ref.kind) != tc.kind || ref.resource != tc.resource {
			t.Errorf("%s: got %s/%s %s %q", tc.path, ref.cluster.Name, ref.instance, ref.kind, ref.resource)
		}
	}
	for _, bad := range []string{"components/x.yaml", "deploy/gcp/x/components/a/b.yaml", "deploy/aws/eu-central-1/dev/aws-eu-dev/other/x.yaml", "deploy/aws/eu-central-1/dev/aws-eu-dev/applications/podinfo.yaml"} {
		if _, err := locate(bad, insts); err == nil {
			t.Errorf("%s: want an error", bad)
		}
	}
}

func TestSelectionFlagsFilterInstances(t *testing.T) {
	insts := fixtureInstances()
	count := func(o fleetOptions) int {
		sels, err := o.selectors()
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, i := range insts {
			if o.keeps(i, sels) {
				n++
			}
		}
		return n
	}
	if got := count(fleetOptions{cluster: "aws-eu-dev"}); got != 2 {
		t.Errorf("--cluster: %d", got)
	}
	if got := count(fleetOptions{instance: "podinfo"}); got != 2 {
		t.Errorf("--instance: %d", got)
	}
	if got := count(fleetOptions{selects: []string{"env=prod"}}); got != 1 {
		t.Errorf("--select env=prod: %d", got)
	}
	if got := count(fleetOptions{selects: []string{"cloud=aws", "env!=prod"}}); got != 2 {
		t.Errorf("two --select: %d", got)
	}
	if got := count(fleetOptions{cluster: "aws-eu-dev", instance: "podinfo-canary"}); got != 1 {
		t.Errorf("--cluster --instance: %d", got)
	}
	if _, err := (&fleetOptions{selects: []string{"nonsense"}}).selectors(); err == nil {
		t.Error("bad selector must be an error")
	}
}

func TestListGroupsInstancesByCluster(t *testing.T) {
	listed := listClusters(fixtureInstances())
	if len(listed) != 2 || listed[0].Name != "aws-eu-dev" || len(listed[0].Instances) != 2 || listed[1].Instances[0].Wave != 2 {
		t.Fatalf("listed = %+v", listed)
	}
	if got := describeFields(listed[0].Fields); got != "cloud=aws env=dev" {
		t.Errorf("fields = %q", got)
	}
}

func TestWatchIgnoresWhatCannotAffectARender(t *testing.T) {
	for _, src := range []string{"clusters/clusters.cue", "components/podinfo/values.yaml", "cue.mod/gen/x/types_gen.cue", "charts/podinfo-6.7.1.tgz",
		"charts/podinfo/files/nginx.conf", "charts/podinfo/files/entrypoint.sh", "components/app/prompt.md", "components/app/.env", "charts/podinfo/.helmignore"} {
		if !isSource(src) {
			t.Errorf("%s should be watched", src)
		}
	}
	// nohup.out and the like are what watch itself writes: following them
	// would render without end.
	for _, other := range []string{"watch.log", "nohup.out", "watch.out", "clusters/.clusters.cue.swp", "clusters/clusters.cue~",
		"clusters/#clusters.cue#", "clusters/clusters.cue___jb_tmp___", "clusters/4913", "components/app/.env.local~", "components/app/.env.local___jb_tmp___"} {
		if isSource(other) {
			t.Errorf("%s should be ignored", other)
		}
	}
	if !ignoredDir("deploy") || !ignoredDir("deploy/aws") || !ignoredDir(".git") || ignoredDir("components") {
		t.Error("ignoredDir")
	}
	// The event loop judges the directory a changed file is in, so that the
	// dotfiles isSource counts are not thrown out as hidden.
	if !inIgnoredDir("deploy/aws/x.yaml") || !inIgnoredDir(".git/objects/ab") || inIgnoredDir("components/app/.env") || inIgnoredDir("clusters/clusters.cue") {
		t.Error("inIgnoredDir")
	}
}

func TestExplainLocatesAgainstTheWholeFleet(t *testing.T) {
	root, err := filepath.Abs("../../examples/fleet")
	if err != nil {
		t.Fatal(err)
	}
	c := explainCmd()
	var out strings.Builder
	c.SetOut(&out)
	c.SetErr(&out)
	c.SetArgs([]string{"--src", root, "--out", root, "--no-progress", "--no-cache", "--cluster", "aws-eu-prod",
		filepath.Join(root, "deploy/aws/eu-central-1/dev/aws-eu-dev/applications/podinfo.application.gen.yaml")})
	if err := c.Execute(); err != nil {
		t.Fatalf("a selection must not hide the cluster that owns the file: %v", err)
	}
}

func TestPickInstanceRefusesAnEmptyFleet(t *testing.T) {
	if _, err := pickInstance(nil); err == nil {
		t.Fatal("an empty fleet must be an error, not a panic")
	}
}

// A directory created with content is watched all the way down, and what it
// already holds counts as changed.
func TestWatchTreeCoversADirectoryCreatedWithContent(t *testing.T) {
	mod := t.TempDir()
	writeTree(t, mod, map[string]string{
		"charts/new/Chart.yaml":          "x",
		"charts/new/templates/cm.yaml":   "x",
		"charts/new/.git/config":         "x",
		"charts/new/templates/NOTES.swp": "x",
	})
	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	sources, err := watchTree(w, mod, filepath.Join(mod, "charts", "new"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(sources)
	if got := strings.Join(sources, " "); got != "charts/new/Chart.yaml charts/new/templates/cm.yaml" {
		t.Errorf("sources = %q", got)
	}
	watched := w.WatchList()
	sort.Strings(watched)
	want := []string{filepath.Join(mod, "charts", "new"), filepath.Join(mod, "charts", "new", "templates")}
	if strings.Join(watched, " ") != strings.Join(want, " ") {
		t.Errorf("watched = %v; want %v", watched, want)
	}
}

func TestWatchKnowsItsOwnOutput(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "preview.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	other := filepath.Join(t.TempDir(), "values.txt")
	if err := os.WriteFile(other, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = prev }()
	if !isOwnOutput(f.Name()) || isOwnOutput(other) || isOwnOutput(filepath.Join(t.TempDir(), "absent")) {
		t.Error("isOwnOutput should hold for the file stdout points at, and no other")
	}
}
