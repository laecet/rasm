package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/laecet/rasm/v2/internal/impact"
)

const everywhere = `waves: [{components: [{name: "app"}, {name: "extra"}]}]`

// must is impactAt for a report that has to succeed.
func must(t *testing.T, root string, set func(*impactOptions)) impactReport {
	t.Helper()
	res, err := impactAt(t, root, set)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func warnings(res impactReport) string { return fmt.Sprint(res.Warnings...) }

// --instance finds what a cluster, or the whole fleet, no longer has.
func TestImpactOfOneInstanceReportsItsRemoval(t *testing.T) {
	only := func(o *impactOptions) { o.instance = "extra" }
	for _, c := range []struct {
		waves string
		n     int
	}{
		{`waves: [{components: [{name: "app"}, if env == "dev" {name: "extra"}]}]`, 1},
		{`waves: [{components: [{name: "app"}]}]`, 2},
	} {
		root, _ := impactRepo(t)
		edit(t, root, everywhere, c.waves)
		res := must(t, root, only)
		if got := impactLines(res); res.Changed != c.n || strings.Count(got, "removed ") != 2 || strings.Contains(got, "/app") {
			t.Errorf("%s: %d changed\n%s", c.waves, res.Changed, got)
		}
	}
	root, _ := impactRepo(t)
	if _, err := impactAt(t, root, func(o *impactOptions) { o.instance = "nope" }); err == nil || !strings.Contains(err.Error(), "nothing matches") {
		t.Errorf("--instance nope: %v", err)
	}
}

// --select cannot match a cluster that is gone, and says so.
func TestImpactWarnsAboutWhatSelectCannotMatch(t *testing.T) {
	root, _ := impactRepo(t)
	edit(t, root, `clusters: prod: env: "prod"`, ``)
	set := func(o *impactOptions) { o.selects = []string{"env=dev"} }
	if res := must(t, root, set); len(res.Warnings) != 0 {
		t.Errorf("nothing deleted yet: %s", warnings(res))
	}
	if res := must(t, root, nil); len(res.Changes) != 0 || !strings.Contains(warnings(res), "deploy/prod belongs to no cluster") {
		t.Errorf("its files still there: %s", warnings(res))
	}
	if err := os.RemoveAll(filepath.Join(root, "deploy", "prod")); err != nil {
		t.Fatal(err)
	}
	if res := must(t, root, set); !strings.Contains(warnings(res), "deleted from deploy/prod") {
		t.Errorf("its files deleted: %s", warnings(res))
	}
}

// A cluster taken off every wave keeps its files, so nothing is removed.
func TestImpactKeepsTheFilesOfAnEmptiedCluster(t *testing.T) {
	root, _ := impactRepo(t)
	edit(t, root, everywhere, `waves: [if env == "dev" {components: [{name: "app"}, {name: "extra"}]}]`)
	if res := must(t, root, nil); len(res.Changes) != 0 {
		t.Errorf("render leaves deploy/prod, impact says:\n%s", impactLines(res))
	}
}

// A renamed Application is one Argo CD loses and one it gains.
func TestImpactReportsARenamedApplication(t *testing.T) {
	root, _ := impactRepo(t)
	edit(t, root, `components: app: {}`, `components: app: application: metadata: name: "platform"`)
	if got := impactLines(must(t, root, nil)); !strings.Contains(got, "removed Application app @dev/app,prod/app") || !strings.Contains(got, "added Application platform @dev/app,prod/app") {
		t.Errorf("got:\n%s", got)
	}
}

// What was merged since the branch left is not the branch's, whichever ref
// of main is the current one.
func TestImpactStartsFromTheNewestMain(t *testing.T) {
	root, run := impactRepo(t)
	run("checkout", "-q", "main")
	edit(t, root, "components: extra: {}", `components: extra: application: metadata: labels: later: "yes"`)
	renderAt(t, root)
	run("commit", "-qam", "merged by others")
	run("update-ref", "refs/remotes/github/main", "HEAD")
	run("checkout", "-q", "-B", "change")
	run("branch", "-qf", "main", "HEAD~1")
	if res := must(t, root, nil); len(res.Changes) != 1 {
		t.Fatalf("without a remote, main is the stale one:\n%s", impactLines(res))
	}
	run("config", "remote.github.url", "x")
	run("config", "remote.github.fetch", "+refs/heads/*:refs/remotes/github/*")
	run("config", "branch.main.remote", "github")
	run("config", "branch.main.merge", "refs/heads/main")
	if res := must(t, root, nil); len(res.Changes) != 0 {
		t.Errorf("the upstream of main has it all:\n%s", impactLines(res))
	}
	run("config", "--remove-section", "branch.main")
	run("update-ref", "refs/remotes/origin/main", "refs/remotes/github/main")
	if res := must(t, root, nil); len(res.Changes) != 0 {
		t.Errorf("origin/main has it all:\n%s", impactLines(res))
	}
}

// While main is being merged in, its changes are not the branch's.
func TestImpactDuringAMergeLeavesMainsChangesOut(t *testing.T) {
	root, run := impactRepo(t)
	run("commit", "-q", "--allow-empty", "-m", "the branch's")
	run("checkout", "-q", "main")
	edit(t, root, "components: extra: {}", `components: extra: application: metadata: labels: later: "yes"`)
	renderAt(t, root)
	run("commit", "-qam", "main moves on")
	run("checkout", "-q", "change")
	run("merge", "-q", "--no-commit", "--no-ff", "main")
	if res := must(t, root, nil); len(res.Changes) != 0 {
		t.Errorf("got:\n%s", impactLines(res))
	}
}

// A hook in a linked worktree gets a GIT_DIR, which must not make the fleet's
// directory the top of the repository.
func TestImpactFindsTheRepositoryInAHook(t *testing.T) {
	repo := t.TempDir()
	fleet := filepath.Join(repo, "fleet")
	writeTree(t, fleet, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet\"\nlanguage: version: \"v0.15.1\"\n",
		"fleet.cue":          impactFleet,
	})
	renderAt(t, fleet)
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"commit", "-q", "-m", "base"}} {
		args = append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	t.Setenv("GIT_DIR", filepath.Join(repo, ".git"))
	forgetGitRepository()
	if res := must(t, fleet, nil); len(res.Changes) != 0 {
		t.Errorf("got:\n%s", impactLines(res))
	}
}

