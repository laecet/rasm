package fleet

components: {
	"gateway-api": #Component & {
		name:      "gateway-api"
		namespace: "kube-system"
		kustomizations: [{
			resources: [
				"github.com/kubernetes-sigs/gateway-api//config/crd?ref=v1.6.1&timeout=300",
			]
		}]
	}

	cilium: #Component & {
		_cluster:   _
		parameters: _

		_enforce: bool | *false
		if parameters.enforceDefaultDeny != _|_ {
			_enforce: parameters.enforceDefaultDeny
		}

		name:      "cilium"
		namespace: "kube-system"
		charts: [{name: "cilium", version: "1.20.1", repo: "https://helm.cilium.io", values: {

			cluster: {name: _cluster.name, id: _cluster.clusterID}
			kubeProxyReplacement: true
			k8sServiceHost:       parameters.k8sServiceHost
			k8sServicePort:       "443"
			gatewayAPI: {enabled: true, gatewayClass: create: "true"}
			hubble: tls: auto: method: "cronJob"
			tls: secretsNamespace: {create: false, name: "kube-system"}

			if _cluster.cloud == "aws" {
				ipam: mode: "eni"
				eni: {
					enabled:                   true
					awsEnablePrefixDelegation: true
					nodeSpec: {
						subnetTags: ["example.com/subnet-role=pod"]
						firstInterfaceIndex: 1
					}
				}
				routingMode:                "native"
				egressMasqueradeInterfaces: "eth0"
			}
			if _cluster.cloud != "aws" {
				routingMode:    "tunnel"
				tunnelProtocol: "vxlan"
				ipam: operator: clusterPoolIPv4PodCIDRList: [_cluster.podCIDR]
			}
		}}]

		uncheckedResources: [
			{
				apiVersion: "cilium.io/v2"
				kind:       "CiliumClusterwideNetworkPolicy"
				metadata: name: "allow-dns"
				spec: {
					description: "All endpoints may resolve via CoreDNS"
					endpointSelector: {}
					enableDefaultDeny: {ingress: _enforce, egress: _enforce}
					egress: [{
						toEndpoints: [{matchLabels: {
							"k8s:io.kubernetes.pod.namespace": "kube-system"
							"k8s:k8s-app":                     "kube-dns"
						}}]
						toPorts: [{ports: [
							{port: "53", protocol: "UDP"},
							{port: "53", protocol: "TCP"},
						]}]
					}]
				}
			},
			{
				apiVersion: "cilium.io/v2"
				kind:       "CiliumClusterwideNetworkPolicy"
				metadata: name: "allow-host-to-pod"
				spec: {
					description: "Kubelet probes and node-sourced traffic"
					endpointSelector: {}
					enableDefaultDeny: {ingress: _enforce, egress: _enforce}
					ingress: [{fromEntities: ["host"]}]
				}
			},
			{
				apiVersion: "cilium.io/v2"
				kind:       "CiliumClusterwideNetworkPolicy"
				metadata: name: "allow-pod-identity"
				spec: {
					description: "Egress to the EKS Pod Identity agent"
					endpointSelector: {}
					enableDefaultDeny: {ingress: _enforce, egress: _enforce}
					egress: [{
						toEntities: ["host"]
						toPorts: [{ports: [{port: "80", protocol: "TCP"}]}]
					}]
				}
			},
		]
	}

	crossplane: #Component & {
		name:      "crossplane"
		namespace: "crossplane-system"
		charts: [{name: "crossplane", version: "2.4.0", repo: "https://charts.crossplane.io/stable", values: {}}]
	}

	"external-secrets": #Component & {
		cluster:   _
		name:      "external-secrets"
		namespace: "external-secrets"
		charts: [{name: "external-secrets", version: "2.10.0", repo: "https://charts.external-secrets.io", values: {}}]
		uncheckedResources: [{
			apiVersion: "external-secrets.io/v1"
			kind:       "ClusterSecretStore"
			metadata: {
				name: "aws-secretstore-backend"
				annotations: "argocd.argoproj.io/sync-wave": "-1"
			}
			spec: provider: aws: {service: "SecretsManager", region: cluster.region}
		}]
	}
}
