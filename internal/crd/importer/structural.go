package importer

// newStructuralSchema and dropPreserveUnknownFieldsFalse are the two
// functions importer.go needs from timoni's internal/engine/crd_validator.go
// (same version and license as importer.go). They only check that a version's
// schema is structural, as the API server would; the result is discarded.

import (
	"encoding/json"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apiextschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
)

// newStructuralSchema converts an OpenAPI v3 schema into a Kubernetes
// structural schema. 'x-kubernetes-preserve-unknown-fields: false' markers,
// equivalent to undefined, are removed from the schema.
func newStructuralSchema(openAPISchema map[string]any) (*apiextschema.Structural, *apiextensions.JSONSchemaProps, error) {
	dropPreserveUnknownFieldsFalse(openAPISchema)
	data, err := json.Marshal(openAPISchema)
	if err != nil {
		return nil, nil, err
	}

	var v1Props apiextensionsv1.JSONSchemaProps
	if err := json.Unmarshal(data, &v1Props); err != nil {
		return nil, nil, err
	}

	var props apiextensions.JSONSchemaProps
	if err := apiextensionsv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(&v1Props, &props, nil); err != nil {
		return nil, nil, err
	}

	structural, err := apiextschema.NewStructural(&props)
	if err != nil {
		return nil, nil, err
	}
	return structural, &props, nil
}

// dropPreserveUnknownFieldsFalse removes the 'x-kubernetes-preserve-unknown-fields: false'
// entries at any depth of the schema.
func dropPreserveUnknownFieldsFalse(node any) {
	switch n := node.(type) {
	case map[string]any:
		if v, ok := n["x-kubernetes-preserve-unknown-fields"].(bool); ok && !v {
			delete(n, "x-kubernetes-preserve-unknown-fields")
		}
		for _, v := range n {
			dropPreserveUnknownFieldsFalse(v)
		}
	case []any:
		for _, v := range n {
			dropPreserveUnknownFieldsFalse(v)
		}
	}
}