// The tree a moved cluster leaves behind is not taken for the cluster's.
func TestImpactTellsAMovedClustersOldTreeApart(t *testing.T) {
	root, run := impactRepo(t)
	edit(t, root, `path: N,`, `path: string | *N,`)
	edit(t, root, `clusters: prod: env: "prod"`, `clusters: prod: {env: "prod", path: "aws/prod"}`)
	renderAt(t, root)
	run("add", ".")
	run("commit", "-qm", "moved")
	run("branch", "-f", "main", "HEAD")
	if res := must(t, root, nil); len(res.Changes) != 0 {
		t.Fatalf("nothing changed, got:\n%s", impactLines(res))
	}
	edit(t, root, everywhere, `waves: [{components: [{name: "app"}, if env == "dev" {name: "extra"}]}]`)
	if got := impactLines(must(t, root, nil)); !strings.Contains(got, "removed ConfigMap extra @prod/extra") {
		t.Errorf("got:\n%s", got)
	}
}

// A root Application is known by its place, whatever source it is given.
func TestImpactComparesARootApplicationWithItsOwnSourcePath(t *testing.T) {
	root, run := impactRepo(t)
	const with = `application: spec: source: path: "fleet/x"`
	edit(t, root, `application: {}`, with)
	if got := impactLines(must(t, root, nil)); strings.Contains(got, "removed") || !strings.Contains(got, "spec.source.path") {
		t.Errorf("override added:\n%s", got)
	}
	renderAt(t, root)
	run("commit", "-qam", "override")
	run("branch", "-f", "main", "HEAD")
	edit(t, root, with, `application: spec: {source: path: "fleet/x", syncPolicy: automated: prune: true}`)
	res := must(t, root, nil)
	if got := impactLines(res); !strings.Contains(got, "syncPolicy.automated.prune @dev/,prod/") || res.Changed != 0 {
		t.Errorf("prune turned on, %d instances changed:\n%s", res.Changed, got)
	}
}

// An object outside its instance's namespace says where it is.
func TestImpactNamesAnotherNamespace(t *testing.T) {
	root, _ := impactRepo(t)
	edit(t, root, "components: extra: {}", `components: extra: uncheckedResources: [_, {apiVersion: "v1", kind: "ConfigMap", metadata: {name: "own", namespace: "extra"}}, {apiVersion: "v1", kind: "ConfigMap", metadata: {name: "far", namespace: "kube-system"}}]`)
	edit(t, root, "uncheckedResources: [{apiVersion", "uncheckedResources: [...] & [{apiVersion")
	edit(t, root, `data: size: "small"}]`, `data: size: "small"}, ...]`)
	ns := map[string]string{}
	for _, c := range must(t, root, nil).Changes {
		ns[c.Name] = c.Namespace
	}
	if len(ns) != 2 || ns["own"] != "" || ns["far"] != "kube-system" {
		t.Errorf("namespaces: %v", ns)
	}
}

