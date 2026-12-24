# rasm

Renders a fleet of Kubernetes clusters from CUE to committed YAML.

**Documentation: [rasm.sh](https://rasm.sh)**, with a
[quickstart](https://rasm.sh/docs/getting-started/quickstart).

You declare clusters, components, and the waves that order them. `rasm render`
evaluates the CUE, renders each component's Helm charts, Kustomize builds and
CUE-authored resources, and writes the result under `deploy/` for Argo CD to
sync. Output is deterministic, cached, and checked against the schemas of
Kubernetes and of your CRDs.

## 🔭 How it works

```mermaid
flowchart LR
    CUE["📐 CUE<br/>clusters · waves · components"] --> EVAL["⚙️ evaluate<br/>one instance per cluster × component"]
    EVAL --> HELM["⎈ Helm charts"]
    EVAL --> KUST["🧩 Kustomize"]
    EVAL --> RES["📄 CUE resources"]
    HELM --> NORM["🧹 one canonical form"]
    KUST --> NORM
    RES --> NORM
    NORM --> CHECK["🛡️ checked against<br/>Kubernetes and CRD schemas"]
    CHECK --> DEPLOY["📁 deploy/&lt;cluster&gt;/…<br/>one file per resource<br/>+ Argo CD Applications"]
    DEPLOY --> ARGO["🚀 Argo CD syncs"]
```

A component is a few lines of CUE that read the cluster they land on:

```cue
Component: #Component & {
    cluster:  _
    instance: _
    name:     "podinfo"
    charts: [{name: "podinfo", version: "6.7.1", repo: "https://stefanprodan.github.io/podinfo"}]
    Resources: ConfigMap: (instance): data: {
        clusterName: cluster.name
        domain:      cluster.domain
    }
}
```

Listed in a cluster's waves, it becomes plain YAML in that cluster's tree, the
chart's resources and the ConfigMap side by side, plus an Argo CD Application
that syncs the directory:

```
deploy/aws/eu-central-1/dev/aws-eu-dev/
    components/podinfo/podinfo/podinfo/Deployment.apps.yaml
    components/podinfo/podinfo/podinfo/Service.yaml
    components/podinfo/podinfo/podinfo/ConfigMap.yaml
    applications/podinfo.application.gen.yaml
```

```yaml
# components/podinfo/podinfo/podinfo/ConfigMap.yaml
apiVersion: v1
data:
  clusterName: aws-eu-dev
  domain: dev.example.com
kind: ConfigMap
metadata:
  name: podinfo
  namespace: podinfo
```

Three clusters list the component, three trees get it, each with its own
values. Change the CUE, run `rasm render`, review the diff, merge: Argo CD
does the rest.

## 📦 Install

With Homebrew, on an Apple silicon Mac or on Linux:

```
brew install laecet/tap/rasm
```

Every [release](https://github.com/laecet/rasm/releases) also has the binaries
themselves, for macOS on arm64 and for Linux on amd64 and arm64:

```
https://github.com/laecet/rasm/releases/latest/download/rasm_<darwin_arm64|linux_amd64|linux_arm64>.tar.gz
```

A given version is under `releases/download/v<version>/` instead of
`releases/latest/download/`, with `checksums.txt` beside the archives. For
example, on an Apple silicon Mac:

```
curl -fsSL https://github.com/laecet/rasm/releases/latest/download/rasm_darwin_arm64.tar.gz | tar -xz rasm
sudo mv rasm /usr/local/bin/
```

On any other platform, `go install github.com/laecet/rasm/v2/cmd/rasm@latest`
builds it from source. `rasm version` prints what you have.

### Releasing

Every push of `main` to GitHub is a release, made by the `release` job of
[`ci.yml`](.github/workflows/ci.yml) once the checks pass. semantic-release
derives the version from the conventional-commit history, GoReleaser builds the
binaries, and then the tag is pushed and the GitHub release published with its
notes. The `homebrew` job then writes the new version into the formula in
[`laecet/homebrew-tap`](https://github.com/laecet/homebrew-tap). Its one secret,
`HOMEBREW_TAP_KEY`, is the private half of a deploy key that can write to that
repository only.

Pushes are released one at a time. If several wait, only the newest runs, and
its release covers them all. To recover from a failed release, re-run the job.
If it failed after pushing the tag, delete that tag first, or there is nothing
new to release.

Renovate opens a pull request for outdated dependencies every Monday, and for
known vulnerabilities at once. Merging one is a push of `main`, so it publishes a
release.

## 🚀 Use

In an empty directory, `rasm init` writes a small fleet to start from. Then,
from the root of a CUE module whose root package declares `clusters`:

```
rasm render
```

That renders the whole fleet into `./deploy/`. What the output
contains is declared in CUE; flags choose what to render and how to run:

| flag | meaning |
|---|---|
| `--cluster` | render a single cluster |
| `--instance` | render a single instance (with `--cluster`); nothing is pruned |
| `--select` | render the clusters whose fields match, e.g. `env=prod` or `cloud=aws,environment.name!=dev`; repeatable, all must hold |
| `--keep-going` | carry on past a failing instance and report every failure at the end |
| `--changes` | list every file the render added, modified or removed (the summary shows the first eight) |
| `--diff` | print a unified diff of every changed file after the summary |
| `--check` | write and prune nothing; report what would change and exit 1 if anything would |
| `--json` | print the result as JSON: changes, warnings, and errors with their file and field |
| `--keep-stale` | write the render but prune nothing: files rasm did not write this run stay |
| `--no-progress` | plain progress lines instead of the live view (automatic when stderr is not a terminal) |
| `--src` | the package declaring `clusters`, if not the module root (default: `.`) |
| `--out` | output root; `deploy/` is created under it (default: `.`) |
| `--charts` | directories searched for vendored charts before pulling |
| `--no-cache` | bypass the evaluation and render caches |
| `--concurrency` | parallel renders (default: CPUs) |

`--select` keys are the cluster's own concrete fields, one level of nesting
included as `a.b`; `rasm list` prints them. Selecting nothing is an error.
`--keep-going` writes the instances that passed. A cluster whose every
instance passed is finished as usual: root Application written, stale files
pruned. A cluster with a failing instance keeps its stale files.

### 🧰 The other commands

| command | what it does |
|---|---|
| `rasm init [module]` | starts a fleet in the current directory: one cluster, one component, ready to render |
| `rasm impact` | what the current branch changes in the fleet, on which clusters, riskiest first ([Reviewing a change](#-reviewing-a-change)) |
| `rasm watch` | renders, then renders again whenever a source file under the module changes; takes every `render` flag but `--json`, and `--diff` makes it a live preview |
| `rasm show --cluster X --instance Y` | prints the rendered manifests to stdout as one YAML stream, writing nothing; `--values` prints what the instance evaluated to instead; with no selection, on a terminal, it asks which instance |
| `rasm list` | every cluster with its deploy path and selectable fields, and its instances in wave order with component, namespace and CUE package; `--json` for scripts |
| `rasm explain <path under deploy/>` | which cluster and instance own a file, the CUE package behind it, and for a resource file, which chart, kustomization or `Resources` entry produced it; with no path, on a terminal, it asks which instance and file |
| `rasm vendor crds` | vendors the schemas of every CRD the fleet's charts and kustomizations ship, or components list; `--check` for CI ([CRD schemas](#crd-schemas)) |
| `rasm vendor crds -f <crd.yaml\|url>` | the same for one manifest, for a CRD no component ships |
| `rasm vendor list` / `update` / `prune` | what is vendored, from where, at which version; re-fetch the URL sources; remove schemas no component uses and no chart ships. `update` and `prune` list what they are about to overwrite or remove and ask first on a terminal; `--yes` skips the question |
| `rasm cache path\|prune\|clear` | the on-disk caches |
| `rasm version` | the build |

`impact`, `show`, `list` and `explain` take the same `--cluster`, `--instance` and
`--select` flags as `render`. `show` requires one of them.

### 🤖 Coding agents

rasm ships an agent skill, [`skills/rasm/SKILL.md`](skills/rasm/SKILL.md),
that teaches a coding agent the model, the commands and the render-and-check
workflow. Install it for every project with

```
npx skills add laecet/rasm --skill rasm -g
```

or leave out `-g` to install it into the current project only. `rasm --skill`
prints the copy built into the binary, which matches the installed release;
an agent without a skill system can be given that output as instructions.

### 👀 What a render shows

On a terminal, progress is drawn in place on stderr: a bar over the fleet's
instances with the elapsed time and the time left, then one line per cluster
with its own bar, count and the components it is rendering. `→` expands the
selected cluster into every component with its state and timing, `↑`/`↓`
select the cluster, `←` goes back, `Ctrl+C` aborts. SIGTERM ends the view, or
a question left open, before the process exits. Files pruned are announced as
the render goes.

The summary on stdout is `key: value` lines, the same with or without a
terminal, so scripts can read it:

```
✓ 36 clusters · 364 instances · 3 files changed · 9.012s
clusters:  36
instances: 364
helm:      12 rendered, 165 mem hits, 123 disk hits
kustomize: 1 rendered, 35 mem hits, 0 disk hits
checked:   5210 objects, no problems
changed:   3 files · 1 new, 1 modified, 1 removed
           A deploy/aws/eu-central-1/dev/aws-eu-central-1-dev/components/keda/keda/Deployment.apps.yaml
           D deploy/aws/eu-central-1/dev/aws-eu-central-1-dev/components/keda/keda/Job.batch.yaml
           M deploy/aws/eu-central-1/dev/aws-eu-central-1-dev/applications/keda.application.gen.yaml
evaluate:  6.112s (364 evaluated, 0 cached)
render:    2.812s
total:     9.012s
```

Files whose bytes did not change are not rewritten, so `changed` is what
`git status deploy/` will say. `--changes` lists every path; `--diff` follows
the summary with a unified diff of each changed file, colored on a terminal
and plain when piped.

`--json` prints the result as one JSON document on stdout instead, for scripts
and agents, whether or not the render succeeds: `ok`, `changes` (with each
diff, given `--diff`), `checked`, `warnings` and `errors`. An error in the CUE
has its `file`, `line` and CUE `path`; a problem in a rendered object names
the object and the field.

`--check` renders without writing or pruning, prints the same summary with
`would change` in place of `changed`, and exits 1 if anything would. That is
the CI job asserting that `deploy/` is up to date with the CUE:

```
rasm render --check --diff
```

### 🔎 Reviewing a change

One edited line can change every cluster. `rasm impact` renders the fleet in
memory, compares it with the `deploy/` committed where the branch left `main`,
and reports each change once, with the instances it applies to:

```
podinfo  4 instances on 3 clusters (1 prod, 2 dev)
  aws-eu-dev/podinfo, aws-eu-dev/podinfo-canary, aws-eu-prod/podinfo, gcp-eu-dev/podinfo

  chart     podinfo  6.7.1 → 7.1.0 (major)  [all 4]
  replicas  Deployment podinfo  1 → 3  [aws-eu-dev/podinfo, aws-eu-prod/podinfo, gcp-eu-dev/podinfo]
  image     Deployment podinfo  ghcr.io/stefanprodan/podinfo:6.7.1 → 7.1.0  [all 4]
  restarts  Deployment podinfo  [all 4]
  also      Service podinfo  [all 4]
              ports[grpc].appProtocol: + kubernetes.io/h2c
              ports[http].appProtocol: + http

4 instances changed · nothing removed · compared with main (5cf7c0928)
```

Removed objects come first, then CRDs, storage and permissions, chart
versions, replicas, images and restarts. A removed object leaves `deploy/`;
Argo CD deletes it from the cluster only where pruning is on. The values of a
Secret are never shown, nor its annotations, also when another object wraps it.

`--from` names another branch, tag or commit (`--from HEAD` for what is not
committed yet). If the branch has an upstream, or a copy on `origin`, the most
recent of them counts, so a local `main` that is behind does no harm. In CI,
check out the full history, so that git knows where the branch started.

`--json` prints every change with its `category`, `change`, `component`,
`kind`, `name`, `field`, `from`, `to` and `targets`, and:

| field | meaning |
|---|---|
| `all` | instead of `targets`: every instance listed for the component under `components` |
| `namespace` | the object's, when it is not its instance's own |
| `omitted` | why there is no `from` and `to`: `secret`, or `long` for a value over 200 bytes |
| `holds` | access settings inside the value, such as `hostPath` or `privileged` |
| `bump` | for a chart: `major` or `downgrade` |
| `<instance>`, `<cluster>` in `name` | each target's own name, when only that differs |
| `<hash>` in `name` | the hash of its contents that an object's name ends in |

A cluster's root Application and its groups' come under the component `""`, and
are not counted as instances.

## ⚡ Caching

Three layers, all under the OS user cache directory (`~/Library/Caches/rasm`
on macOS, `$XDG_CACHE_HOME/rasm` on Linux), never inside the repo.

- **Evaluation.** Each instance's evaluated CUE is cached on disk, keyed by a
  hash of every CUE source it depends on plus the deployment identity.
  Editing one component re-evaluates that component's instances only; what
  is not cached is evaluated in parallel. An import the entry package uses
  only to build `clusters` is keyed through each instance's own cluster value
  instead of by source, so editing one cluster re-evaluates that cluster's
  instances, plus those of any component that imports the fleet definitions
  itself or reads `clusters`. Anything else in the entry package that reads
  `clusters` turns this off.
- **Renders.** An in-process memo collapses identical renders across clusters
  within a run; an on-disk store persists them between runs. Keys cover
  every input that can change output: chart identity and source, release,
  namespace, Kubernetes version and values for Helm; the full kustomization
  for Kustomize. What the
  output check found is kept beside them.
- **Charts.** Downloaded archives and git checkouts, immutable for a pinned
  version.

A warm render of a 36-cluster, 364-instance fleet takes about 3 s, a cold one
about 9 s plus chart downloads. `--no-cache` bypasses the first two layers and
produces byte-identical output; `rasm cache clear` removes all three.
Evaluations and renders unused for 30 days are swept once a day by any
command that loads the fleet; `rasm cache prune --older-than 7d` sweeps on
demand. Charts are kept. Without a user cache directory (no `$HOME`) nothing
is cached: rasm says so once, and downloads charts to a scratch directory that
goes when the process ends.

## 🧱 The model

A cluster declares its identity and its waves: deployment order, one list of
component deployments per wave.

```cue
clusters: "aws-eu-central-1-dev": {
    name: "aws-eu-central-1-dev"
    path: "aws/eu-central-1/dev/aws-eu-central-1-dev"
    cloud: "aws", region: "eu-central-1", env: "dev"
    clusterID: 2
    kubernetesVersion: "v1.36.2"
    waves: [
        {components: [{name: "gateway-api"}]},
        {components: [{name: "cilium", parameters: {k8sServiceHost: "ABC.gr7.eu-central-1.eks.amazonaws.com"}}]},
        {components: [
            {name: "app", instance: "tenant-a"},
            {name: "app", instance: "tenant-b", namespace: "tenant-b"},
        ]},
    ]
}
```

A wave entry names a component and, optionally, an `instance` (so one
component can be deployed twice on a cluster), a `namespace` override, a
`group`, and `parameters`, which are ordinary CUE values of any shape. The
instance names the output directory and the Argo CD Application; it defaults
to the component name. A component's index in `waves` becomes its
`argocd.argoproj.io/sync-wave`. `#Cluster` is open, so a fleet may carry
anything else, an environment record or account ids, for components to read.

A `group` nests the deployment under a parent Application of that name: the
instance renders to `components/<group>/<instance>/`, its Application to
`applications/<group>/`, and rasm writes `applications/<group>.application.gen.yaml`,
an app-of-apps over that directory, syncing at the earliest wave of its
members and carrying the cluster's `application` overrides. Instance names
need only be unique within a group, so `{name: "app", instance: "amplify",
group: "tenants"}` can sit beside a component called `amplify`. The
Application is still named after the instance; when two would share a name,
set `application: metadata: name:` on the component (`"tenant-\(instance)"`).
rasm refuses a render that would produce two Applications of one name, or a
group named like an ungrouped instance. `--instance` takes the bare name or
`group/instance`.

A component is a function of the deployment rasm fills in: `cluster`,
`instance`, `wave` and `parameters` are fields of `#Component`, and a file
reads them by redeclaring them, which brings the names into its scope.

```cue
components: cilium: #Component & {
    cluster:    _
    parameters: _
    name:             "cilium"
    defaultNamespace: "kube-system"
    charts: [{
        name:    "cilium"
        version: "1.20.1"
        repo:    "https://helm.cilium.io"
        values: {
            kubeProxyReplacement: true
            k8sServiceHost: parameters.k8sServiceHost
            if cluster.cloud == "aws" {
                ipam: mode: "eni"
                routingMode: "native"
            }
        }
    }]
    Resources: CiliumClusterwideNetworkPolicy: "allow-dns": spec: {...}
}
```

`defaultNamespace` is the component's own namespace (the instance name unless
set); `namespace` is the effective one after any wave-entry override, and is
what charts and resources should reference. `syncWave` defaults to the wave
index. `application: {...}` is deep-merged over the generated Argo CD
Application: labels, annotations, `syncPolicy`, `ignoreDifferences`.
`crdSyncOptions: [...string]` is merged into the
`argocd.argoproj.io/sync-options` annotation of every
CustomResourceDefinition the component renders, from a chart, a
kustomization or CUE, keeping any options already set:
`crdSyncOptions: ["Prune=false"]` lets the Application prune everything else
without ever deleting a CRD, and with it every object of that kind.

Where a nested struct reuses one of those names, the bare name means the
inner field: Cilium's `values.cluster: {name, id}` shadows `cluster`, and
`metadata: namespace:` shadows `namespace`. `_cluster` and `_namespace` are
aliases for exactly that: declare `_cluster: _` and write
`cluster: {name: _cluster.name, id: _cluster.clusterID}`.

`charts`, `kustomizations` and `uncheckedResources` are lists, so one component may
draw on any number of Helm charts, Kustomize builds and CUE-authored
manifests at once. Emission order is the declared order: every chart, then
every kustomization, then `uncheckedResources`, then the `Resources` registry sorted by
kind and name. A Kustomization may be local or remote:

```cue
components: "gateway-api": #Component & {
    name: "gateway-api"
    kustomizations: [{
        resources: ["github.com/kubernetes-sigs/gateway-api//config/crd?ref=v1.6.1"]
    }]
}
```

### 📂 Components as packages

Inline `components:` suits a small fleet. A large one keeps each component in
its own package, `components/<name>/`, with as many files as it likes, all
contributing to a top-level `Component`:

```
schema.cue        package fleet -- fleet-wide additions to #Component
resources.cue     package fleet -- hand-written schemas for core kinds, if any
platform.cue      package fleet -- declares `clusters`
clusters/         package clusters -- the fleet, however it likes to derive it
config/netpol/    shared packages components import
components/
  cilium/
    cilium.cue    package fleet -- Component: #Component & {charts: [...]}
    policies.cue  package fleet -- Component: #Component & {Resources: ...}
```

rasm finds the package from the wave entry (`path` defaults to
`components/<name>`), relative to the module root, and loads every one once.
When the component packages share the root package's name, CUE merges the
root files into each of them, so `#Component` extensions and the `#Resources`
registry declared once at the root apply everywhere. An inline declaration
wins over a directory of the same name.

Within a component file, read fields by redeclaring them (`cluster: _`,
`parameters: _`, `namespace: _`), never through the package-level
`Component.x`, which is the template before rasm fills it.

`examples/fleet` is this layout at small scale: three clusters, three
components, one of them deployed twice on one cluster as two instances with
their own namespaces and parameters.

### 🎯 Kubernetes version

`kubernetesVersion` is required on every cluster and reaches Helm as
`.Capabilities.KubeVersion`, so `semverCompare` and friends work as charts
expect. It changes output: Cilium gates `hostUsers: true` on
`semverCompare ">= 1.33-0"`. Declare it once for the fleet and override where
needed:

```cue
fleet: kubernetesVersion: "v1.36.2"

clusters: [NAME=string]: {
    kubernetesVersion: string | *fleet.kubernetesVersion
}
```

For charts gating on API availability, a cluster may declare extra entries
for `.Capabilities.APIVersions`:

```cue
apiVersions: ["gateway.networking.k8s.io/v1"]
```

### ⎈ Chart sources

A chart needs exactly one source: anything Helm itself can reach, plus git
and the local filesystem.

```cue
charts: [
    // Helm repo or oci:// registry; `version` selects the chart
    {name: "cilium", version: "1.20.1", repo: "https://helm.cilium.io"},
    {name: "karpenter", version: "1.14.1", repo: "oci://public.ecr.aws/karpenter"},

    // a published archive; the URL is the pin
    {name: "podinfo", url: "https://stefanprodan.github.io/podinfo/podinfo-6.7.1.tgz"},

    // a chart in a git repository, commonly in a subdirectory
    {name: "podinfo", git: {
        url:  "https://github.com/stefanprodan/podinfo"
        ref:  "6.7.1"          // tag, branch or full commit SHA
        path: "charts/podinfo" // optional
    }},

    // vendored in this repository, relative to the module root; renders offline
    {name: "podinfo", path: "vendor/podinfo"},
]
```

`version` is required for `repo` only; for the others the archive, ref or
files are the pin. No source, or more than one, is an error naming the chart.
Pin git refs to a tag or commit: a branch is fetched once and then served
from cache, which rasm warns about but cannot prevent. Helm test hooks are
left out of the output, as `helm template --skip-tests` leaves them out.

#### A kustomization over a chart

What a chart's values cannot reach, a `kustomize` on the chart can: it is a
kustomization whose one resource is the rendered chart, so patches, labels,
annotations and every other transformer apply to the chart's output before
it joins the component's.

```cue
charts: [{
    name: "docs", version: "6.1.1", repo: "https://download.onlyoffice.com/charts/stable"
    values: {...}
    kustomize: patches: [{
        // the chart's pre-install hook, run by Argo CD as a Sync hook after the database
        target: {kind: "Job", name: "documentserver-pre-install"}
        patch: """
            - op: remove
              path: /metadata/annotations/helm.sh~1hook
            - op: add
              path: /metadata/annotations/argocd.argoproj.io~1hook
              value: Sync
            - op: add
              path: /metadata/annotations/argocd.argoproj.io~1sync-wave
              value: "1"
            """
    }]
}]
```

The rendered chart is the one resource: `resources` and every other key
that would add objects (`bases`, `components`, `helmCharts`, the generators)
are rejected. An inline `patch` renders
from memory; a patch `path` resolves against the module root, as a
kustomization's does, and a build that read a file of the module is not kept
in the on-disk cache, since its key does not cover the file.

#### Private sources

Credentials never go in the fleet: a URL carrying a login or password is
rejected at load, since it would be committed and would leak into cache
keys and the lock file. rasm renders ahead of Argo CD, so only the machine
running it needs access, and it takes the logins from where the tools
already keep them:

| source | where the login comes from |
|---|---|
| `repo` (HTTP) | `helm repo add --username --password`, with its TLS files |
| `repo` (`oci://`) | `helm registry login`, or `$HELM_REGISTRY_CONFIG` |
| `git`, remote kustomize resources | `git` itself: SSH agent, credential helpers, `insteadOf` rewrites, `gh auth setup-git` |
| `url`, CRD URLs | none; a private archive is reached through `git` or vendored under `path`, a private CRD manifest by its path |

In CI, `helm registry login ghcr.io -u $GITHUB_ACTOR -p $GITHUB_TOKEN` and
an `insteadOf` rewrite written from a secret cover the common cases.

<a id="crd-schemas"></a>

### 🛡️ What rasm checks

Every object rasm renders is checked: field names, types and required fields.
Kubernetes' own kinds are built in, for each cluster's `kubernetesVersion`.
Custom kinds are checked against the CRD that a chart ships beside them, or
against the schemas you vendor.

| where the object comes from | a problem |
|---|---|
| `Resources`, your own objects by kind and name | fails the render; a kind with no schema does too |
| `charts` and `kustomizations` | is a warning, or what `checkOutput` says |
| `uncheckedResources`, your own objects as a list | is not looked for |

`checkOutput` is a field of the component: `"warn"` unless set, `"error"` to
fail the render, `"off"` to skip the check. For the whole fleet:

```cue
#Component: checkOutput: "error"
```

The `checked:` line of the summary counts the objects checked and names the
kinds nothing had a schema for. rasm knows Kubernetes 1.30 to 1.36; on another
version it uses the nearest, and problems with Kubernetes' own kinds are only
warnings.

#### Vendoring CRD schemas

The fleet's charts and kustomizations ship most CRDs themselves, and one
command vendors all of them, at the versions actually deployed:

```
rasm vendor crds
```

It renders every chart and kustomization, takes the CustomResourceDefinitions
they produce, adds any manifest a component lists under `crds` (an https URL
or a module-relative path, for CRDs installed some other way), and generates
one package per kind and version under `cue.mod/gen`. That is all: at render
time rasm registers every schema under `cue.mod/gen` as `#Resources` itself,
so there is no registry file to maintain and no import to write. A chart
bump followed by the same command re-vendors that chart's CRDs. `--check`
writes nothing and exits 1 if any schema, or the lock, would change, which
is the CI assertion that `cue.mod/gen` matches the charts.

A chart's CRDs are those of every cluster's configuration of it, merged:
one cluster turning them off decides nothing for the others. A run with
`--cluster`, `--instance` or `--select` vendors the sources of the selection
and reaches the same schemas a whole-fleet run does.

When two sources ship the same CRD, it is vendored from one:

- the first, in the fleet's order, that ships it;
- of one chart at several versions (a staged upgrade), the newest;
- a manifest vendored by hand with `rasm vendor crds -f` keeps its CRD for as
  long as its generated file exists; delete the file to hand it to a chart.

rasm warns when the copies differ. To choose the other source, list the CRD
names under `vendorSkipCRDs` in the component whose copy should not be
vendored:

```cue
vendorSkipCRDs: ["nodepools.karpenter.sh"]
```

The chart still renders those CRDs; only `rasm vendor crds` ignores them. A
source shared by several components skips only the names all of them list,
and a name no chart or kustomization of the component ships is an error.

The rules of that registry:

- A kind defined in several versions of one API group takes the newest
  (`v2` > `v1` > `v1beta2` > `v1beta1` > `v1alpha1`) unless the object sets
  `apiVersion`, which selects any vendored version.
- A kind defined by several API groups (`Certificate` from cert-manager and
  from the AWS ACM provider) is the disjunction of them: the object's fields
  or its `apiVersion` must select one, and rasm says so when neither does.
  `rasm vendor prune` removes the schemas no component uses and no chart
  ships, which is where most of these collisions come from.
- Kubernetes' own kinds are built in and open in CUE; rasm checks their fields
  after rendering, against the cluster's own version. A schema you vendor for
  the same API group replaces the built-in one. A kind that a CRD also
  defines, like Knative's `Service`, needs an `apiVersion` to choose.

Registering a kind by hand in the fleet package remains possible and wins
over the generated entry for that kind. rasm finds it by reading the
`#Resources` labels, so name the kind literally, as `Widget` or `"Widget"`;
a kind registered through a comprehension or a computed label is an error.

Every generated package is recorded in `cue.mod/gen/crds.lock.json` with its
source, the version parsed from it, the kinds, a hash of the CRD, whether
`rasm vendor crds` vendored it (`fleet`), and the other sources of the fleet
that ship the same CRD (`also`). Every run records both for what it vendors.
A whole-fleet run, which alone sees every source, then records the fleet's
sources (`fleetSources`) to say that `also` is complete for them; from then on a
run over part of the fleet removes a package its source stopped shipping,
unless the lock says another source still ships it. Until then, and again
once a source is added to or removed from the fleet, or a fleet package is
vendored by hand, it removes nothing.
`rasm vendor list` prints that; `rasm vendor update` re-fetches the URL and
path sources and regenerates, and with `--check` reports a source that moved
upstream, which is how a URL pinned to a branch instead of a tag is caught.
A kind, or a version of one, that the source no longer has is removed.

For one CRD that no component ships, `rasm vendor crds -f <url|path>` does the
same for that manifest, narrowed with `--kind Kind[,Kind.group...]` when it
bundles many.

The generator is timoni's CRD importer, built into rasm, so nothing else has
to be installed and schemas generated by `timoni mod vendor crd` are accepted
as they are. `cue.mod/gen` is committed: it is what the fleet renders
against.

A component then declares:

```cue
components: "cilium-policies": #Component & {
    name:      "cilium-policies"
    namespace: "kube-system"
    Resources: CiliumClusterwideNetworkPolicy: "allow-dns": spec: {
        endpointSelector: {}
        egress: [{toEndpoints: [{matchLabels: "k8s:k8s-app": "kube-dns"}]}]
    }
}
```

`apiVersion` and `kind` come from the schema, `metadata.name` from the label
unless set explicitly. What fails, and how it reads:

| mistake | error |
|---|---|
| wrong type, anywhere: `enableDefaultDeny: ingress: "yes"` | `...spec.enableDefaultDeny.ingress: conflicting values "yes" and bool` |
| field the CRD lacks, at the top level or in `metadata` | `..."allow-dns".bogus: field not allowed` |
| misspelt field, anywhere: `Deployment: web: spec: replicaz: 2` | `Deployment web: spec.replicaz: unknown field; did you mean "replicas"?` |
| API the cluster lacks, on Kubernetes 1.33: `MutatingAdmissionPolicy: ...` | `Kubernetes 1.33 does not serve admissionregistration.k8s.io/v1 MutatingAdmissionPolicy; it serves admissionregistration.k8s.io/v1alpha1` |
| kind nobody vendored: `Resources: Certificate: ...` | `kind "Certificate" has no schema, so nothing would check its fields; vendor it (rasm vendor crds, or rasm vendor crds -f ...)` |



`examples/crd-schema` is the complete setup, a vendored schema and a
component, and renders offline:

```
rasm render --src examples/crd-schema --out /tmp/out
```

## 📁 Output

Each cluster's `path` field is the directory it renders into, under `deploy/`:

```
deploy/<cluster.path>/
    components/<instance>/<namespace|_cluster_scoped>/<name>/<Kind>[.<group>].yaml
    applications/<instance>.application.gen.yaml
    <cluster.name>.gen.yaml                  # root Application, if declared
```

A namespaced object that names no namespace, as a Helm chart's usually
doesn't, is given the one its Application syncs into: the instance's, unless
`application` overrides `spec.destination.namespace`. The items of a `List`
are written as objects of their own. Whether a kind is namespaced comes from Kubernetes' built-in kinds, the CRDs
the component renders, and the scopes `cue.mod/gen/crds.lock.json` records
for vendored CRDs. An object of a kind none of them knows is left as it is,
filed under `_cluster_scoped`, and warned about: vendor its CRD with `rasm
vendor crds`, or give it a namespace.

`path` must be relative, must not contain `..`, and must be unique across
clusters; compute it in CUE however suits the repository, for example
`"\(cloud)/\(region)/\(env)/\(name)"`. The Application is named by the bare
instance: every Application targets `in-cluster`, so an Argo CD only ever
holds its own cluster's children.

### 🧹 Canonical form

Every component's output goes through one kustomize build before it is
written: keys sorted, comments dropped, documents in kustomize's resource
order (Namespace first, CRDs before what uses them, custom kinds last). The
output does not depend on which renderer produced a document or on Helm's
serialisation changing between versions, and two objects with one identity
are an error at render time rather than a surprise in the cluster.

### 🌳 Root Application

A cluster that declares `application` (`{}` is enough) gets an app-of-apps at
`deploy/<cluster.path>/<cluster.name>.gen.yaml`: an Application whose source
is that cluster's `applications/` directory. Bootstrap tooling applies that
one file; Argo CD takes it from there. The struct is deep-merged over the
generated one, like a component's `application`:

```cue
clusters: [_]: application: spec: syncPolicy: retry: limit: 10
```

### 🚦 What Argo CD does with it

The generated Applications assume a few things. Change any of them through
`application` on a component or a cluster.

- **One Argo CD per cluster.** Every Application targets `in-cluster`, the
  cluster Argo CD itself runs on.
- **Nothing is deleted from the cluster.** Applications sync automatically,
  but with `prune: false`: remove an object from CUE and its file goes, while
  the object keeps running until you delete it.
- **Waves don't wait for each other.** Argo CD starts them in order, but by
  default it doesn't check the health of the Applications in one before it
  starts the next. [Make waves wait](https://rasm.sh/docs/concepts/output#make-waves-wait)
  has the setting that changes this.
- **Namespaces are created on sync**, by the `CreateNamespace=true` option.
  With another GitOps tool, declare them yourself.

If Argo CD does not sync the fleet, turn the Applications off; `repoURL` is
then not needed:

```cue
clusters: [_]: applications: false
```

To let Argo CD delete what you remove from a component, turn pruning on for
the whole fleet:

```cue
#Component: application: spec: syncPolicy: automated: prune: true
```

This covers the objects inside an instance. When you remove a whole instance,
its Application stays in Argo CD. Delete it there.

### 🗂️ One file per resource

Every rendered object gets its own file, so changing one resource produces a
small diff rather than a hunk in a multi-megabyte manifest:

```
components/coredns/
    _cluster_scoped/coredns/ClusterRole.rbac.authorization.k8s.io.yaml
    _cluster_scoped/coredns/ClusterRoleBinding.rbac.authorization.k8s.io.yaml
    kube-system/coredns/ConfigMap.yaml
    kube-system/coredns/Deployment.apps.yaml
    kube-system/kube-dns/Service.yaml
```

Name first, kind last: the objects that make up one thing sit in one
directory, the way a Helm chart's `templates/` reads. The group is part of
the file name because kind + namespace + name is not unique. Kinds keep their
case; characters Kubernetes permits in names but filesystems dislike (`:`)
become `_`. Generated Applications set `spec.source.directory.recurse: true`
so Argo CD reads the whole tree.



### 🧩 Kustomize Applications

Argo CD only offers image overrides -- what
[Argo CD Image Updater](https://argocd-image-updater.readthedocs.io) sets --
on Helm and Kustomize sources, never on a plain directory. A component that
needs them sets `applicationSource`:

```cue
components: app: applicationSource: "kustomize"
```

The instance's directory then gets a `kustomization.yaml` listing every file
rasm rendered there, sorted, and its Application drops
`directory.recurse` (Argo CD rejects a source that is both). What Argo CD
applies is unchanged: the kustomization only lists the files, with no patches
or transformers, until an override is set on the Application.

An override set in the cluster is drift to whoever manages the Application,
so the app-of-apps above it needs an `ignoreDifferences` on
`/spec/source/kustomize` to keep it.

### ✂️ Stale files are removed

`deploy/<cluster.path>/` belongs to rasm: after a successful render it deletes
any `.yaml` under that cluster's `components/` and `applications/` that the
render did not write, and the directories that leaves empty. Dropping a
resource from CUE removes its file; dropping an instance removes its directory
and its Application. Each removal is announced and counted under `changed`.

An orphan file would be a resource Argo CD keeps applying. The object itself
stays on the cluster unless [pruning is on](#-what-argo-cd-does-with-it). The
limits:

- Nothing is deleted unless the whole render succeeded.
- Only the clusters rendered this run are pruned; `--cluster X` never touches
  another cluster's tree, and `--instance` prunes nothing.
- Only `.yaml` files under `components/` and `applications/`; dotfiles and
  dot-directories are left alone.
- A tree under `deploy/` that belongs to no cluster in the fleet is reported,
  not removed: its Applications may still be live on that cluster.
- `--keep-stale` keeps everything.

`docs/design.md` explains the design choices.

## 🔀 Contributing

Report a problem or suggest an idea in an
[issue](https://github.com/laecet/rasm/issues), and send changes as a pull
request; CI runs the Go checks on each one. Before a change is done, `gofmt`,
`go vet` and `go test` must pass and the examples must re-render without
changes: [AGENTS.md](AGENTS.md) lists the commands and conventions. Commits
follow Conventional Commits, and every push of `main` to GitHub is a release ([Releasing](#releasing)).

## 🙏 Thanks

rasm is heavily inspired by [Holos](https://github.com/holos-run/holos).
Thank you to its authors and contributors for their work and for sharing it as
open source.
