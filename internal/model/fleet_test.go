package model

import (
	"encoding/json"
	"strings"
	"testing"
)

// examples/fleet is the multi-package layout at small scale. Loading it is
// offline (charts are only pulled at render time), so it doubles as the
// regression test for that layout.
func TestFleetExampleLoads(t *testing.T) {
	f, err := Load("../../examples/fleet")
	if err != nil {
		t.Fatal(err)
	}
	perCluster := map[string][]string{}
	for _, i := range f.Instances {
		perCluster[i.Cluster.Name] = append(perCluster[i.Cluster.Name], i.Instance)
	}
	if len(perCluster) != 3 || len(f.Instances) != 3*3+1 {
		t.Fatalf("clusters=%d instances=%d; want 3 clusters, 10 instances", len(perCluster), len(f.Instances))
	}
	if got := strings.Join(perCluster["aws-eu-dev"], ","); got != "gateway-api,network-policies,podinfo,podinfo-canary" {
		t.Errorf("aws-eu-dev instances = %s", got)
	}

	var canary, plain *Instance
	for i := range f.Instances {
		in := &f.Instances[i]
		if in.Cluster.Name != "aws-eu-dev" {
			continue
		}
		switch in.Instance {
		case "podinfo-canary":
			canary = in
		case "podinfo":
			plain = in
		}
	}
	if canary == nil || plain == nil {
		t.Fatal("aws-eu-dev should deploy podinfo twice")
	}
	if canary.Component != "podinfo" || canary.Namespace != "podinfo-canary" || canary.SyncWave != 3 {
		t.Errorf("canary: component=%q ns=%q wave=%d", canary.Component, canary.Namespace, canary.SyncWave)
	}
	if plain.Namespace != "podinfo" || plain.SyncWave != 2 {
		t.Errorf("podinfo: ns=%q wave=%d", plain.Namespace, plain.SyncWave)
	}
	var vals struct {
		ReplicaCount int `json:"replicaCount"`
		UI           struct {
			Message string `json:"message"`
		} `json:"ui"`
	}
	json.Unmarshal(canary.Charts[0].Values, &vals)
	if vals.ReplicaCount != 2 || vals.UI.Message != "canary" {
		t.Errorf("canary values = %+v; want the wave entry's parameters", vals)
	}
	json.Unmarshal(plain.Charts[0].Values, &vals)
	if vals.ReplicaCount != 1 || vals.UI.Message != "hello from aws-eu-dev" {
		t.Errorf("podinfo values = %+v; want the defaults", vals)
	}
	if plain.Cluster.Path != "aws/eu-central-1/dev/aws-eu-dev" || plain.Cluster.Fields["env"] != "dev" || !plain.Cluster.HasRootApplication() {
		t.Errorf("cluster adapter: %+v", plain.Cluster)
	}
	kinds := func(in *Instance) string {
		var ks []string
		for _, r := range in.Resources {
			var m struct {
				Kind string `json:"kind"`
			}
			json.Unmarshal(r, &m)
			ks = append(ks, m.Kind)
		}
		return strings.Join(ks, ",")
	}
	if k := kinds(canary); k != "ConfigMap,Namespace" {
		t.Errorf("canary resources = %s; want the ConfigMap from config.cue and the declared Namespace", k)
	}
	var app map[string]any
	json.Unmarshal(plain.Application, &app)
	if app["metadata"].(map[string]any)["labels"].(map[string]any)["example.com/layer"] != "app" {
		t.Errorf("application overrides from schema.cue missing: %s", plain.Application)
	}
}