// A group's Application belongs to no component, even one of the same name.
func TestImpactFilesAGroupsApplicationApart(t *testing.T) {
	fleet := strings.Replace(impactFleet, `{name: "extra"}`, `{name: "extra", group: "ops"}`, 1) + "components: ops: {}\n"
	root, _ := impactRepoOf(t, fleet)
	edit(t, root, `application: {}`, `application: spec: project: "p"`)
	res := must(t, root, nil)
	if len(res.Components) != 1 || res.Components[0].Component != "" || res.Changed != 0 {
		t.Errorf("%d instances changed, components %+v:\n%s", res.Changed, res.Components, impactLines(res))
	}
}

// Without a committed deploy/, everything counts as added, and it says why.
func TestImpactWarnsWithoutACommittedDeploy(t *testing.T) {
	root, run := impactRepo(t)
	run("rm", "-rq", "--cached", "deploy")
	run("commit", "-qm", "forget deploy/")
	run("branch", "-f", "main", "HEAD")
	if res := must(t, root, nil); !strings.Contains(warnings(res), "holds no rendered files") {
		t.Errorf("warnings: %s", warnings(res))
	}
}

// What cannot be compared still prints a list of changes.
func TestImpactKeepsItsShapeWhenTheOldTreeIsBroken(t *testing.T) {
	root, run := impactRepo(t)
	p := filepath.Join(root, "deploy/dev/components/app/app/app/ConfigMap.yaml")
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("a: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("commit", "-qam", "break it")
	run("branch", "-f", "main", "HEAD")
	if res, err := impactAt(t, root, nil); err == nil || res.Changes == nil || len(res.Errors) != 1 {
		t.Errorf("changes %v, errors %v, %v", res.Changes, res.Errors, err)
	}
}

func impactText(changes ...impact.Change) string {
	var out bytes.Buffer
	printImpact(&out, &impactReport{From: "main", Commit: "0123456789abcdef", Changes: changes})
	return ansi.Strip(out.String())
}

// A permission says what it allows, not only that it came.
func TestPrintImpactShowsAnAddedRule(t *testing.T) {
	got := impactText(impact.Change{Category: impact.Access, Change: impact.Added, Component: "web", Kind: "ClusterRole", Name: "x", Field: "rules[1]",
		To: map[string]any{"verbs": []any{"*"}}, Targets: []impact.Target{{Cluster: "a", Instance: "web"}}})
	if !strings.Contains(got, `rules[1]: + {"verbs":["*"]}`) {
		t.Errorf("got:\n%s", got)
	}
}

// Every value and target reads as what it is, however long or odd.
func TestPrintImpactShowsWhatDiffers(t *testing.T) {
	at := []impact.Target{{Cluster: "prod-2", Env: "prod", Instance: "web"}}
	field := func(change string, from, to any) impact.Change {
		return impact.Change{Category: impact.Other, Change: change, Component: "web", Kind: "X", Name: "x", Field: "spec.v", From: from, To: to, Targets: at}
	}
	image := func(from, to string) impact.Change {
		c := field(impact.Modified, from, to)
		c.Category = impact.Image
		return c
	}
	arn := "--allow-role=arn:aws:iam::123456789012:role/platform/prod-eu-"
	for _, c := range []struct {
		name    string
		changes []impact.Change
		want    []string
	}{
		{"the only cluster", []impact.Change{field(impact.Added, nil, "x")}, []string{"\n  prod-2\n"}},
		{"a long common start", []impact.Change{field(impact.Added, nil, arn+"read"), field(impact.Added, nil, arn+"admin")}, []string{arn + "read\n", arn + "admin\n"}},
		{"another type", []impact.Change{field(impact.Modified, true, "true")}, []string{`v: true → "true"`}},
		{"a map", []impact.Change{field(impact.Modified, map[string]any{"a": 1}, map[string]any{"b": 1})}, []string{"v: modified\n"}},
		{"a registry's port", []impact.Change{image("localhost:5000/web", "localhost:5000/api")}, []string{"localhost:5000/web → localhost:5000/api"}},
		{"control characters", []impact.Change{field(impact.Added, nil, "a\x1b[2J\r\nremoved\u202e")}, []string{"v: + a␛[2J␍⏎removed\ufffd\n"}},
	} {
		got := impactText(c.changes...)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q in:\n%s", c.name, w, got)
			}
		}
	}
}

// The root's and groups' Applications are not counted as instances.
func TestPrintImpactCountsRootApplicationsApart(t *testing.T) {
	got := impactText(impact.Change{Category: impact.Other, Change: impact.Modified, Kind: "Application", Name: "prod", Field: "spec.project", From: "a", To: "b", Targets: []impact.Target{{Cluster: "prod"}}})
	if !strings.Contains(got, "root and group Applications  1 on 1 cluster\n  prod\n") || !strings.Contains(got, "0 instances changed · 1 root or group Application changed") {
		t.Errorf("got:\n%s", got)
	}
}
