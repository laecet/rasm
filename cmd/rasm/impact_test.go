package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/laecet/rasm/v2/internal/impact"
	"github.com/laecet/rasm/v2/internal/model"
)

const impactFleet = `package fleet

clusters: [N=string]: {
	name: N, cloud: "local", region: "none", env: string, clusterID: 1
	path: N, repoURL: "https://github.com/example/fleet", kubernetesVersion: "v1.31.0"
	application: {}
	waves: [{components: [{name: "app"}, {name: "extra"}]}]
}
clusters: dev: env: "dev"
clusters: prod: env: "prod"
components: [N=string]: {
	name: N, namespace: N
	uncheckedResources: [{apiVersion: "v1", kind: "ConfigMap", metadata: {name: N, namespace: N}, data: size: "small"}]
}
components: app: {}
components: extra: {}
`

// impactRepo is a rendered fleet committed on main, with a branch checked out.
func impactRepo(t *testing.T) (string, func(args ...string)) {
	t.Helper()
	return impactRepoOf(t, impactFleet)
}

func impactRepoOf(t *testing.T, fleet string) (string, func(args ...string)) {
	t.Helper()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"fleet.cue":          fleet,
	})
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	renderAt(t, root)
	run("init", "-q", "-b", "main")
	run("add", ".")
	run("commit", "-q", "-m", "base")
	run("checkout", "-q", "-b", "change")
	return root, run
}

func renderAt(t *testing.T, root string) {
	t.Helper()
	o := &renderOptions{out: root, concurrency: 2}
	o.src, o.noProgress, o.noCache = root, true, true
	if err := runRender(o); err != nil {
		t.Fatal(err)
	}
}

