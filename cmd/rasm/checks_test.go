package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/laecet/rasm/v2/internal/ui"
)

// checkFleet is a fleet of one component, body, whose local chart renders a
// Deployment with a wrong type and a misspelt field.
func checkFleet(t *testing.T, cluster, body string) *renderOptions {
	t.Helper()
	root := t.TempDir()
	for name, text := range map[string]string{
		"cue.mod/module.cue": "module: \"example.com/fleet@v0\"\nlanguage: version: \"v0.15.0\"\n",
		"fleet.cue": `package fleet

clusters: c: {name: "c", path: "c", waves: [{components: [{name: "a"}]}], ` + cluster + `}
components: a: #Component & {name: "a", ` + body + `}
`,
		"chart/Chart.yaml": "apiVersion: v2\nname: bad\nversion: 1.0.0\n",
		"chart/templates/d.yaml": `apiVersion: apps/v1
kind: Deployment
metadata: {name: d}
spec:
  replicas: three
  selector: {matchLabels: {a: b}}
  template: {spec: {containerz: [], containers: [{name: c, image: i}]}}
`,
	} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	o := newRenderOptions()
	o.src, o.out, o.concurrency, o.noProgress, o.noCache = root, root, 2, true, true
	return &o
}

const onArgo = `repoURL: "https://example.com/fleet", kubernetesVersion: "v1.36.2"`

// captured runs fn and returns what it wrote to stdout.
func captured(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	out := make(chan string)
	go func() { b, _ := io.ReadAll(r); out <- string(b) }()
	err = fn()
	os.Stdout = old
	w.Close()
	return <-out, err
}

func jsonRender(t *testing.T, o *renderOptions) (*report, error) {
	t.Helper()
	o.json = true
	out, err := captured(t, func() error { return runRender(o) })
	var raw struct {
		OK       bool
		Changes  []changeReport
		Checked  checkedReport
		Warnings []finding
		Errors   []errorReport
	}
	if jerr := json.Unmarshal([]byte(out), &raw); jerr != nil {
		t.Fatalf("not JSON: %v\n%s", jerr, out)
	}
	res := &report{OK: raw.OK, Changes: raw.Changes, Checked: raw.Checked, Errors: raw.Errors}
	for _, f := range raw.Warnings {
		res.Warnings = append(res.Warnings, f)
	}
	return res, err
}

// A problem in a chart's output is a warning, an error or nothing, as the
// component's checkOutput says.
func TestCheckOutputDecidesWhatAChartsProblemDoes(t *testing.T) {
	const chart = `charts: [{name: "bad", path: "chart"}]`
	res, err := jsonRender(t, checkFleet(t, onArgo, chart))
	if err != nil || !res.OK || len(res.Warnings) != 2 || len(res.Changes) != 2 {
		t.Fatalf("by default: %v %+v", err, res)
	}
	f := res.Warnings[0].(finding)
	if f.Path != "spec.replicas" || f.Kind != "Deployment" || f.Name != "d" || !strings.HasPrefix(f.Source, "chart 1") || f.Instance != "a" {
		t.Errorf("warning = %+v", f)
	}

	o := checkFleet(t, onArgo, chart+`, checkOutput: "error"`)
	res, err = jsonRender(t, o)
	if err == nil || res.OK || len(res.Errors) != 2 || res.Errors[1].Object == nil || res.Errors[1].Path != "spec.template.spec.containerz" {
		t.Errorf(`"error": %v %+v`, err, res)
	}
	if _, err := os.Stat(filepath.Join(o.out, "deploy")); !os.IsNotExist(err) {
		t.Error("the failed instance was written")
	}

	res, err = jsonRender(t, checkFleet(t, onArgo, chart+`, checkOutput: "off"`))
	if err != nil || len(res.Warnings) != 0 || res.Checked.Objects != 0 {
		t.Errorf(`"off": %v %+v`, err, res)
	}
}

