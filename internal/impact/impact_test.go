package impact

import (
	"encoding/json"
	"strings"
	"testing"
)

func obj(cluster, instance, path, text string) Object {
	return Object{Cluster: cluster, Env: "dev", Component: "web", Instance: instance, Path: path, Text: []byte(text)}
}

func compare(t *testing.T, before, after []Object) []Change {
	t.Helper()
	c, err := Compare(before, after)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// line is a change in one line: category change kind/name field from>to @targets.
func line(c Change) string {
	from, _ := json.Marshal(c.From)
	to, _ := json.Marshal(c.To)
	var at []string
	for _, t := range c.Targets {
		at = append(at, t.Cluster+"/"+t.Instance)
	}
	return strings.Join([]string{c.Category, c.Change, c.Kind + "/" + c.Name, c.Field, string(from) + ">" + string(to), "@" + strings.Join(at, ",")}, " ")
}

func want(t *testing.T, got []Change, lines ...string) {
	t.Helper()
	var have []string
	for _, c := range got {
		have = append(have, line(c))
	}
	if g, w := strings.Join(have, "\n"), strings.Join(lines, "\n"); g != w {
		t.Fatalf("got:\n%s\nwant:\n%s", g, w)
	}
}

const deployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  labels: {helm.sh/chart: web-1.2.0, app.kubernetes.io/version: "1"}
spec:
  replicas: 1
  template:
    spec:
      containers:
      - {name: web, image: "web:1", args: [--a, --b]}
      - {name: side, image: "side:1"}
`

// One edit on many clusters is one change, naming only the clusters it hits.
func TestCompareReportsAChangeOnceForEveryCluster(t *testing.T) {
	scaled := strings.Replace(deployment, "replicas: 1", "replicas: 3", 1)
	got := compare(t,
		[]Object{obj("a", "web", "d", deployment), obj("b", "web", "d", deployment), obj("c", "web", "d", deployment)},
		[]Object{obj("a", "web", "d", scaled), obj("b", "web", "d", scaled), obj("c", "web", "d", deployment)})
	want(t, got, `replicas modified Deployment/web spec.replicas 1>3 @a/web,b/web`)
}

// A chart bump is one line, without the version labels that repeat it, and a
// container is found by name whatever its position.
func TestCompareReadsAChartBump(t *testing.T) {
	bumped := strings.NewReplacer("web-1.2.0", "web-2.0.0", `version: "1"`, `version: "2"`, "web:1", "web:2", "[--a, --b]", "[--a, --c]").Replace(deployment)
	got := compare(t, []Object{obj("a", "web", "d", deployment)}, []Object{obj("a", "web", "d", bumped)})
	want(t, got,
		`chart modified Chart/web  "1.2.0">"2.0.0" @a/web`,
		`image modified Deployment/web spec.template.spec.containers[web].image "web:1">"web:2" @a/web`,
		`restart modified Deployment/web  null>null @a/web`,
		`other added Deployment/web spec.template.spec.containers[web].args null>"--c" @a/web`,
		`other removed Deployment/web spec.template.spec.containers[web].args "--b">null @a/web`)
	if got[0].Bump != "major" {
		t.Errorf("bump = %q, want major", got[0].Bump)
	}
	if b := bump("2.1.0", "2.0.0"); b != "downgrade" {
		t.Errorf("2.1.0 to 2.0.0 = %q, want downgrade", b)
	}
}

// Without a chart bump to repeat, a version label is a change like any other.
func TestCompareKeepsAVersionLabelChangedAlone(t *testing.T) {
	got := compare(t, []Object{obj("a", "web", "d", deployment)},
		[]Object{obj("a", "web", "d", strings.Replace(deployment, `version: "1"`, `version: "2"`, 1))})
	want(t, got, `other modified Deployment/web metadata.labels["app.kubernetes.io/version"] "1">"2" @a/web`)
}

// Removed objects come first, then the riskier kinds.
func TestCompareOrdersByRisk(t *testing.T) {
	object := func(api, kind string) string {
		return "apiVersion: " + api + "\nkind: " + kind + "\nmetadata: {name: x}\n"
	}
	got := compare(t,
		[]Object{obj("a", "web", "cm", object("v1", "ConfigMap")), obj("a", "web", "crd", object("apiextensions.k8s.io/v1", "CustomResourceDefinition"))},
		[]Object{obj("a", "web", "svc", object("v1", "Service")), obj("a", "web", "role", object("rbac.authorization.k8s.io/v1", "ClusterRole"))})
	want(t, got,
		`crd removed CustomResourceDefinition/x  null>null @a/web`,
		`other removed ConfigMap/x  null>null @a/web`,
		`access added ClusterRole/x  null>null @a/web`,
		`other added Service/x  null>null @a/web`)
}

// A Secret's values are never shown, one key or all of them.
func TestCompareNeverShowsASecretsValues(t *testing.T) {
	secret := func(rest string) string {
		return "apiVersion: v1\nkind: Secret\nmetadata: {name: s}\n" + rest
	}
	for _, c := range [][2]string{
		{"data: {k: aHVudGVyMg==}", "data: {k: aHVudGVyMw==}"},
		{"", "stringData: {k: hunter2}"},
		{"data: {k: aHVudGVyMg==}", ""},
	} {
		got := compare(t, []Object{obj("a", "web", "s", secret(c[0]))}, []Object{obj("a", "web", "s", secret(c[1]))})
		b, _ := json.Marshal(got)
		if len(got) != 1 || got[0].Omitted != "secret" || strings.Contains(string(b), "unter") || strings.Contains(string(b), "aHVu") {
			t.Errorf("%q to %q: %s", c[0], c[1], b)
		}
	}
}

// A CRD's schema is one change, not one per field.
func TestCompareReportsACRDSchemaAsAWhole(t *testing.T) {
	crd := func(typ string) string {
		return "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: x}\nspec:\n  versions:\n  - name: v1\n    schema: {openAPIV3Schema: {properties: {a: {type: " + typ + "}, b: {type: " + typ + "}}, description: " + strings.Repeat("d", maxValue) + "}}\n"
	}
	got := compare(t, []Object{obj("a", "web", "c", crd("string"))}, []Object{obj("a", "web", "c", crd("integer"))})
	want(t, got, `crd modified CustomResourceDefinition/x spec.versions[v1].schema.openAPIV3Schema null>null @a/web`)
	if got[0].Omitted != "long" {
		t.Errorf("omitted = %q, want long", got[0].Omitted)
	}
}

// The generator's version stamped on a CRD is not a change to it.
func TestCompareIgnoresTheStampOfACRDsGenerator(t *testing.T) {
	crd := func(v string) string {
		return "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: x, annotations: {controller-gen.kubebuilder.io/version: " + v + "}}\n"
	}
	want(t, compare(t, []Object{obj("a", "web", "c", crd("v0.19.0"))}, []Object{obj("a", "web", "c", crd("v0.23.0"))}))
}

// Objects named after their instance share a change; others keep their name.
func TestCompareJoinsObjectsNamedAfterTheirInstance(t *testing.T) {
	cm := func(name, v string) string {
		return "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: " + name + "}\ndata: {k: " + v + "}\n"
	}
	got := compare(t,
		[]Object{obj("a", "web", "c", cm("web-cfg", "x")), obj("a", "g/web-canary", "c", cm("web-canary-cfg", "x"))},
		[]Object{obj("a", "web", "c", cm("web-cfg", "z")), obj("a", "g/web-canary", "c", cm("web-canary-cfg", "z"))})
	want(t, got, `other modified ConfigMap/<instance>-cfg data.k "x">"z" @a/g/web-canary,a/web`)
	got = compare(t,
		[]Object{obj("a", "web", "c", cm("web", "x")), obj("a", "canary", "c", cm("web", "x"))},
		[]Object{obj("a", "web", "c", cm("web", "z")), obj("a", "canary", "c", cm("web", "z"))})
	want(t, got, `other modified ConfigMap/web data.k "x">"z" @a/canary,a/web`)
}

// An item is found wherever it is in its list, and a new order is reported.
func TestCompareMatchesListItems(t *testing.T) {
	object := func(list string) string {
		return "apiVersion: v1\nkind: X\nmetadata: {name: x}\nspec: {l: " + list + "}\n"
	}
	for _, c := range []struct{ a, b, want string }{
		{"[{p: 1, q: 1}, {p: 1, q: 2}]", "[{p: 1, q: 1}, {p: 1, q: 3}]", `other modified X/x spec.l[1].q 2>3 @a/web`},
		{"[{p: 1}]", "[{p: 1}, {p: 2}]", `other added X/x spec.l[1] null>{"p":2} @a/web`},
		{"[{name: a}, {name: b}]", "[{name: b}, {name: a}]", `other reordered X/x spec.l null>null @a/web`},
		{"[a, b]", "[b, a]", `other reordered X/x spec.l null>null @a/web`},
		// A field of the only item that differs, whatever moved around it.
		{"[{p: 1, q: 1}, {p: 1, q: 2}]", "[{p: 1, q: 2}, {p: 1, q: 1}]", `other reordered X/x spec.l null>null @a/web`},
		{"[{p: 1}, {p: 2}, {p: 3}]", "[{p: 1}, {p: 3}]", `other removed X/x spec.l[1] {"p":2}>null @a/web`},
		{"[x, y, x]", "[y, x]", `other removed X/x spec.l "x">null @a/web`},
		// Two of the same would read as one.
		{"[v]", "[v, v, v]", `other modified X/x spec.l ["v"]>["v","v","v"] @a/web`},
		{"[]", "[{name: b}]", `other added X/x spec.l[b] null>{"name":"b"} @a/web`},
	} {
		want(t, compare(t, []Object{obj("a", "web", "x", object(c.a))}, []Object{obj("a", "web", "x", object(c.b))}), c.want)
	}
}

// An object named by a hash of its contents is replaced, not removed and added.
func TestCompareMatchesNamesThatEndInAHash(t *testing.T) {
	job := func(name, v string) string {
		return "apiVersion: batch/v1\nkind: Job\nmetadata: {name: " + name + "}\nspec: {v: " + v + "}\n"
	}
	at := func(name, v string) Object { return obj("a", "web", "ns/"+name+"/Job.batch.yaml", job(name, v)) }
	want(t, compare(t, []Object{at("certs-015b47c0d9", "one")}, []Object{at("certs-0670d03936", "two")}),
		`other replaced Job/certs-<hash>  null>null @a/web`,
		`other modified Job/certs-<hash> spec.v "one">"two" @a/web`)
	// Words are not hashes, and two candidates are not a pair.
	if got := compare(t, []Object{at("web-frontend", "one")}, []Object{at("web-internal", "one")}); len(got) != 2 {
		t.Errorf("web-frontend became web-internal: %+v", got)
	}
	if got := compare(t, []Object{at("certs-015b47c0d9", "one"), at("certs-115b47c0d9", "one")}, []Object{at("certs-0670d03936", "one")}); len(got) != 3 {
		t.Errorf("two old Jobs, one new: %+v", got)
	}
}

func manifest(api, kind, name, rest string) string {
	return "apiVersion: " + api + "\nkind: " + kind + "\nmetadata: {name: " + name + "}\n" + rest + "\n"
}

// one compares two versions of a single object.
func one(t *testing.T, before, after string) []Change {
	t.Helper()
	return compare(t, []Object{obj("a", "web", "x", before)}, []Object{obj("a", "web", "x", after)})
}

// An item that moved is reported next to one that came.
func TestCompareReportsANewOrderBesideAnAddedItem(t *testing.T) {
	got := one(t, manifest("v1", "X", "x", "spec: {l: [a, b]}"), manifest("v1", "X", "x", "spec: {l: [b, a, c]}"))
	want(t, got, `other added X/x spec.l null>"c" @a/web`, `other reordered X/x spec.l null>null @a/web`)
}

// Another name under the same path is another object.
func TestCompareReportsARenamedApplicationAsRemovedAndAdded(t *testing.T) {
	const api = "argoproj.io/v1alpha1"
	got := compare(t,
		[]Object{obj("a", "web", "application", manifest(api, "Application", "web", ""))},
		[]Object{obj("a", "web", "application", manifest(api, "Application", "shop", ""))})
	want(t, got, `other removed Application/web  null>null @a/web`, `other added Application/shop  null>null @a/web`)
}

// Only what a generator writes is a hash, and other storage is other data.
func TestCompareKeepsNamesThatOnlyLookHashed(t *testing.T) {
	at := func(kind, name string) Object {
		return obj("a", "web", "ns/"+name+"/"+kind+".yaml", manifest("v1", kind, name, ""))
	}
	for _, c := range []struct {
		kind, from, to string
		replaced       bool
	}{
		{"ConfigMap", "data-postgres15", "data-postgres16", false},
		{"ConfigMap", "backup-20260101", "backup-20260102", false},
		{"PersistentVolumeClaim", "data-015b47c0d9", "data-0670d03936", false},
		{"ConfigMap", "cfg-deadbeef", "cfg-feedface", false},
		{"Job", "certs-508b9522bd", "certs-5940612110", true},   // hex, once without a letter
		{"ConfigMap", "cfg-2456789bcd", "cfg-hkmtbcdfgh", true}, // Kustomize's, once without a digit
	} {
		got := compare(t, []Object{at(c.kind, c.from)}, []Object{at(c.kind, c.to)})
		if replaced := got[0].Change == Replaced; replaced != c.replaced || !replaced && len(got) != 2 {
			t.Errorf("%s %s to %s: %+v", c.kind, c.from, c.to, got)
		}
	}
}

// Edits whose values are left out stay apart when they differ.
func TestCompareKeepsDifferentOmittedEditsApart(t *testing.T) {
	long := func(s string) string { return manifest("v1", "X", "x", "spec: {v: "+strings.Repeat(s, maxValue)+"}") }
	secret := func(s string) string { return manifest("v1", "Secret", "x", "stringData: {v: "+s+"}") }
	for _, mk := range []func(string) string{long, secret} {
		before := []Object{obj("a", "web", "x", mk("a")), obj("b", "web", "x", mk("a"))}
		if got := compare(t, before, []Object{obj("a", "web", "x", mk("b")), obj("b", "web", "x", mk("c"))}); len(got) != 2 {
			t.Errorf("two edits became %d: %+v", len(got), got)
		}
		if got := compare(t, before, []Object{obj("a", "web", "x", mk("b")), obj("b", "web", "x", mk("b"))}); len(got) != 1 {
			t.Errorf("one edit became %d: %+v", len(got), got)
		}
	}
}

// The limit is on the value as shown, not as escaped for HTML.
func TestCompareMeasuresAValueAsShown(t *testing.T) {
	v := strings.Repeat("&", maxValue-10)
	if got := one(t, manifest("v1", "X", "x", "spec: {v: a}"), manifest("v1", "X", "x", "spec: {v: '"+v+"'}")); got[0].Omitted != "" {
		t.Errorf("%d characters omitted as %q", len(v), got[0].Omitted)
	}
}

// A Secret that another object or an annotation holds is a Secret too.
func TestCompareNeverShowsAWrappedSecretsValues(t *testing.T) {
	for name, text := range map[string]string{
		"wrapped":       manifest("kubernetes.crossplane.io/v1alpha2", "Object", "x", "spec: {forProvider: {manifest: {kind: Secret, stringData: {password: PW}}}}"),
		"wrapped list":  manifest("work.open-cluster-management.io/v1", "ManifestWork", "x", "spec: {manifests: [{kind: Secret, data: {password: PW}}]}"),
		"annotation":    "apiVersion: v1\nkind: Secret\nmetadata: {name: x, annotations: {note: PW}}\n",
		"applied":       "apiVersion: example.com/v1\nkind: X\nmetadata: {name: x, annotations: {last: '{\"kind\":\"Secret\",\"data\":{\"p\":\"PW\"}}'}}\n",
		"in a template": manifest("v1", "ConfigMap", "x", "data:\n  s.yaml: |\n    kind: Secret\n    stringData: {p: PW}"),
	} {
		for _, c := range [][2]string{{"hunter2", "correct-horse"}, {"hunter2", ""}} {
			after := strings.ReplaceAll(text, "PW", c[1])
			if c[1] == "" {
				after = manifest("v1", "X", "x", "") // everything goes at once
				after = strings.Replace(after, "apiVersion: v1\nkind: X", text[:strings.Index(text, "\nmetadata")], 1)
			}
			got := one(t, strings.ReplaceAll(text, "PW", c[0]), after)
			b, _ := json.Marshal(got)
			if len(got) == 0 || got[0].Omitted != "secret" || strings.Contains(string(b), "hunter2") || strings.Contains(string(b), "horse") {
				t.Errorf("%s: %s", name, b)
			}
		}
	}
	// Kinds that only mention a Secret are shown.
	got := one(t, manifest("v1", "X", "x", "spec: {v: 'kind: SecretStore'}"), manifest("v1", "X", "x", "spec: {v: 'kind: SecretClass'}"))
	if got[0].Omitted != "" {
		t.Errorf("a SecretStore was hidden: %+v", got)
	}
}

// Access added inside a volume or a container is access, and is named.
func TestCompareFindsAccessInsideAnAddedValue(t *testing.T) {
	pod := func(spec string) string {
		return manifest("apps/v1", "Deployment", "x", "spec: {template: {spec: {"+spec+"}}}")
	}
	base := pod("containers: [{name: web}], volumes: []")
	for _, c := range []struct{ spec, category, holds string }{
		{"containers: [{name: web}], volumes: [{name: root, hostPath: {path: /}}]", Access, "hostPath"},
		{"containers: [{name: web}, {name: y, securityContext: {privileged: true}}], volumes: []", Access, "privileged,securityContext"},
		{"containers: [{name: web}], volumes: [{name: tmp, emptyDir: {}}]", Other, ""},
	} {
		var added Change
		for _, x := range one(t, base, pod(c.spec)) {
			if x.Category != Restart {
				added = x
			}
		}
		b, _ := json.Marshal(added)
		if added.Category != c.category || c.holds != "" && !strings.Contains(string(b), `"holds":["`+strings.ReplaceAll(c.holds, ",", `","`)+`"]`) {
			t.Errorf("%s: %s", c.spec, b)
		}
	}
}

// A checksum is left out only where the restart it causes is reported.
func TestCompareReportsWhatAChecksumRestarts(t *testing.T) {
	workload := func(api, kind, extra, sum string) string {
		return manifest(api, kind, "x", "spec: {"+extra+"template: {metadata: {annotations: {checksum/config: "+sum+"}}}}")
	}
	const field = `spec.template.metadata.annotations["checksum/config"] "a">"b" @a/web`
	for _, c := range []struct{ api, kind, extra, want string }{
		{"apps/v1", "Deployment", "", "restart modified Deployment/x  null>null @a/web"},
		{"argoproj.io/v1alpha1", "Rollout", "", "restart modified Rollout/x  null>null @a/web"},
		{"batch/v1", "Job", "", "other modified Job/x " + field},
		{"apps/v1", "DaemonSet", "updateStrategy: {type: OnDelete}, ", "other modified DaemonSet/x " + field},
	} {
		want(t, one(t, workload(c.api, c.kind, c.extra, "a"), workload(c.api, c.kind, c.extra, "b")), c.want)
	}
}

// Kubernetes refuses a new label in a volumeClaimTemplate, so it is shown.
func TestCompareShowsAChartLabelInAVolumeClaimTemplate(t *testing.T) {
	set := func(v string) string {
		l := "{helm.sh/chart: web-" + v + "}"
		return "apiVersion: apps/v1\nkind: StatefulSet\nmetadata: {name: x, labels: " + l + "}\nspec: {volumeClaimTemplates: [{metadata: {name: data, labels: " + l + "}}]}\n"
	}
	got := one(t, set("1.0.0"), set("1.0.1"))
	if len(got) != 2 || got[0].Category != Storage || !strings.Contains(got[0].Field, "volumeClaimTemplates") {
		t.Errorf("%+v", got)
	}
}

// Objects of one name in several namespaces stay apart, each with its own.
func TestCompareTellsNamespacesApart(t *testing.T) {
	var before []Object
	for _, ns := range []string{"team-a", "team-b"} {
		o := obj("a", "web", ns+"/deny/NetworkPolicy.yaml", manifest("v1", "NetworkPolicy", "deny", ""))
		o.Namespace = ns
		before = append(before, o)
	}
	b, _ := json.Marshal(compare(t, before, nil))
	if s := string(b); strings.Count(s, `"removed"`) != 2 || !strings.Contains(s, `"namespace":"team-a"`) || !strings.Contains(s, `"namespace":"team-b"`) {
		t.Errorf("%s", b)
	}
}

// Writing an object's own namespace out does not make it another object.
func TestCompareFollowsAnObjectIntoItsNamespace(t *testing.T) {
	const kind = "example.com/v1"
	got := compare(t,
		[]Object{obj("a", "web", "_cluster_scoped/x/X.example.com.yaml", manifest(kind, "X", "x", ""))},
		[]Object{obj("a", "web", "web/x/X.example.com.yaml", "apiVersion: "+kind+"\nkind: X\nmetadata: {name: x, namespace: web}\n")})
	want(t, got, `other added X/x metadata.namespace null>"web" @a/web`)
}

// A root Application is named after its cluster, so one edit is one change.
func TestCompareJoinsRootApplications(t *testing.T) {
	root := func(cluster, v string) Object {
		return Object{Cluster: cluster, Path: cluster + ".gen.yaml", Text: []byte(manifest("argoproj.io/v1alpha1", "Application", cluster, "spec: {project: "+v+"}"))}
	}
	got := compare(t, []Object{root("a", "old"), root("b", "old")}, []Object{root("a", "new"), root("b", "new")})
	want(t, got, `other modified Application/<cluster> spec.project "old">"new" @a/,b/`)
}
