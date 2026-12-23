package model

import "testing"

func TestSelectorMatchesFlattenedFields(t *testing.T) {
	cl := Cluster{Name: "aws-eu-dev", Fields: map[string]string{"name": "aws-eu-dev", "cloud": "aws", "environment.name": "dev", "clusterID": "1"}}
	for _, tc := range []struct {
		sel  string
		want bool
	}{
		{"cloud=aws", true},
		{"cloud=gcp", false},
		{"cloud!=gcp", true},
		{"cloud=aws,environment.name=dev", true},
		{"cloud=aws,environment.name=prod", false},
		{"clusterID=1", true},
		{"missing=x", false},
		{"missing!=x", true},
		{"name=aws-eu-dev", true},
	} {
		sel, err := ParseSelector(tc.sel)
		if err != nil {
			t.Fatalf("%s: %v", tc.sel, err)
		}
		if got := sel.Match(cl); got != tc.want {
			t.Errorf("%s: match = %v, want %v", tc.sel, got, tc.want)
		}
	}
	for _, bad := range []string{"", "cloud", "=aws", "!=aws"} {
		if _, err := ParseSelector(bad); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

func TestClusterFieldsAreFlattened(t *testing.T) {
	f, err := Load("../../examples/fleet")
	if err != nil {
		t.Fatal(err)
	}
	var dev Cluster
	for _, i := range f.Instances {
		if i.Cluster.Name == "aws-eu-dev" {
			dev = i.Cluster
			break
		}
	}
	for k, want := range map[string]string{"name": "aws-eu-dev", "cloud": "aws", "region": "eu-central-1", "environment.name": "dev", "clusterID": "1"} {
		if got := dev.Fields[k]; got != want {
			t.Errorf("Fields[%q] = %q, want %q (have %v)", k, got, want, dev.Fields)
		}
	}
	if _, ok := dev.Fields["waves"]; ok {
		t.Error("waves must not be a selectable field")
	}
	for _, i := range f.Instances {
		if i.Path == "" {
			t.Errorf("%s/%s: Path unset", i.Cluster.Name, i.Instance)
		}
	}
}
