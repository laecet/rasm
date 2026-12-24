package main

import (
	"encoding/json"
	"testing"

	yamlv3 "gopkg.in/yaml.v3"

	"github.com/laecet/rasm/v2/internal/cache"
	"github.com/laecet/rasm/v2/internal/emit"
	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/render"
)

// An object without a namespace gets the one the instance's Application syncs
// into, which the component's `application` may override.
func TestObjectsTakeTheApplicationsDestination(t *testing.T) {
	r := render.New(nil, t.TempDir(), t.TempDir(), cache.New(t.TempDir(), true), false)
	for application, want := range map[string]string{
		"":                          "app",
		`{"metadata":{"name":"x"}}`: "app",
		`{"spec":{"destination":{"name":"other"}}}`:           "app",
		`{"spec":{"destination":{"namespace":"monitoring"}}}`: "monitoring",
		`{"spec":{"destination":{"namespace":""}}}`:           "",
	} {
		inst := model.Instance{Instance: "app", Namespace: "app", Application: json.RawMessage(application),
			Resources: []json.RawMessage{json.RawMessage(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"c"},"data":{"a":"\n  x\ny\n"}}`)}}
		docs, err := renderDocs(r, nil, inst)
		if err != nil {
			t.Fatalf("%s: %v", application, err)
		}
		if len(docs) != 1 || docs[0].Namespace != want {
			t.Errorf("application %s: got %+v, want namespace %q", application, docs, want)
		}
		var got struct{ Data map[string]string }
		if err := yamlv3.Unmarshal(emit.Single(docs), &got); err != nil || got.Data["a"] != "\n  x\ny\n" {
			t.Errorf("application %s: the value became %q (%v)", application, got.Data["a"], err)
		}
	}
}
