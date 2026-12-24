package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/laecet/rasm/v2/internal/atomicfile"
	"github.com/laecet/rasm/v2/internal/ui"
)

func initCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init [module]",
		Short: "Start a fleet in the current directory",
		Long: `init writes a fleet that renders as it is: one cluster running one component,
in cue.mod/module.cue, fleet.cue and components/hello/hello.cue. It never
overwrites a file.

The module name defaults to the git remote, github.com/you/fleet, and the
Argo CD Applications point there too. Without a remote the fleet starts with
` + "`applications: false`" + `, which writes no Applications.`,
		Example: `  rasm init
  rasm init example.com/fleet`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			module := ""
			if len(args) == 1 {
				module = args[0]
			}
			files, err := initFleet(".", module, gitRemote("."))
			if err != nil {
				return err
			}
			st, out := ui.NewStyles(), ui.Output(cmd.OutOrStdout())
			for _, f := range files {
				fmt.Fprintln(out, st.OK.Render("+"), f)
			}
			fmt.Fprintln(out, "\nNext: `rasm render`, then edit fleet.cue and components/.")
			return nil
		},
	}
}

var modulePath = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(/[A-Za-z0-9_][A-Za-z0-9._-]*)*$`)

// initFleet writes the starter files under dir and lists them.
func initFleet(dir, module, remote string) ([]string, error) {
	repo := httpsURL(remote)
	if module == "" {
		module = "example.com/fleet"
		if m := strings.ToLower(strings.TrimPrefix(repo, "https://")); modulePath.MatchString(m) {
			module = m
		}
	}
	if !modulePath.MatchString(module) || !strings.Contains(strings.SplitN(module, "/", 2)[0], ".") {
		return nil, fmt.Errorf("module %q must start with a domain, like example.com/fleet", module)
	}
	argo := `	// Where Argo CD reads deploy/ from.
	repoURL: "` + repo + `"`
	if repo == "" {
		argo = `	// Writes no Argo CD Applications. To have them, replace this line with
	// repoURL: "https://github.com/you/fleet"
	applications: false`
	}
	files := []struct{ path, body string }{
		{"cue.mod/module.cue", "module: \"" + module + "@v0\"\nlanguage: version: \"v0.15.0\"\n"},
		{"fleet.cue", strings.Replace(initFleetCUE, "ARGO", argo, 1)},
		{"components/hello/hello.cue", initHelloCUE},
	}
	for _, f := range files {
		if _, err := os.Lstat(filepath.Join(dir, f.path)); err == nil {
			return nil, fmt.Errorf("%s already exists; init starts a new fleet and overwrites nothing", f.path)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	var out []string
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f.path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return out, err
		}
		if err := atomicfile.WriteFile(p, []byte(f.body), 0o644); err != nil {
			return out, err
		}
		out = append(out, f.path)
	}
	return out, nil
}

const initFleetCUE = `package fleet

// What every cluster shares.
clusters: [NAME=string]: {
	name:              NAME
	path:              NAME
	kubernetesVersion: string | *"v1.36.2"
ARGO
}

clusters: dev: {
	env: "dev"
	waves: [
		{components: [{name: "hello"}]},
	]
}
`

const initHelloCUE = `package hello

Component: #Component & {
	cluster:    _
	_namespace: _
	name:       "hello"

	Resources: ConfigMap: hello: {
		metadata: namespace: _namespace
		data: clusterName: cluster.name
	}
}
`

// gitRemote is the URL of the origin remote of the repository at dir, if any.
func gitRemote(dir string) string {
	out, err := exec.Command("git", "-C", dir, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

var scpURL = regexp.MustCompile(`^(?:ssh://)?(?:[^@/]+@)?([^:/@]+\.[^:/@]+)[:/](.+)$`)

// httpsURL turns a git remote into the https URL of the repository, without
// any login in it; "" when it is not one.
func httpsURL(remote string) string {
	rest, isHTTPS := strings.CutPrefix(remote, "https://")
	if !isHTTPS && strings.Contains(remote, "://") && !strings.HasPrefix(remote, "ssh://") {
		return ""
	}
	m := scpURL.FindStringSubmatch(rest)
	if m == nil || strings.HasPrefix(rest, ".") || strings.HasPrefix(rest, "/") {
		return ""
	}
	return "https://" + m[1] + "/" + strings.TrimSuffix(strings.Trim(m[2], "/"), ".git")
}
