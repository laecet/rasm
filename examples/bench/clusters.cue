package fleet

argocd: {
	repoURL: "https://github.com/example/fleet"
	project: "default"
}

// Fleet-wide Kubernetes version; any cluster may override it.
fleet: kubernetesVersion: "v1.36.2"

_baseline: [{components: [{name: "gateway-api"}]}, {components: [{name: "cilium"}]}, {components: [{name: "crossplane"}]}, {components: [{name: "external-secrets"}]}]

clusters: [NAME=string]: {
	name:   NAME
	cloud:  string
	region: string
	env:    string
	path:   string | *"\(cloud)/\(region)/\(env)/\(name)"

	repoURL:           string | *argocd.repoURL
	project:           string | *argocd.project
	kubernetesVersion: string | *fleet.kubernetesVersion
}

clusters: {
	"aws-eu-central-1-dev": {
		name:      "aws-eu-central-1-dev"
		cloud:     "aws"
		region:    "eu-central-1"
		env:       "dev"
		clusterID: 1
		domain:    "eu-central-1.dev.aws.example.com"
		podCIDR:   "100.65.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-aws-eu-central-1-dev.example.com", enforceDefaultDeny: true}
	}
	"aws-eu-central-1-stg": {
		name:      "aws-eu-central-1-stg"
		cloud:     "aws"
		region:    "eu-central-1"
		env:       "stg"
		clusterID: 2
		domain:    "eu-central-1.stg.aws.example.com"
		podCIDR:   "100.66.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-aws-eu-central-1-stg.example.com", enforceDefaultDeny: true}
	}
	"aws-eu-central-1-prod": {
		name:      "aws-eu-central-1-prod"
		cloud:     "aws"
		region:    "eu-central-1"
		env:       "prod"
		clusterID: 3
		domain:    "eu-central-1.prod.aws.example.com"
		podCIDR:   "100.67.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-aws-eu-central-1-prod.example.com", enforceDefaultDeny: false}
	}
	"aws-eu-central-1-snd": {
		name:      "aws-eu-central-1-snd"
		cloud:     "aws"
		region:    "eu-central-1"
		env:       "snd"
		clusterID: 4
		domain:    "eu-central-1.snd.aws.example.com"
		podCIDR:   "100.68.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-aws-eu-central-1-snd.example.com", enforceDefaultDeny: true}
	}
	"aws-eu-central-2-dev": {
		name:      "aws-eu-central-2-dev"
		cloud:     "aws"
		region:    "eu-central-2"
		env:       "dev"
		clusterID: 5
		domain:    "eu-central-2.dev.aws.example.com"
		podCIDR:   "100.69.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-aws-eu-central-2-dev.example.com", enforceDefaultDeny: true}
	}
	"aws-eu-central-2-stg": {
		name:      "aws-eu-central-2-stg"
		cloud:     "aws"
		region:    "eu-central-2"
		env:       "stg"
		clusterID: 6
		domain:    "eu-central-2.stg.aws.example.com"
		podCIDR:   "100.70.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-aws-eu-central-2-stg.example.com", enforceDefaultDeny: true}
	}
	"aws-eu-central-2-prod": {
		name:      "aws-eu-central-2-prod"
		cloud:     "aws"
		region:    "eu-central-2"
		env:       "prod"
		clusterID: 7
		domain:    "eu-central-2.prod.aws.example.com"
		podCIDR:   "100.71.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-aws-eu-central-2-prod.example.com", enforceDefaultDeny: false}
	}
	"aws-eu-central-2-snd": {
		name:      "aws-eu-central-2-snd"
		cloud:     "aws"
		region:    "eu-central-2"
		env:       "snd"
		clusterID: 8
		domain:    "eu-central-2.snd.aws.example.com"
		podCIDR:   "100.72.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-aws-eu-central-2-snd.example.com", enforceDefaultDeny: true}
	}
	"aws-us-east-2-dev": {
		name:      "aws-us-east-2-dev"
		cloud:     "aws"
		region:    "us-east-2"
		env:       "dev"
		clusterID: 9
		domain:    "us-east-2.dev.aws.example.com"
		podCIDR:   "100.73.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-aws-us-east-2-dev.example.com", enforceDefaultDeny: true}
	}
	"aws-us-east-2-stg": {
		name:      "aws-us-east-2-stg"
		cloud:     "aws"
		region:    "us-east-2"
		env:       "stg"
		clusterID: 10
		domain:    "us-east-2.stg.aws.example.com"
		podCIDR:   "100.74.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-aws-us-east-2-stg.example.com", enforceDefaultDeny: true}
	}
	"aws-us-east-2-prod": {
		name:      "aws-us-east-2-prod"
		cloud:     "aws"
		region:    "us-east-2"
		env:       "prod"
		clusterID: 11
		domain:    "us-east-2.prod.aws.example.com"
		podCIDR:   "100.75.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-aws-us-east-2-prod.example.com", enforceDefaultDeny: false}
	}
	"aws-us-east-2-snd": {
		name:      "aws-us-east-2-snd"
		cloud:     "aws"
		region:    "us-east-2"
		env:       "snd"
		clusterID: 12
		domain:    "us-east-2.snd.aws.example.com"
		podCIDR:   "100.76.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-aws-us-east-2-snd.example.com", enforceDefaultDeny: true}
	}
	"azure-eastus-dev": {
		name:      "azure-eastus-dev"
		cloud:     "azure"
		region:    "eastus"
		env:       "dev"
		clusterID: 13
		domain:    "eastus.dev.azure.example.com"
		podCIDR:   "100.77.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-azure-eastus-dev.example.com", enforceDefaultDeny: true}
	}
	"azure-eastus-stg": {
		name:      "azure-eastus-stg"
		cloud:     "azure"
		region:    "eastus"
		env:       "stg"
		clusterID: 14
		domain:    "eastus.stg.azure.example.com"
		podCIDR:   "100.78.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-azure-eastus-stg.example.com", enforceDefaultDeny: true}
	}
	"azure-eastus-prod": {
		name:      "azure-eastus-prod"
		cloud:     "azure"
		region:    "eastus"
		env:       "prod"
		clusterID: 15
		domain:    "eastus.prod.azure.example.com"
		podCIDR:   "100.79.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-azure-eastus-prod.example.com", enforceDefaultDeny: false}
	}
	"azure-eastus-snd": {
		name:      "azure-eastus-snd"
		cloud:     "azure"
		region:    "eastus"
		env:       "snd"
		clusterID: 16
		domain:    "eastus.snd.azure.example.com"
		podCIDR:   "100.80.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-azure-eastus-snd.example.com", enforceDefaultDeny: true}
	}
	"azure-germanywestcentral-dev": {
		name:      "azure-germanywestcentral-dev"
		cloud:     "azure"
		region:    "germanywestcentral"
		env:       "dev"
		clusterID: 17
		domain:    "germanywestcentral.dev.azure.example.com"
		podCIDR:   "100.81.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-azure-germanywestcentral-dev.example.com", enforceDefaultDeny: true}
	}
	"azure-germanywestcentral-stg": {
		name:      "azure-germanywestcentral-stg"
		cloud:     "azure"
		region:    "germanywestcentral"
		env:       "stg"
		clusterID: 18
		domain:    "germanywestcentral.stg.azure.example.com"
		podCIDR:   "100.82.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-azure-germanywestcentral-stg.example.com", enforceDefaultDeny: true}
	}
	"azure-germanywestcentral-prod": {
		name:      "azure-germanywestcentral-prod"
		cloud:     "azure"
		region:    "germanywestcentral"
		env:       "prod"
		clusterID: 19
		domain:    "germanywestcentral.prod.azure.example.com"
		podCIDR:   "100.83.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-azure-germanywestcentral-prod.example.com", enforceDefaultDeny: false}
	}
	"azure-germanywestcentral-snd": {
		name:      "azure-germanywestcentral-snd"
		cloud:     "azure"
		region:    "germanywestcentral"
		env:       "snd"
		clusterID: 20
		domain:    "germanywestcentral.snd.azure.example.com"
		podCIDR:   "100.84.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-azure-germanywestcentral-snd.example.com", enforceDefaultDeny: true}
	}
	"azure-switzerlandnorth-dev": {
		name:      "azure-switzerlandnorth-dev"
		cloud:     "azure"
		region:    "switzerlandnorth"
		env:       "dev"
		clusterID: 21
		domain:    "switzerlandnorth.dev.azure.example.com"
		podCIDR:   "100.85.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-azure-switzerlandnorth-dev.example.com", enforceDefaultDeny: true}
	}
	"azure-switzerlandnorth-stg": {
		name:      "azure-switzerlandnorth-stg"
		cloud:     "azure"
		region:    "switzerlandnorth"
		env:       "stg"
		clusterID: 22
		domain:    "switzerlandnorth.stg.azure.example.com"
		podCIDR:   "100.86.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-azure-switzerlandnorth-stg.example.com", enforceDefaultDeny: true}
	}
	"azure-switzerlandnorth-prod": {
		name:      "azure-switzerlandnorth-prod"
		cloud:     "azure"
		region:    "switzerlandnorth"
		env:       "prod"
		clusterID: 23
		domain:    "switzerlandnorth.prod.azure.example.com"
		podCIDR:   "100.87.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-azure-switzerlandnorth-prod.example.com", enforceDefaultDeny: false}
	}
	"azure-switzerlandnorth-snd": {
		name:      "azure-switzerlandnorth-snd"
		cloud:     "azure"
		region:    "switzerlandnorth"
		env:       "snd"
		clusterID: 24
		domain:    "switzerlandnorth.snd.azure.example.com"
		podCIDR:   "100.88.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-azure-switzerlandnorth-snd.example.com", enforceDefaultDeny: true}
	}
	"gcp-europe-west3-dev": {
		name:      "gcp-europe-west3-dev"
		cloud:     "gcp"
		region:    "europe-west3"
		env:       "dev"
		clusterID: 25
		domain:    "europe-west3.dev.gcp.example.com"
		podCIDR:   "100.89.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-gcp-europe-west3-dev.example.com", enforceDefaultDeny: true}
	}
	"gcp-europe-west3-stg": {
		name:      "gcp-europe-west3-stg"
		cloud:     "gcp"
		region:    "europe-west3"
		env:       "stg"
		clusterID: 26
		domain:    "europe-west3.stg.gcp.example.com"
		podCIDR:   "100.90.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-gcp-europe-west3-stg.example.com", enforceDefaultDeny: true}
	}
	"gcp-europe-west3-prod": {
		name:      "gcp-europe-west3-prod"
		cloud:     "gcp"
		region:    "europe-west3"
		env:       "prod"
		clusterID: 27
		domain:    "europe-west3.prod.gcp.example.com"
		podCIDR:   "100.91.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-gcp-europe-west3-prod.example.com", enforceDefaultDeny: false}
	}
	"gcp-europe-west3-snd": {
		name:      "gcp-europe-west3-snd"
		cloud:     "gcp"
		region:    "europe-west3"
		env:       "snd"
		clusterID: 28
		domain:    "europe-west3.snd.gcp.example.com"
		podCIDR:   "100.92.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-gcp-europe-west3-snd.example.com", enforceDefaultDeny: true}
	}
	"gcp-europe-west6-dev": {
		name:      "gcp-europe-west6-dev"
		cloud:     "gcp"
		region:    "europe-west6"
		env:       "dev"
		clusterID: 29
		domain:    "europe-west6.dev.gcp.example.com"
		podCIDR:   "100.93.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-gcp-europe-west6-dev.example.com", enforceDefaultDeny: true}
	}
	"gcp-europe-west6-stg": {
		name:      "gcp-europe-west6-stg"
		cloud:     "gcp"
		region:    "europe-west6"
		env:       "stg"
		clusterID: 30
		domain:    "europe-west6.stg.gcp.example.com"
		podCIDR:   "100.94.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-gcp-europe-west6-stg.example.com", enforceDefaultDeny: true}
	}
	"gcp-europe-west6-prod": {
		name:      "gcp-europe-west6-prod"
		cloud:     "gcp"
		region:    "europe-west6"
		env:       "prod"
		clusterID: 31
		domain:    "europe-west6.prod.gcp.example.com"
		podCIDR:   "100.95.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-gcp-europe-west6-prod.example.com", enforceDefaultDeny: false}
	}
	"gcp-europe-west6-snd": {
		name:      "gcp-europe-west6-snd"
		cloud:     "gcp"
		region:    "europe-west6"
		env:       "snd"
		clusterID: 32
		domain:    "europe-west6.snd.gcp.example.com"
		podCIDR:   "100.96.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-gcp-europe-west6-snd.example.com", enforceDefaultDeny: true}
	}
	"gcp-us-east1-dev": {
		name:      "gcp-us-east1-dev"
		cloud:     "gcp"
		region:    "us-east1"
		env:       "dev"
		clusterID: 33
		domain:    "us-east1.dev.gcp.example.com"
		podCIDR:   "100.97.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-gcp-us-east1-dev.example.com", enforceDefaultDeny: true}
	}
	"gcp-us-east1-stg": {
		name:      "gcp-us-east1-stg"
		cloud:     "gcp"
		region:    "us-east1"
		env:       "stg"
		clusterID: 34
		domain:    "us-east1.stg.gcp.example.com"
		podCIDR:   "100.98.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-gcp-us-east1-stg.example.com", enforceDefaultDeny: true}
	}
	"gcp-us-east1-prod": {
		name:      "gcp-us-east1-prod"
		cloud:     "gcp"
		region:    "us-east1"
		env:       "prod"
		clusterID: 35
		domain:    "us-east1.prod.gcp.example.com"
		podCIDR:   "100.99.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-gcp-us-east1-prod.example.com", enforceDefaultDeny: false}
	}
	"gcp-us-east1-snd": {
		name:      "gcp-us-east1-snd"
		cloud:     "gcp"
		region:    "us-east1"
		env:       "snd"
		clusterID: 36
		domain:    "us-east1.snd.gcp.example.com"
		podCIDR:   "100.100.0.0/16"
		waves:     _baseline
		parameters: cilium: {k8sServiceHost: "api-gcp-us-east1-snd.example.com", enforceDefaultDeny: true}
	}
}
