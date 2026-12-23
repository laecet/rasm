package emit

import (
	"fmt"
	"slices"
	"sort"

	yamlv3 "gopkg.in/yaml.v3"
)

// CRDScopes reports, by "group/Kind", whether each CustomResourceDefinition in
// docs defines a namespaced kind.
func CRDScopes(docs []Doc) map[string]bool {
	scopes := map[string]bool{}
	for _, d := range docs {
		if d.Kind != "CustomResourceDefinition" || d.Group != "apiextensions.k8s.io" {
			continue
		}
		var crd struct {
			Spec struct {
				Group, Scope string
				Names        struct{ Kind string }
			}
		}
		if yamlv3.Unmarshal([]byte(d.Text), &crd) == nil && crd.Spec.Names.Kind != "" {
			scopes[crd.Spec.Group+"/"+crd.Spec.Names.Kind] = crd.Spec.Scope != "Cluster"
		}
	}
	return scopes
}

// WithNamespace gives every namespaced object in docs that names no namespace,
// or an empty one, ns, as Argo CD does when it syncs; scopes adds custom kinds.
// Unknown lists, as "group/Kind", the kinds of namespace-less objects whose
// scope neither the built-in schema nor scopes knows; they are left as written.
func WithNamespace(docs []Doc, ns string, scopes map[string]bool) (out []Doc, unknown []string, err error) {
	if ns == "" {
		return docs, nil, nil
	}
	out = make([]Doc, len(docs))
	for i, d := range docs {
		out[i] = d
		if !d.IsResource() || d.Namespace != "" {
			continue
		}
		isNS, known := namespaced(d.Group, d.Kind, scopes)
		if !known && !slices.Contains(unknown, d.Group+"/"+d.Kind) {
			unknown = append(unknown, d.Group+"/"+d.Kind)
		}
		if !isNS {
			continue
		}
		root, err := decodeObject(d.Text)
		if err != nil {
			return nil, nil, fmt.Errorf("%s %s: %w", d.Kind, d.Name, err)
		}
		meta := mapping(root, "metadata")
		name := yamlv3.Node{Kind: yamlv3.ScalarNode, Tag: "!!str", Value: ns}
		if v := value(meta, "namespace"); v != nil {
			*v = name
		} else {
			meta.Content = append(meta.Content,
				&yamlv3.Node{Kind: yamlv3.ScalarNode, Tag: "!!str", Value: "namespace"}, &name)
		}
		if out[i].Text, err = encodeObject(root); err != nil {
			return nil, nil, fmt.Errorf("%s %s: %w", d.Kind, d.Name, err)
		}
		out[i].Namespace = ns
	}
	sort.Strings(unknown)
	return out, unknown, nil
}

// namespaced reports whether a kind lives in a namespace, by the built-in
// kinds, else by scopes, and whether either knows the kind.
func namespaced(group, kind string, scopes map[string]bool) (ns, known bool) {
	if ns, known = builtins[group+"/"+kind]; known {
		return ns, true
	}
	ns, known = scopes[group+"/"+kind]
	return ns, known
}

// A fixed table, not kyaml's schema: see docs/design.md, "Namespaces".
var builtins = map[string]bool{
	"/ComponentStatus":       false,
	"/ConfigMap":             true,
	"/Endpoints":             true,
	"/Event":                 true,
	"/LimitRange":            true,
	"/Namespace":             false,
	"/Node":                  false,
	"/PersistentVolume":      false,
	"/PersistentVolumeClaim": true,
	"/Pod":                   true,
	"/PodTemplate":           true,
	"/ReplicationController": true,
	"/ResourceQuota":         true,
	"/Secret":                true,
	"/Service":               true,
	"/ServiceAccount":        true,
	"admissionregistration.k8s.io/MutatingAdmissionPolicy":          false,
	"admissionregistration.k8s.io/MutatingAdmissionPolicyBinding":   false,
	"admissionregistration.k8s.io/MutatingWebhookConfiguration":     false,
	"admissionregistration.k8s.io/ValidatingAdmissionPolicy":        false,
	"admissionregistration.k8s.io/ValidatingAdmissionPolicyBinding": false,
	"admissionregistration.k8s.io/ValidatingWebhookConfiguration":   false,
	"apiextensions.k8s.io/CustomResourceDefinition":                 false,
	"apiregistration.k8s.io/APIService":                             false,
	"apps/ControllerRevision":                                       true,
	"apps/DaemonSet":                                                true,
	"apps/Deployment":                                               true,
	"apps/ReplicaSet":                                               true,
	"apps/StatefulSet":                                              true,
	"autoscaling/HorizontalPodAutoscaler":                           true,
	"batch/CronJob":                                                 true,
	"batch/Job":                                                     true,
	"certificates.k8s.io/CertificateSigningRequest":                 false,
	"certificates.k8s.io/ClusterTrustBundle":                        false,
	"coordination.k8s.io/Lease":                                     true,
	"coordination.k8s.io/LeaseCandidate":                            true,
	"discovery.k8s.io/EndpointSlice":                                true,
	"events.k8s.io/Event":                                           true,
	"extensions/Ingress":                                            true,
	"flowcontrol.apiserver.k8s.io/FlowSchema":                       false,
	"flowcontrol.apiserver.k8s.io/PriorityLevelConfiguration":       false,
	"networking.k8s.io/IPAddress":                                   false,
	"networking.k8s.io/Ingress":                                     true,
	"networking.k8s.io/IngressClass":                                false,
	"networking.k8s.io/NetworkPolicy":                               true,
	"networking.k8s.io/ServiceCIDR":                                 false,
	"node.k8s.io/RuntimeClass":                                      false,
	"policy/PodDisruptionBudget":                                    true,
	"policy/PodSecurityPolicy":                                      false,
	"rbac.authorization.k8s.io/ClusterRole":                         false,
	"rbac.authorization.k8s.io/ClusterRoleBinding":                  false,
	"rbac.authorization.k8s.io/Role":                                true,
	"rbac.authorization.k8s.io/RoleBinding":                         true,
	"resource.k8s.io/DeviceClass":                                   false,
	"resource.k8s.io/ResourceClaim":                                 true,
	"resource.k8s.io/ResourceClaimTemplate":                         true,
	"resource.k8s.io/ResourceSlice":                                 false,
	"scheduling.k8s.io/PriorityClass":                               false,
	"storage.k8s.io/CSIDriver":                                      false,
	"storage.k8s.io/CSINode":                                        false,
	"storage.k8s.io/CSIStorageCapacity":                             true,
	"storage.k8s.io/StorageClass":                                   false,
	"storage.k8s.io/VolumeAttachment":                               false,
	"storage.k8s.io/VolumeAttributesClass":                          false,
	"storagemigration.k8s.io/StorageVersionMigration":               false,
}
