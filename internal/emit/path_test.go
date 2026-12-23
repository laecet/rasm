package emit

import (
	"path/filepath"
	"testing"
)

func TestResourcePath(t *testing.T) {
	cases := []struct {
		doc  Doc
		want string
	}{
		{Doc{Kind: "Deployment", Group: "apps", Namespace: "kube-system", Name: "metrics-server"},
			"kube-system/metrics-server/Deployment.apps.yaml"},
		{Doc{Kind: "Service", Namespace: "kube-system", Name: "metrics-server"},
			"kube-system/metrics-server/Service.yaml"},
		{Doc{Kind: "ClusterRole", Group: "rbac.authorization.k8s.io", Name: "system:metrics-server"},
			"_cluster_scoped/system_metrics-server/ClusterRole.rbac.authorization.k8s.io.yaml"},
		{Doc{Kind: "ClusterProviderConfig", Group: "aws.m.upbound.io", Name: "default"},
			"_cluster_scoped/default/ClusterProviderConfig.aws.m.upbound.io.yaml"},
		{Doc{Kind: "ClusterProviderConfig", Group: "kubernetes.m.crossplane.io", Name: "default"},
			"_cluster_scoped/default/ClusterProviderConfig.kubernetes.m.crossplane.io.yaml"},
		{Doc{Kind: "CiliumClusterwideNetworkPolicy", Group: "cilium.io", Name: "allow-dns"},
			"_cluster_scoped/allow-dns/CiliumClusterwideNetworkPolicy.cilium.io.yaml"},
	}
	for _, tc := range cases {
		if got := filepath.ToSlash(ResourcePath(tc.doc)); got != tc.want {
			t.Errorf("%s/%s %s/%s:\n got %s\nwant %s", tc.doc.Group, tc.doc.Kind, tc.doc.Namespace, tc.doc.Name, got, tc.want)
		}
	}
}

func TestSplitRefusesToOverwrite(t *testing.T) {
	a := Doc{Kind: "ConfigMap", Namespace: "x", Name: "same", Text: "a"}
	b := Doc{Kind: "ConfigMap", Namespace: "x", Name: "same", Text: "b"}
	if _, err := Split([]Doc{a, b}); err == nil {
		t.Fatal("two objects mapping to one path must be an error, not a silent overwrite")
	}
}
