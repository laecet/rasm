package model

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"
)

const groupedClusters = `package clusters

All: [NAME=string]: {name: NAME, waves: [...]}
All: "c1": waves: [
	{components: [{name: "base"}]},
	{components: [
		{name: "app", instance: "base", group: "tenants", parameters: tenant: "a"},
		{name: "app", instance: "app-b", group: "tenants", namespace: "custom-b", parameters: tenant: "b"},
	]},
]
`

// The tenant Applications carry a prefix so the grouped "base" does not
// collide with the ungrouped one.
const prefixedApp = `package fleet

Component: #Component & {
	instance: _
	application: metadata: name: "tenant-\(instance)"
}
`

// The module's #Component closes `application`; the override needs it open.
const openApplicationSchema = `package fleet

#Component: {
	name:     _
	instance: _
	layer:    "infra" | "app" | *"infra"
	application: {
		metadata: {labels: "example.com/layer": layer, ...}
		spec: syncPolicy: automated: prune: true
		...
	}
}
`

func TestGroupedInstancesRenderUnderTheirGroup(t *testing.T) {
	f, err := Load(writeModule(t, map[string]string{
		"schema.cue":              openApplicationSchema,
		"clusters/clusters.cue":   groupedClusters,
		"components/app/name.cue": prefixedApp,
	}))
	if err != nil {
		t.Fatal(err)
	}
	bySlug := map[string]Instance{}
	for _, i := range f.Instances {
		bySlug[i.Slug()] = i
	}
	if len(bySlug) != 3 {
		t.Fatalf("slugs = %v; want base, tenants/base and tenants/app-b", bySlug)
	}
	a := bySlug["tenants/base"]
	if a.Group != "tenants" || a.Instance != "base" || a.Component != "app" {
		t.Errorf("tenants/base = %+v", a)
	}
	if a.ApplicationName() != "tenant-base" {
		t.Errorf("ApplicationName = %q; want the component's override", a.ApplicationName())
	}
	if a.Namespace != "base" {
		t.Errorf("namespace = %q; want the instance name, the group does not reach it", a.Namespace)
	}
	if b := bySlug["tenants/app-b"]; b.Namespace != "custom-b" {
		t.Errorf("app-b namespace = %q; want the wave entry's override", b.Namespace)
	}
	if base := bySlug["base"]; base.Group != "" || base.ApplicationName() != "base" {
		t.Errorf("ungrouped base = %+v", base)
	}
}

