package render

import (
	"strings"
	"testing"
)

const messy = `# Source: chart/templates/deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  namespace: web
  name: app
  labels:
    b: "2"
    a: "1"
spec:
  replicas: 1
---
# Source: chart/templates/notes.yaml
---
kind: Namespace
apiVersion: v1
metadata:
  name: web
---
apiVersion: cilium.io/v2
kind: CiliumNetworkPolicy
metadata:
  name: app
  namespace: web
spec:
  endpointSelector: {}
`

func TestNormalizeIsKustomizeCanonicalForm(t *testing.T) {
	out, err := normalize(messy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "# Source") {
		t.Errorf("comments survived:\n%s", out)
	}
	var kinds []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "kind: ") {
			kinds = append(kinds, strings.TrimPrefix(line, "kind: "))
		}
	}
	if got := strings.Join(kinds, ","); got != "Namespace,Deployment,CiliumNetworkPolicy" {
		t.Errorf("document order = %s; want kustomize's legacy order", got)
	}
	// Keys sorted: apiVersion before kind, a before b, labels before name.
	if !strings.HasPrefix(out, "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: web\n---\napiVersion: apps/v1\nkind: Deployment\nmetadata:\n  labels:\n    a: \"1\"\n    b: \"2\"\n  name: app\n  namespace: web\n") {
		t.Errorf("not in canonical form:\n%s", out)
	}
	if out2, _ := normalize(out); out2 != out {
		t.Errorf("normalisation is not idempotent")
	}
	if out, err := normalize(""); err != nil || out != "" {
		t.Errorf("empty input: %q, %v", out, err)
	}
}

func TestNormalizeRejectsDuplicateObjects(t *testing.T) {
	dup := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n  namespace: a\n---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n  namespace: a\n"
	if _, err := normalize(dup); err == nil {
		t.Fatal("two objects with one identity must fail, as they would in the cluster")
	}
}
