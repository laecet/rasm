package crd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionOrdering(t *testing.T) {
	order := []string{"v1alpha1", "v1alpha2", "v1beta1", "v1beta2", "v1", "v2"}
	for i := 0; i+1 < len(order); i++ {
		if !versionLess(order[i], order[i+1]) {
			t.Errorf("%s should sort before %s", order[i], order[i+1])
		}
		if versionLess(order[i+1], order[i]) {
			t.Errorf("%s should not sort before %s", order[i+1], order[i])
		}
	}
}

func TestLockRoundTrip(t *testing.T) {
	root := t.TempDir()
	l, err := ReadLock(root)
	if err != nil || len(l.Schemas) != 0 {
		t.Fatalf("empty lock: %+v %v", l, err)
	}
	l.Record("cilium.io/x/v2", "https://example.com/cilium/v1.20.1/crds.yaml", []string{"X"}, []byte("crd"), false)
	if err := l.Write(root); err != nil {
		t.Fatal(err)
	}
	l2, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}
	e := l2.Schemas["cilium.io/x/v2"]
	if e.SourceVersion != "v1.20.1" || e.Kinds[0] != "X" || e.SHA256 == "" || e.Generator != Generator {
		t.Errorf("entry = %+v", e)
	}
}

func TestGenerateWriteAndRegistry(t *testing.T) {
	root := newModule(t)
	src, _ := filepath.Abs(ciliumCRD)
	data, err := ReadManifest(context.Background(), root, src)
	if err != nil {
		t.Fatal(err)
	}
	gen, err := Generate(data, "chart cilium 1.20.1 (https://helm.cilium.io)", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := gen.Changed(root); len(got) != 1 {
		t.Fatalf("before writing, everything is a change: %v", got)
	}
	if _, err := gen.Write(root); err != nil {
		t.Fatal(err)
	}
	Forget(root)
	if got := gen.Changed(root); len(got) != 0 {
		t.Fatalf("after writing, nothing is: %v", got)
	}
	lock, _ := ReadLock(root)
	if e := lock.Schemas["cilium.io/ciliumclusterwidenetworkpolicy/v2"]; e.SourceVersion != "1.20.1" || e.Kinds[0] != "CiliumClusterwideNetworkPolicy" {
		t.Errorf("lock entry = %+v", e)
	}

	// The registry rasm overlays registers the kind; a package that
	// registers it by hand keeps its own entry instead.
	reg, kinds, err := RegistrySource(root, "fleet", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(kinds) != 1 || kinds[0] != "CiliumClusterwideNetworkPolicy" {
		t.Errorf("kinds = %v", kinds)
	}
	for _, want := range []string{"package fleet", `cilium_io_ciliumclusterwidenetworkpolicy_v2 "cilium.io/ciliumclusterwidenetworkpolicy/v2"`, "CiliumClusterwideNetworkPolicy?: [_]: cilium_io_ciliumclusterwidenetworkpolicy_v2.#CiliumClusterwideNetworkPolicy"} {
		if !strings.Contains(string(reg), want) {
			t.Errorf("registry lacks %q:\n%s", want, reg)
		}
	}
	os.WriteFile(filepath.Join(root, "resources.cue"), []byte("package fleet\n\nimport x \"cilium.io/ciliumclusterwidenetworkpolicy/v2\"\n\n#Resources: CiliumClusterwideNetworkPolicy?: [_]: x.#CiliumClusterwideNetworkPolicy\n"), 0o644)
	manual, err := ManualKinds(root)
	if err != nil || !manual["CiliumClusterwideNetworkPolicy"] {
		t.Fatalf("manual kinds = %v, %v", manual, err)
	}
	if reg, kinds, _ := RegistrySource(root, "fleet", manual); strings.Contains(string(reg), "Cilium") || len(kinds) != 0 {
		t.Errorf("a hand-registered kind is left to the package: %v %s", kinds, reg)
	}
}

func TestExtractKeepsOnlyCRDs(t *testing.T) {
	crd, _ := os.ReadFile(ciliumCRD)
	stream := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n---\n" + string(crd) + "\n---\napiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: y\n"
	out, _, err := Extract([]byte(stream))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "kind: CustomResourceDefinition") || strings.Contains(string(out), "ConfigMap") || strings.Contains(string(out), "Deployment") {
		t.Errorf("extract = %.200s", out)
	}
	if none, _, _ := Extract([]byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n")); none != nil {
		t.Error("a stream without CRDs yields nil")
	}
}

// Two API groups defining one kind -- Certificate in cert-manager.io and in
// acm.aws.m.upbound.io -- are registered as a disjunction, each group at its
// newest version.
func TestRegistryJoinsSameKindAcrossGroups(t *testing.T) {
	root := newModule(t)
	write := func(importPath, pkg, kind, apiVersion string) {
		dir := filepath.Join(root, "cue.mod", "gen", filepath.FromSlash(importPath))
		os.MkdirAll(dir, 0o755)
		src := "package " + pkg + "\n\n#" + kind + ": {\n\tapiVersion: \"" + apiVersion + "\"\n\tkind: \"" + kind + "\"\n\tmetadata: name: string\n}\n"
		os.WriteFile(filepath.Join(dir, "types_gen.cue"), []byte(src), 0o644)
	}
	write("cert-manager.io/certificate/v1", "v1", "Certificate", "cert-manager.io/v1")
	write("acm.aws.m.upbound.io/certificate/v1beta1", "v1beta1", "Certificate", "acm.aws.m.upbound.io/v1beta1")
	write("acm.aws.m.upbound.io/certificate/v1beta2", "v1beta2", "Certificate", "acm.aws.m.upbound.io/v1beta2")
	Forget(root)
	reg, kinds, err := RegistrySource(root, "fleet", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(kinds) != 1 {
		t.Fatalf("kinds = %v", kinds)
	}
	// Every version is selectable by apiVersion; each group's newest is a
	// default, so an object naming neither group is ambiguous.
	want := "Certificate?: [_]: *acm_aws_m_upbound_io_certificate_v1beta2.#Certificate | acm_aws_m_upbound_io_certificate_v1beta1.#Certificate | *cert_manager_io_certificate_v1.#Certificate"
	if !strings.Contains(string(reg), want) {
		t.Errorf("registry lacks %q:\n%s", want, reg)
	}
}

// Core kinds come from `cue get go` packages: the registry pins their
// apiVersion and kind, which those packages leave optional, and versions of
// one group default to the newest.
func TestRegistryHandlesCoreKindsAndVersionDefaults(t *testing.T) {
	root := newModule(t)
	write := func(importPath, pkg, body string) {
		dir := filepath.Join(root, "cue.mod", "gen", filepath.FromSlash(importPath))
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "types_go_gen.cue"), []byte("package "+pkg+"\n\n"+body), 0o644)
	}
	write("k8s.io/api/networking/v1", "v1", "#Ingress: {\n\tkind?: string\n\tapiVersion?: string\n\tmetadata?: {name?: string, ...}\n\tspec?: {...}\n}\n#IngressList: {\n\tkind?: string\n\tapiVersion?: string\n\tmetadata?: {...}\n\titems: [...#Ingress]\n}\n#IngressSpec: {rules?: [...]}\n")
	write("k8s.io/api/rbac/v1", "v1", "#Role: {\n\tkind?: string\n\tapiVersion?: string\n\tmetadata?: {...}\n\trules?: [...]\n}\n")
	write("k8s.io/api/rbac/v1beta1", "v1beta1", "#Role: {\n\tkind?: string\n\tapiVersion?: string\n\tmetadata?: {...}\n\trules?: [...]\n}\n")
	Forget(root)
	reg, kinds, err := RegistrySource(root, "fleet", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(kinds, ",") != "Ingress,Role" {
		t.Fatalf("kinds = %v (lists and specs are not objects)", kinds)
	}
	for _, want := range []string{
		`Ingress?: [_]: (k8s_io_api_networking_v1.#Ingress & {apiVersion: "networking.k8s.io/v1", kind: "Ingress"})`,
		`Role?: [_]: *(k8s_io_api_rbac_v1.#Role & {apiVersion: "rbac.authorization.k8s.io/v1", kind: "Role"}) | (k8s_io_api_rbac_v1beta1.#Role & {apiVersion: "rbac.authorization.k8s.io/v1beta1", kind: "Role"})`,
	} {
		if !strings.Contains(string(reg), want) {
			t.Errorf("registry lacks %q:\n%s", want, reg)
		}
	}
}

func TestImportedListsTheModulesOwnImports(t *testing.T) {
	root := newModule(t)
	os.MkdirAll(filepath.Join(root, "config", "acm"), 0o755)
	os.MkdirAll(filepath.Join(root, "deploy"), 0o755)
	os.WriteFile(filepath.Join(root, "config", "acm", "certificate.cue"), []byte("package acm\n\nimport (\n\trec \"route53.aws.m.upbound.io/record/v1beta1\"\n\t\"strings\"\n\tcert \"cert-manager.io/certificate/v1:v1\"\n)\n\nx: rec.#Record & cert.#Certificate & {name: strings.ToLower(\"A\")}\n"), 0o644)
	os.WriteFile(filepath.Join(root, "deploy", "x.cue"), []byte("package x\n\nimport \"ignored.io/x/v1\"\n"), 0o644)
	got, err := Imported(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"route53.aws.m.upbound.io/record/v1beta1", "cert-manager.io/certificate/v1", "strings"} {
		if !got[want] {
			t.Errorf("missing import %q in %v", want, got)
		}
	}
	if got["ignored.io/x/v1"] {
		t.Error("deploy/ is not the module's source")
	}
}

// Two groups sharing a first label define one kind at one version; each
// keeps its own import.
func TestRegistryKeepsGroupsWithOneFirstLabelApart(t *testing.T) {
	root := newModule(t)
	for _, g := range []string{"cloudfront.services.k8s.aws", "cloudfront.aws.m.upbound.io"} {
		dir := filepath.Join(root, "cue.mod", "gen", g, "distribution", "v1alpha1")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		src := "package v1alpha1\n\n#Distribution: {\n\tapiVersion: \"" + g + "/v1alpha1\"\n\tkind: \"Distribution\"\n\tmetadata: name: string\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "types_gen.cue"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	Forget(root)
	reg, _, err := RegistrySource(root, "fleet", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`cloudfront_services_k8s_aws_distribution_v1alpha1 "cloudfront.services.k8s.aws/distribution/v1alpha1"`,
		`cloudfront_aws_m_upbound_io_distribution_v1alpha1 "cloudfront.aws.m.upbound.io/distribution/v1alpha1"`,
		"Distribution?: [_]: *cloudfront_aws_m_upbound_io_distribution_v1alpha1.#Distribution | *cloudfront_services_k8s_aws_distribution_v1alpha1.#Distribution",
	} {
		if !strings.Contains(string(reg), want) {
			t.Errorf("registry lacks %q:\n%s", want, reg)
		}
	}
}

func TestManualKindsReadQuotedLabelsAndRejectComputedOnes(t *testing.T) {
	kinds, err := kindsRegisteredIn("a.cue", []byte(`package fleet

#Resources: {
	@experimental()
	let w = "x"
	Widget?: [_]: _
	"Gadget"?: [_]: _
	[string]: _
	...
}
#Resources: Thing?: [_]: _
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(kinds, ","); got != "Widget,Gadget,Thing" {
		t.Errorf("kinds = %s", got)
	}
	for _, src := range []string{
		"package fleet\n\n#Resources: {for k in [\"A\"] {(k)?: [_]: _}}\n",
		"package fleet\n\n_k: \"A\"\n#Resources: {(_k)?: [_]: _}\n",
	} {
		if _, err := kindsRegisteredIn("b.cue", []byte(src)); err == nil || !strings.Contains(err.Error(), "literally") {
			t.Errorf("%q: want an error asking for a literal kind, got %v", src, err)
		}
	}
}

// Kubernetes' own kinds are registered with nothing vendored; a vendored
// schema replaces the built-in one of its API group, and stands beside that
// of another.
func TestRegistryHasKubernetesOwnKinds(t *testing.T) {
	root := newModule(t)
	reg, kinds, err := RegistrySource(root, "fleet", map[string]bool{"Pod": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(kinds) != 0 {
		t.Errorf("kinds = %v; want only the vendored ones", kinds)
	}
	for _, want := range []string{
		`ConfigMap?: [_]: {apiVersion: "v1", kind: "ConfigMap", ...}`,
		`HorizontalPodAutoscaler?: [_]: {apiVersion: *"autoscaling/v2" | "autoscaling/v1", kind: "HorizontalPodAutoscaler", ...}`,
	} {
		if !strings.Contains(string(reg), want) {
			t.Errorf("registry lacks %q", want)
		}
	}
	if strings.Contains(string(reg), "Pod?:") {
		t.Error("a kind the package registers itself is registered again")
	}

	for group, api := range map[string]string{"serving.knative.dev": "serving.knative.dev/v1", "k8s.io/api/apps": "apps/v1"} {
		kind := map[string]string{"serving.knative.dev": "Service", "k8s.io/api/apps": "Deployment"}[group]
		dir := filepath.Join(root, "cue.mod", "gen", filepath.FromSlash(group), "v1")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		src := "package v1\n\n#" + kind + ": {\n\tapiVersion: \"" + api + "\"\n\tkind: \"" + kind + "\"\n\tmetadata: name: string\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "types_gen.cue"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	Forget(root)
	if reg, _, err = RegistrySource(root, "fleet", nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`Deployment?: [_]: k8s_io_api_apps_v1.#Deployment` + "\n",
		`Service?: [_]: *serving_knative_dev_v1.#Service | *{apiVersion: "v1", kind: "Service", ...}`,
	} {
		if !strings.Contains(string(reg), want) {
			t.Errorf("registry lacks %q:\n%s", want, reg)
		}
	}
}