func TestClusterParametersAreKeyedByGroupAndInstance(t *testing.T) {
	f, err := Load(writeModule(t, map[string]string{
		"schema.cue":              openApplicationSchema,
		"components/app/name.cue": prefixedApp,
		"params.cue": `package fleet

// "base" would conflict with the grouped app's tenant: "a" if the lookup
// ignored the group; "tenants/app-b" is the grouped entry's own slot.
clusters: c1: parameters: {
	"base":          tenant: "cluster-base"
	"tenants/app-b": tenant: "from-cluster"
}
`,
		"clusters/clusters.cue": `package clusters

All: [NAME=string]: {name: NAME, waves: [...]}
All: "c1": waves: [
	{components: [{name: "base"}]},
	{components: [
		{name: "app", instance: "base", group: "tenants", parameters: tenant: "a"},
		{name: "app", instance: "app-b", group: "tenants"},
	]},
]
`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	var c cm
	for _, i := range f.Instances {
		switch i.Slug() {
		case "tenants/base":
			json.Unmarshal(i.Resources[0], &c)
			if c.Data["tenant"] != "a" {
				t.Errorf("tenants/base tenant = %q; want the wave entry's, untouched by parameters.base", c.Data["tenant"])
			}
		case "tenants/app-b":
			json.Unmarshal(i.Resources[0], &c)
			if c.Data["tenant"] != "from-cluster" {
				t.Errorf("tenants/app-b tenant = %q; want parameters[\"tenants/app-b\"]", c.Data["tenant"])
			}
		}
	}
}

func TestGroupedApplicationNamesMustStayDistinct(t *testing.T) {
	_, err := Load(writeModule(t, map[string]string{"clusters/clusters.cue": groupedClusters}))
	if err == nil || !strings.Contains(err.Error(), `Application "base" is produced twice`) {
		t.Fatalf("err = %v; want the name clash between base and tenants/base", err)
	}
}

func TestDuplicateInstanceWithinAGroupIsAnError(t *testing.T) {
	_, err := Load(writeModule(t, map[string]string{
		"clusters/clusters.cue": `package clusters

All: [NAME=string]: {name: NAME, waves: [...]}
All: "c1": waves: [{components: [
	{name: "app", instance: "x", group: "tenants", parameters: tenant: "a"},
	{name: "app", instance: "x", group: "tenants", parameters: tenant: "b"},
]}]
`,
	}))
	if err == nil || !strings.Contains(err.Error(), `instance "x" is deployed twice in group "tenants"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestGroupMayNotShareAnUngroupedInstanceName(t *testing.T) {
	_, err := Load(writeModule(t, map[string]string{
		"clusters/clusters.cue": `package clusters

All: [NAME=string]: {name: NAME, waves: [...]}
All: "c1": waves: [{components: [
	{name: "base"},
	{name: "app", instance: "x", group: "base", parameters: tenant: "a"},
]}]
`,
	}))
	if err == nil || !strings.Contains(err.Error(), `instance "base" (component "base") and group "base" share a name`) {
		t.Fatalf("err = %v", err)
	}
}

func TestGroupMustBeADirectoryName(t *testing.T) {
	_, err := Load(writeModule(t, map[string]string{
		"clusters/clusters.cue": `package clusters

All: [NAME=string]: {name: NAME, waves: [...]}
All: "c1": waves: [{components: [{name: "app", instance: "x", group: "a/b", parameters: tenant: "a"}]}]
`,
	}))
	if err == nil || !strings.Contains(err.Error(), `group: "a/b" is not a directory name`) {
		t.Fatalf("err = %v", err)
	}
}

func TestInstanceAndGroupMayNotLeaveTheClusterTree(t *testing.T) {
	for entry, want := range map[string]string{
		`{name: "app", instance: "../../escaped", parameters: tenant: "a"}`:  `instance: "../../escaped" is not a directory name`,
		`{name: "app", instance: "..", parameters: tenant: "a"}`:             `instance: ".." is not a directory name`,
		`{name: "app", instance: "x", group: "..", parameters: tenant: "a"}`: `group: ".." is not a directory name`,
	} {
		_, err := Load(writeModule(t, map[string]string{
			"clusters/clusters.cue": "package clusters\n\nAll: [NAME=string]: {name: NAME, waves: [...]}\nAll: \"c1\": waves: [{components: [" + entry + "]}]\n",
		}))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v; want %s", entry, err, want)
		}
	}
}

func slugsOf(f *Fleet) []string {
	var out []string
	for _, i := range f.Instances {
		out = append(out, i.Slug())
	}
	sort.Strings(out)
	return out
}

// Only evaluates the instances it keeps and, for a grouped one, the rest of
// its group, whose sync waves the group's Application takes.
func TestOnlyEvaluatesTheSelectionAndItsGroup(t *testing.T) {
	root := writeModule(t, nil)
	f, err := LoadWith(root, Options{Only: func(_ Cluster, instance, _ string) bool { return instance == "app-a" }})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(slugsOf(f), ","); got != "app-a" || f.Evaluated != 1 {
		t.Fatalf("ungrouped: instances %q, evaluated %d; want app-a, 1", got, f.Evaluated)
	}

	grouped := writeModule(t, map[string]string{
		"schema.cue":              openApplicationSchema,
		"clusters/clusters.cue":   groupedClusters,
		"components/app/name.cue": prefixedApp,
	})
	g, err := LoadWith(grouped, Options{Only: func(_ Cluster, _, slug string) bool { return slug == "tenants/app-b" }})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(slugsOf(g), ","); got != "tenants/app-b,tenants/base" {
		t.Fatalf("grouped: instances %q; want both members of tenants and not the ungrouped base", got)
	}
}

// The root Application lives beside the others in Argo CD's namespace, so
// its name is claimed like theirs.
func TestRootApplicationNameIsClaimed(t *testing.T) {
	for clusters, want := range map[string]string{
		`All: "c1": {application: {}, waves: [{components: [{name: "app", instance: "c1", parameters: tenant: "a"}]}]}`:                 `Application "c1" is produced twice (the cluster's root Application and instance "c1")`,
		`All: "c1": {application: metadata: name: "x", waves: [{components: [{name: "app", instance: "x", parameters: tenant: "a"}]}]}`: `Application "x" is produced twice (the cluster's root Application and instance "x")`,
		`All: "c1": {application: {}, waves: [{components: [{name: "app", instance: "x", group: "c1", parameters: tenant: "a"}]}]}`:     `Application "c1" is produced twice (the cluster's root Application and group "c1")`,
	} {
		_, err := Load(writeModule(t, map[string]string{
			"clusters/clusters.cue": "package clusters\n\nAll: [NAME=string]: {name: NAME, waves: [...], ...}\n" + clusters + "\n",
			"platform.cue": `package fleet

import fleet "example.com/fleet/clusters"

clusters: {
	for c in fleet.All {
		(c.name): {
			name: c.name, cloud: "aws", region: "eu-central-1", env: "dev", path: "aws/\(c.name)", clusterID: 1
			repoURL: "https://example.com/repo", kubernetesVersion: "v1.36.2", waves: c.waves, application: c.application
		}
	}
}
`,
		}))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s:\nerr = %v\nwant %s", clusters, err, want)
		}
	}
}

// The cluster's name is the root Application's file name.
func TestClusterNameMustBeAFileName(t *testing.T) {
	_, err := Load(writeModule(t, map[string]string{
		"platform.cue": `package fleet

clusters: x: {
	name: "../../escaped", cloud: "aws", region: "eu-central-1", env: "dev", path: "aws/c1", clusterID: 1
	repoURL: "https://example.com/repo", kubernetesVersion: "v1.36.2", waves: [{components: [{name: "base"}]}]
}
`,
	}))
	if err == nil || !strings.Contains(err.Error(), "`name` \"../../escaped\" is not a file name") {
		t.Fatalf("err = %v", err)
	}
}
