package model

import (
	"strings"
	"testing"
)

func TestNoCredentialsRejectsLoginsInSourceURLs(t *testing.T) {
	fine := []string{
		"", "https://charts.jetstack.io", "oci://ghcr.io/org/charts",
		"git@github.com:org/repo.git", "ssh://git@github.com/org/repo.git",
		"git::ssh://git@github.com/org/repo.git//charts/x?ref=v1",
		"github.com/org/repo//manifests?ref=v1",
	}
	for _, s := range fine {
		if err := NoCredentials(s); err != nil {
			t.Errorf("%q should pass: %v", s, err)
		}
	}
	bad := map[string]string{
		"https://alice:s3cret@charts.example.com":        "password",
		"https://ghp_token@github.com/org/repo.git":      "login",
		"oci://user:pass@ghcr.io/org":                    "password",
		"git::https://x-access-token:tok@github.com/o/r": "password",
		"ssh://git:pw@host/repo":                         "password",
	}
	for s, want := range bad {
		err := NoCredentials(s)
		if err == nil {
			t.Errorf("%q should be rejected", s)
			continue
		}
		if !strings.Contains(err.Error(), "carries a "+want) || strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "ghp_token") || strings.Contains(err.Error(), "tok@") {
			t.Errorf("%q: message must name the problem and hide the secret: %v", s, err)
		}
	}
	c := Chart{Name: "x", Version: "1", Repo: "https://bob:pw@charts.example.com"}
	if err := validateChartSource(0, &c, t.TempDir()); err == nil || !strings.Contains(err.Error(), "`repo`") {
		t.Errorf("chart validation should report the field: %v", err)
	}
}

func TestChartKustomizeMayNotNameResources(t *testing.T) {
	for field, raw := range map[string]string{
		"resources":                   `{"resources":["extra.yaml"]}`,
		"bases":                       `{"bases":["extra/"]}`,
		"components":                  `{"components":["comp/"]}`,
		"helmCharts":                  `{"helmCharts":[{"name":"x"}]}`,
		"helmChartInflationGenerator": `{"helmChartInflationGenerator":[{"name":"x"}]}`,
		"configMapGenerator":          `{"configMapGenerator":[{"name":"g","literals":["a=b"]}]}`,
		"secretGenerator":             `{"secretGenerator":[{"name":"s","literals":["a=b"]}]}`,
		"generators":                  `{"generators":["gen.yaml"]}`,
	} {
		c := Chart{Name: "x", Kustomize: []byte(raw)}
		err := validateChartKustomize(0, &c)
		if err == nil || !strings.Contains(err.Error(), "`kustomize."+field+"`") {
			t.Errorf("%s should be rejected by name: %v", field, err)
		}
	}
	for _, raw := range []string{"", "null"} {
		c := Chart{Name: "x", Kustomize: []byte(raw)}
		if err := validateChartKustomize(0, &c); err != nil || c.Kustomize != nil {
			t.Errorf("%q: want no kustomization and no error, got %v %q", raw, err, c.Kustomize)
		}
	}
	for _, raw := range []string{`{"commonLabels":{"a":"b"}}`, `{"crds":["crd.yaml"]}`} {
		c := Chart{Name: "x", Kustomize: []byte(raw)}
		if err := validateChartKustomize(0, &c); err != nil {
			t.Errorf("%s adds no object and should pass: %v", raw, err)
		}
	}
}