// Kubernetes' own kinds are declarable with nothing vendored, and a mistake
// in one fails the render; uncheckedResources takes anything.
func TestResourcesAreCheckedAgainstTheClustersKubernetes(t *testing.T) {
	const deployment = `Deployment: web: spec: {replicaz: 1, selector: {}, template: {}}`
	err := runRender(checkFleet(t, onArgo, `Resources: `+deployment))
	var found findingsError
	if !errors.As(err, &found) || len(found) != 1 || !strings.Contains(err.Error(), `c/a: Resources: Deployment web: spec.replicaz: unknown field; did you mean "replicas"?`) {
		t.Errorf("got: %v", err)
	}
	// Even where the charts' output is not checked.
	if err := runRender(checkFleet(t, onArgo, `checkOutput: "off", Resources: `+deployment)); err == nil {
		t.Error("checkOutput switched the check of Resources off")
	}

	if err := runRender(checkFleet(t, onArgo, `Resources: ConfigMap: x: data: k: "v"`)); err != nil {
		t.Errorf("a valid ConfigMap: %v", err)
	}
	if err := runRender(checkFleet(t, onArgo, `uncheckedResources: [{apiVersion: "v1", kind: "ConfigMap", metadata: name: "x", bogus: 1}]`)); err != nil {
		t.Errorf("uncheckedResources: %v", err)
	}

	policy := `Resources: MutatingAdmissionPolicy: x: spec: {}`
	if err := runRender(checkFleet(t, onArgo, policy)); err != nil {
		t.Errorf("1.36 serves it: %v", err)
	}
	err = runRender(checkFleet(t, `repoURL: "x", kubernetesVersion: "v1.30.1"`, policy))
	if err == nil || !strings.Contains(err.Error(), "Kubernetes 1.30 does not serve admissionregistration.k8s.io/v1 MutatingAdmissionPolicy") {
		t.Errorf("1.30: %v", err)
	}
	// A release newer than rasm knows may have fields it does not.
	if err := runRender(checkFleet(t, `repoURL: "x", kubernetesVersion: "v1.99.0"`, `Resources: `+deployment)); err != nil {
		t.Errorf("an unknown release must only warn: %v", err)
	}
}

// Without Argo CD a cluster needs no repoURL and gets no Applications.
func TestApplicationsFalseWritesNone(t *testing.T) {
	const res = `Resources: ConfigMap: x: data: k: "v"`
	if err := runRender(checkFleet(t, `kubernetesVersion: "v1.36.2"`, res)); err == nil || !strings.Contains(err.Error(), "applications: false") {
		t.Errorf("a missing repoURL: %v", err)
	}
	o := checkFleet(t, `kubernetesVersion: "v1.36.2", applications: false`, res)
	if err := runRender(o); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(o.out, "deploy/c/applications")); !os.IsNotExist(err) {
		t.Error("Applications were written")
	}
	if _, err := os.Stat(filepath.Join(o.out, "deploy/c/components/a/a/x/ConfigMap.yaml")); err != nil {
		t.Error(err)
	}
	if err := runRender(checkFleet(t, `kubernetesVersion: "v1.36.2", applications: false, application: {}`, res)); err == nil {
		t.Error("a root Application was asked for and refused at once")
	}
}

// --json gives a CUE error its file, line and field.
func TestJSONPlacesACUEError(t *testing.T) {
	res, err := jsonRender(t, checkFleet(t, onArgo, `namespace: 3`))
	if err == nil || res.OK || len(res.Errors) == 0 {
		t.Fatalf("%v %+v", err, res)
	}
	for _, e := range res.Errors {
		if strings.HasSuffix(e.File, "fleet.cue") && e.Line == 4 && strings.HasSuffix(e.Path, "namespace") {
			return
		}
	}
	t.Errorf("no error is placed at fleet.cue:4: %+v", res.Errors)
}