func edit(t *testing.T, root, old, new string) {
	t.Helper()
	p := filepath.Join(root, "fleet.cue")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("fleet.cue does not hold %q", old)
	}
	if err := os.WriteFile(p, []byte(strings.Replace(string(b), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func impactAt(t *testing.T, root string, set func(*impactOptions)) (impactReport, error) {
	t.Helper()
	o := &impactOptions{from: "main"}
	o.out, o.src, o.concurrency, o.noProgress, o.noCache, o.json, o.evalSelectedOnly = root, root, 2, true, true, true, true
	if set != nil {
		set(o)
	}
	var out bytes.Buffer
	err := runImpact(o, &out)
	var res impactReport
	if uerr := json.Unmarshal(out.Bytes(), &res); uerr != nil {
		t.Fatalf("not JSON: %v\n%s", uerr, out.String())
	}
	// "all" stands for the component's targets.
	for n, c := range res.Changes {
		if c.All != (len(c.Targets) == 0) {
			t.Errorf("all is %v with %d targets", c.All, len(c.Targets))
		}
		for _, comp := range res.Components {
			if c.All && comp.Component == c.Component {
				res.Changes[n].Targets = comp.Targets
			}
		}
	}
	return res, err
}

func impactLines(res impactReport) string {
	var out []string
	for _, c := range res.Changes {
		var at []string
		for _, t := range c.Targets {
			at = append(at, t.Cluster+"/"+t.Instance)
		}
		out = append(out, strings.TrimSpace(c.Change+" "+c.Kind+" "+c.Name+" "+c.Field)+" @"+strings.Join(at, ","))
	}
	return strings.Join(out, "\n")
}

// impact compares the CUE as it is now, rendered or not, with where the
// branch left main: commits main gained since are not the branch's. It writes
// nothing.
func TestImpactComparesWithWhereTheBranchLeft(t *testing.T) {
	root, run := impactRepo(t)
	run("checkout", "-q", "main")
	edit(t, root, "components: extra: {}", "components: extra: application: metadata: labels: later: \"yes\"")
	renderAt(t, root)
	run("commit", "-qam", "main moves on")
	run("checkout", "-q", "change")
	edit(t, root, `components: app: {}`, `components: app: application: metadata: labels: team: "x"`)
	res, err := impactAt(t, root, nil)
	if err != nil || !res.OK {
		t.Fatal(err)
	}
	if got := impactLines(res); len(res.Changes) != 1 || !strings.HasPrefix(got, "added Application") || !strings.Contains(got, "metadata.labels") || !strings.HasSuffix(got, "@dev/app,prod/app") {
		t.Fatalf("want a label added to app's Applications alone, got:\n%s", got)
	}
	if res.Instances != 4 || res.Changed != 2 {
		t.Errorf("%d of %d instances changed, want 2 of 4", res.Changed, res.Instances)
	}
	out, err := exec.Command("git", "-C", root, "status", "--porcelain").Output()
	if err != nil || strings.TrimSpace(string(out)) != "M fleet.cue" {
		t.Errorf("impact wrote files: %s %v", out, err)
	}
	if res, err := impactAt(t, root, func(o *impactOptions) { o.selects = []string{"env=prod"} }); err != nil || res.Changed != 1 || res.Changes[0].Targets[0].Env != "prod" {
		t.Errorf("--select env=prod: %+v %v", res, err)
	}
	if res, err := impactAt(t, root, func(o *impactOptions) { o.instance = "extra" }); err != nil || len(res.Changes) != 0 {
		t.Errorf("--instance extra: %s %v", impactLines(res), err)
	}
}

// An instance taken off a cluster shows its objects as removed.
func TestImpactReportsARemovedInstance(t *testing.T) {
	root, _ := impactRepo(t)
	edit(t, root, `waves: [{components: [{name: "app"}, {name: "extra"}]}]`, `waves: [{components: [{name: "app"}, if env == "dev" {name: "extra"}]}]`)
	res, err := impactAt(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := impactLines(res); len(res.Changes) != 2 || !strings.Contains(got, "removed ConfigMap extra @prod/extra") || !strings.Contains(got, "removed Application") {
		t.Fatalf("want extra's Application and ConfigMap removed on prod, got:\n%s", got)
	}
}

// A cluster taken out of the fleet keeps its tree, so nothing is removed
// until the tree is.
func TestImpactReportsARemovedClusterOnceItsTreeIsDeleted(t *testing.T) {
	root, _ := impactRepo(t)
	edit(t, root, `clusters: prod: env: "prod"`, ``)
	res, err := impactAt(t, root, nil)
	if err != nil || len(res.Changes) != 0 {
		t.Fatalf("with its tree in place: %s %v", impactLines(res), err)
	}
	if err := os.RemoveAll(filepath.Join(root, "deploy", "prod")); err != nil {
		t.Fatal(err)
	}
	if res, err = impactAt(t, root, nil); err != nil {
		t.Fatal(err)
	}
	// Two instances' Application and ConfigMap, and the root Application.
	n := 0
	for _, c := range res.Changes {
		if c.Change != "removed" {
			t.Errorf("not a removal: %+v", c)
		}
		n += len(c.Targets)
	}
	if n != 5 {
		t.Fatalf("%d objects removed, want 5:\n%s", n, impactLines(res))
	}
}

// What stops impact is in its JSON too.
func TestImpactReportsErrors(t *testing.T) {
	root, _ := impactRepo(t)
	res, err := impactAt(t, root, func(o *impactOptions) { o.from = "nope" })
	if err == nil || res.OK || len(res.Errors) != 1 || !strings.Contains(res.Errors[0].Message, "no such branch") {
		t.Errorf("--from nope: %+v %v", res, err)
	}
	edit(t, root, `size: "small"`, `size: "small" & 1`)
	if res, err = impactAt(t, root, nil); err == nil || res.OK || len(res.Errors) == 0 {
		t.Errorf("a CUE error: %+v %v", res, err)
	}
}

// The text names the clusters a change does not share with the others.
func TestPrintImpact(t *testing.T) {
	dev, prod := impact.Target{Cluster: "dev", Env: "dev", Instance: "web"}, impact.Target{Cluster: "prod", Env: "prod", Instance: "web"}
	both := []impact.Target{dev, prod}
	var out bytes.Buffer
	printImpact(&out, &impactReport{From: "main", Commit: "0123456789abcdef", Instances: 5, Changed: 2, Changes: []impact.Change{
		{Category: impact.Other, Change: impact.Removed, Component: "web", Kind: "Service", Name: "old", Targets: both[1:]},
		{Category: impact.Chart, Change: impact.Modified, Component: "web", Kind: "Chart", Name: "web", From: "1.0.0", To: "2.0.0", Bump: "major", Targets: both},
		{Category: impact.Replicas, Change: impact.Modified, Component: "web", Kind: "Deployment", Name: "web", Field: "spec.replicas", From: 1, To: 3, Targets: both},
		{Category: impact.Image, Change: impact.Modified, Component: "web", Kind: "Deployment", Name: "web", Field: "spec.template.spec.containers[web].image", From: "r/web:1", To: "r/web:2", Targets: both},
		{Category: impact.Other, Change: impact.Modified, Component: "web", Kind: "Secret", Name: "s", Field: "data.k", Omitted: "secret", Targets: both},
	}})
	want := `web  2 instances on 2 clusters (1 dev, 1 prod)
  dev, prod

  removed   Service old  [prod]
  chart     web  1.0.0 → 2.0.0 (major)  [all 2]
  replicas  Deployment web  1 → 3  [all 2]
  image     Deployment web  r/web:1 → 2  [all 2]
  also      Secret s  [all 2]
              data.k: modified (secret value not shown)

2 instances changed · 1 object removed · compared with main (012345678)
`
	if got := ansi.Strip(out.String()); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// A file's place says its cluster and instance, whatever the cluster's path.
func TestSplitReadsAFilesPlaceInTheTree(t *testing.T) {
	tr := &tree{clusters: map[string]model.Cluster{"aws/.hidden": {}, "x/components/eu": {}}}
	for _, c := range []struct{ path, want string }{
		{"deploy/aws/dev/components/web/ns/web/Deployment.apps.yaml", "aws/dev|web|ns/web/Deployment.apps.yaml"},
		{"deploy/aws/dev/components/g/web/_cluster_scoped/x/ClusterRole.yaml", "aws/dev|g/web|_cluster_scoped/x/ClusterRole.yaml"},
		{"deploy/aws/dev/applications/web.application.gen.yaml", "aws/dev|web|application"},
		{"deploy/aws/dev/applications/g/web.application.gen.yaml", "aws/dev|g/web|application"},
		{"deploy/aws/dev/components/web/kustomization.yaml", ""},
		{"deploy/aws/dev/components/.git/ns/web/X.yaml", ""},
		{"deploy/aws/dev/README.yaml", ""},
		{"deploy/aws/.hidden/components/web/ns/web/Service.yaml", "aws/.hidden|web|ns/web/Service.yaml"},
		{"deploy/x/components/eu/applications/web.application.gen.yaml", "x/components/eu|web|application"},
	} {
		cl, slug, rest, ok := tr.split(c.path)
		got := ""
		if ok {
			got = cl + "|" + slug + "|" + rest
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.path, got, c.want)
		}
	}
}
