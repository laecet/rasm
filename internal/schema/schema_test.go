package schema

import (
	"os"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func decode(t *testing.T, doc string) any {
	t.Helper()
	var v any
	if err := yaml.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func release(t *testing.T, version string) Release {
	t.Helper()
	r, err := Kubernetes(version)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func problems(s *Schema, obj any) string {
	var out []string
	for _, p := range s.Check(obj) {
		out = append(out, p.String())
	}
	return strings.Join(out, "\n")
}

// A wrong type, a misspelt field and a missing one are each reported where
// they are, however deep.
func TestCheckReportsEachProblemAtItsPath(t *testing.T) {
	s, _ := release(t, "v1.36.2").Kind("apps/v1", "Deployment")
	got := problems(s, decode(t, `
apiVersion: apps/v1
kind: Deployment
metadata: {name: d, labels: {a.b/c: 1}}
spec:
  replicas: three
  replicaz: 1
  template:
    spec:
      containers:
      - image: x
        ports: [{containerPort: "80"}]
        resources: {limits: {cpu: 1, memory: 1Gi}}
`))
	want := `metadata.labels."a.b/c": must be a string, not an integer
spec.replicas: must be an integer, not a string
spec.replicaz: unknown field; did you mean "replicas"?
spec.template.spec.containers[0].ports[0].containerPort: must be an integer, not a string
spec.template.spec.containers[0].name: required field is missing
spec.selector: required field is missing`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// What the API server takes passes: null fields, int-or-string ports, free
// form objects, a whole number written as a float.
func TestCheckAcceptsWhatTheAPIServerDoes(t *testing.T) {
	r := release(t, "1.36")
	for kind, doc := range map[string]string{
		"v1/Service":   `{metadata: {name: s, creationTimestamp: null}, spec: {ports: [{port: 80.0, targetPort: http}, {port: 81, targetPort: 81}]}, status: {}}`,
		"v1/ConfigMap": `{metadata: {name: c, annotations: {x: "1"}}, data: {any: "thing"}}`,
		"apiextensions.k8s.io/v1/CustomResourceDefinition": `{metadata: {name: c}, spec: {group: g, scope: Cluster, names: {plural: p, kind: K},
			versions: [{name: v1, served: true, storage: true, schema: {openAPIV3Schema: {type: object, x-kubernetes-preserve-unknown-fields: true,
			properties: {a: {type: string, default: x, enum: [x, 1]}, b: {additionalProperties: true}}}}}]}}`,
	} {
		i := strings.LastIndex(kind, "/")
		s, _ := r.Kind(kind[:i], kind[i+1:])
		if got := problems(s, decode(t, doc)); got != "" {
			t.Errorf("%s: %s", kind, got)
		}
	}
}

// No message repeats a value: the object may be a Secret.
func TestCheckNeverPrintsAValue(t *testing.T) {
	s, _ := release(t, "1.36").Kind("v1", "Secret")
	got := problems(s, decode(t, `{metadata: {name: s}, stringData: {pin: 736251}, type: [hunter2]}`))
	if got == "" || strings.Contains(got, "736251") || strings.Contains(got, "hunter2") {
		t.Errorf("got %q", got)
	}
}

// The schema is the cluster's version's; a version rasm does not bundle gets
// the nearest and says so.
func TestKubernetesPicksTheClustersRelease(t *testing.T) {
	const gvk = "admissionregistration.k8s.io/v1"
	if s, builtin := release(t, "v1.30.4").Kind(gvk, "MutatingAdmissionPolicy"); s != nil || !builtin {
		t.Errorf("1.30: schema %v, builtin %v; want none, true", s, builtin)
	}
	if s, _ := release(t, "v1.36.2").Kind(gvk, "MutatingAdmissionPolicy"); s == nil {
		t.Error("1.36 lacks MutatingAdmissionPolicy")
	}
	if _, builtin := release(t, "1.36").Kind("cert-manager.io/v1", "Certificate"); builtin {
		t.Error("Certificate is not built in")
	}
	for version, exact := range map[string]bool{"v1.99.0": false, "v1.20.1": false, "v1.33.3-eks-1": true} {
		if r := release(t, version); r.Exact != exact {
			t.Errorf("%s: exact = %v (%s)", version, r.Exact, r.Version)
		}
	}
}

const (
	ciliumYAML = "../crd/importer/testdata/ciliumclusterwidenetworkpolicies.yaml"
	ciliumCUE  = "../crd/importer/testdata/ciliumclusterwidenetworkpolicy_v2.golden.cue"
	ciliumKind = "CiliumClusterwideNetworkPolicy"
)

func cilium(t *testing.T) (fromCRD, fromCUE *Schema) {
	t.Helper()
	b, err := os.ReadFile(ciliumYAML)
	if err != nil {
		t.Fatal(err)
	}
	r := release(t, "1.36")
	if fromCRD, err = r.FromCRD(decode(t, string(b)), "v2"); err != nil || fromCRD == nil {
		t.Fatal(fromCRD, err)
	}
	if fromCUE, err = r.FromCUE(ciliumCUE, ciliumKind); err != nil || fromCUE == nil {
		t.Fatal(fromCUE, err)
	}
	return fromCRD, fromCUE
}

// The schema read back from vendored CUE has the CRD's fields and types,
// under its oneOf and anyOf too.
func TestFromCUEHasTheFieldsOfTheCRD(t *testing.T) {
	a, b := cilium(t)
	fields := 0
	var same func(path string, a, b *Schema)
	same = func(path string, a, b *Schema) {
		for b != nil && b.Ref != "" && b.Ref[0] == '#' {
			b = b.resolveIn(t, ciliumCUE)
		}
		if a == nil || b == nil {
			if (a == nil) != (b == nil) {
				t.Errorf("%s: only in one", path)
			}
			return
		}
		if at, bt := a.Type, b.Type; at != bt && !a.IntOrString && !b.IntOrString {
			t.Errorf("%s: type %q in the CRD, %q in CUE", path, at, bt)
		}
		if ak, bk := sortedKeys(a.Properties), sortedKeys(b.Properties); !slices.Equal(ak, bk) {
			t.Errorf("%s: fields %v in the CRD, %v in CUE", path, ak, bk)
			return
		}
		for k := range a.Properties {
			fields++
			same(path+"."+k, a.Properties[k], b.Properties[k])
		}
		same(path+"[]", a.Items, b.Items)
		if a.Additional != nil && b.Additional != nil {
			same(path+"{}", &a.Additional.Schema, &b.Additional.Schema)
		}
	}
	for _, k := range []string{"spec", "specs"} {
		same(k, a.Properties[k], b.Properties[k])
	}
	if fields < 500 {
		t.Errorf("compared %d fields; the CRD has more", fields)
	}
}

func (s *Schema) resolveIn(t *testing.T, file string) *Schema {
	t.Helper()
	d, err := release(t, "1.36").FromCUE(file, strings.TrimPrefix(s.Ref, "#"))
	if err != nil || d == nil {
		t.Fatal(s.Ref, err)
	}
	// custom adds the fields every object has.
	for _, k := range []string{"apiVersion", "kind", "metadata", "status"} {
		delete(d.Properties, k)
	}
	d.Preserve = false
	return d
}

// A misspelt field under a spec with oneOf rules is reported, from the CRD
// and from the vendored CUE alike.
func TestCheckCatchesAMisspeltFieldBesideOneOf(t *testing.T) {
	a, b := cilium(t)
	obj := decode(t, `
apiVersion: cilium.io/v2
kind: CiliumClusterwideNetworkPolicy
metadata: {name: p}
spec:
  endpointSelektor: {}
  egress:
  - toPorts: [{ports: [{port: "443", protocol: TCP}, {port: 443}]}]
    toFQDNs: [{matchNames: x}]
`)
	want := `spec.egress[0].toFQDNs[0].matchNames: unknown field; did you mean "matchName"?
spec.egress[0].toPorts[0].ports[1].port: must be a string, not an integer
spec.endpointSelektor: unknown field; did you mean "endpointSelector"?`
	for from, s := range map[string]*Schema{"CRD": a, "CUE": b} {
		if got := problems(s, obj); got != want {
			t.Errorf("from the %s:\n%s\nwant:\n%s", from, got, want)
		}
	}
}