// What init writes renders as it is, with a remote and without.
func TestInitWritesAFleetThatRenders(t *testing.T) {
	for remote, module := range map[string]string{
		"git@github.com:You/Fleet.git": "github.com/you/fleet",
		"":                             "example.com/fleet",
	} {
		root := t.TempDir()
		if _, err := initFleet(root, "", remote); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(root, "cue.mod/module.cue"))
		if !strings.Contains(string(b), `"`+module+`@v0"`) {
			t.Errorf("%q: %s", remote, b)
		}
		o := newRenderOptions()
		o.src, o.out, o.concurrency, o.noProgress, o.noCache = root, root, 1, true, true
		if err := runRender(&o); err != nil {
			t.Errorf("%q: %v", remote, err)
		}
		_, err := os.Stat(filepath.Join(root, "deploy/dev/applications/hello.application.gen.yaml"))
		if (err == nil) != (remote != "") {
			t.Errorf("%q: Application: %v", remote, err)
		}
		if _, err := initFleet(root, "", remote); err == nil {
			t.Error("a second init overwrote the fleet")
		}
	}
	if _, err := initFleet(t.TempDir(), "fleet", ""); err == nil {
		t.Error("a module without a domain was accepted")
	}
}

// A login in the remote does not reach the fleet, and a local remote is none.
func TestHTTPSURLOfARemote(t *testing.T) {
	for remote, want := range map[string]string{
		"https://user:tok@github.com/a/b.git": "https://github.com/a/b",
		"ssh://git@github.com/a/b":            "https://github.com/a/b",
		"git@gitlab.com:g/s/b.git":            "https://gitlab.com/g/s/b",
		"../fleet.git":                        "",
		"/srv/git/fleet.git":                  "",
		"entire://host.io/a/b":                "",
	} {
		if got := httpsURL(remote); got != want {
			t.Errorf("httpsURL(%q) = %q, want %q", remote, got, want)
		}
	}
}

// A result read back from the cache reports the same problems as the check
// that stored it.
func TestCachedChecksStillReportTheirProblems(t *testing.T) {
	dir := t.TempDir()
	old := userCacheDir
	userCacheDir = func() (string, error) { return dir, nil }
	defer func() { userCacheDir = old }()
	o := checkFleet(t, onArgo, `charts: [{name: "bad", path: "chart"}]`)
	o.noCache = false
	first, err := jsonRender(t, o)
	if err != nil {
		t.Fatal(err)
	}
	second, err := jsonRender(t, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Warnings) != 2 || !reflect.DeepEqual(first.Warnings, second.Warnings) {
		t.Errorf("first %+v\nsecond %+v", first.Warnings, second.Warnings)
	}
}

// A renamed or removed setting says what to write instead, once, in JSON too.
func TestUnknownSettingsAreExplained(t *testing.T) {
	for body, want := range map[string]string{
		`resources: []`:            "`uncheckedResources`",
		`manifestLayout: "single"`: "one file per object",
		`checkOutput: "eror"`:      `must be "warn", "error" or "off"`,
	} {
		res, err := jsonRender(t, checkFleet(t, onArgo, body))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v", body, err)
		}
		if len(res.Errors) != 1 || !strings.Contains(res.Errors[0].Message, want) {
			t.Errorf("%s: reported %+v", body, res.Errors)
		}
	}
	err := runRender(checkFleet(t, onArgo+`, manifestLayout: "single"`, `charts: [{name: "bad", path: "chart"}]`))
	if err == nil || !strings.Contains(err.Error(), "`manifestLayout`") {
		t.Errorf("cluster manifestLayout: %v", err)
	}
	c := root()
	c.SetArgs([]string{"vendor", "crd", "-f", "x.yaml"})
	if err := c.Execute(); err == nil || !strings.Contains(err.Error(), "rasm vendor crds -f") {
		t.Errorf("vendor crd: %v", err)
	}
}

// Text written to a pipe or a file carries no color codes.
func TestStyledTextIsPlainWhenPiped(t *testing.T) {
	var b strings.Builder
	fmt.Fprint(ui.Output(&b), ui.NewStyles().OK.Render("wrote"))
	if b.String() != "wrote" {
		t.Errorf("got %q", b.String())
	}
}
