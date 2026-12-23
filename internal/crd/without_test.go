package crd

import (
	"strings"
	"testing"
)

const twoCRDs = `---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: nodepools.karpenter.sh
spec:
  group: karpenter.sh
  names: {kind: NodePool, plural: nodepools}
  scope: Cluster
  versions: [{name: v1, served: true, storage: true, schema: {openAPIV3Schema: {type: object}}}]
---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: aksnodeclasses.karpenter.azure.com
spec:
  group: karpenter.azure.com
  names: {kind: AKSNodeClass, plural: aksnodeclasses}
  scope: Cluster
  versions: [{name: v1beta1, served: true, storage: true, schema: {openAPIV3Schema: {type: object}}}]
`

func TestWithoutDropsTheNamedCRDs(t *testing.T) {
	out, dropped, err := Without([]byte(twoCRDs), map[string]bool{"nodepools.karpenter.sh": true, "absent.example.com": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(dropped) != 1 || dropped[0] != "nodepools.karpenter.sh" {
		t.Fatalf("dropped = %v", dropped)
	}
	if strings.Contains(string(out), "nodepools.karpenter.sh") || !strings.Contains(string(out), "aksnodeclasses.karpenter.azure.com") {
		t.Fatalf("out:\n%s", out)
	}
}

func TestWithoutEverythingIsNil(t *testing.T) {
	out, _, err := Without([]byte(twoCRDs), map[string]bool{"nodepools.karpenter.sh": true, "aksnodeclasses.karpenter.azure.com": true})
	if err != nil || out != nil {
		t.Fatalf("out = %q, err = %v", out, err)
	}
}
