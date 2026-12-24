package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/render"
)

// A chart from git, in a hook, leaves the hook's repository alone.
func TestDownloadsFromGitLeaveTheCallersRepositoryAlone(t *testing.T) {
	repo := func(files map[string]string) (string, func(...string) string) {
		dir := t.TempDir()
		writeTree(t, dir, files)
		run := func(args ...string) string {
			t.Helper()
			out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
			if err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
			return strings.TrimSpace(string(out))
		}
		run("init", "-q", "-b", "main")
		run("add", ".")
		run("commit", "-qm", "base")
		return dir, run
	}
	chart, runChart := repo(map[string]string{
		"Chart.yaml":        "apiVersion: v2\nname: c\nversion: 1.0.0\n",
		"templates/cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: c}\n",
	})
	runChart("tag", "v1.0.0")
	mine, run := repo(map[string]string{"mine.txt": "mine\n"})
	state := func() string { return run("rev-parse", "HEAD") + run("branch", "--show-current") + run("remote") }
	before := state()

	t.Setenv("GIT_DIR", filepath.Join(mine, ".git"))
	forgetGitRepository()
	r := render.New(nil, t.TempDir(), t.TempDir(), nil, true)
	out, err := r.Helm(model.Chart{Name: "c", Release: "c", Namespace: "c", Values: []byte("{}"), KubeVersion: "v1.31.0", Git: &model.ChartGit{URL: "file://" + chart, Ref: "v1.0.0"}})
	if err != nil || !strings.Contains(out, "ConfigMap") {
		t.Errorf("chart: %q %v", out, err)
	}
	if after := state(); after != before {
		t.Errorf("the caller's repository went from %q to %q", before, after)
	}
}

// A repository named with its work tree is the user's choice, for impact.
func TestForgetGitRepositoryKeepsAChosenOneForImpact(t *testing.T) {
	t.Setenv("GIT_DIR", "/r/.git")
	t.Setenv("GIT_WORK_TREE", "/r")
	forgetGitRepository()
	defer func() { chosenRepository = nil }()
	if _, set := os.LookupEnv("GIT_DIR"); set || strings.Join(chosenRepository, " ") != "GIT_DIR=/r/.git GIT_WORK_TREE=/r" {
		t.Errorf("GIT_DIR still set: %v; chosen: %v", set, chosenRepository)
	}
}
