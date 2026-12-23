# A fleet, as packages

The multi-package layout at small scale: three clusters, three components, one
of them deployed twice on one cluster. Render it from this directory:

```
rasm render
```

| Path | What it holds |
| --- | --- |
| `environments/` | the environment records (`dev`, `prod`) clusters point at |
| `clusters/` | one line per cluster in `_Fleet`; waves per cluster, `Baseline` plus per-cluster additions |
| `config/` | shared packages components import (`labels`, `netpol`) |
| `components/<name>/` | one package per component; `podinfo/` is two files contributing to one `Component` |
| `schema.cue` | fleet-wide additions to rasm's `#Component`: namespace declaration, the Application's label and sync options |
| `resources.cue` | hand-written schemas for two core kinds; rasm registers the vendored CRD itself |
| `platform.cue` | maps `clusters.All` onto rasm clusters and asks for each cluster's root Application |
| `cue.mod/gen/` | the CiliumClusterwideNetworkPolicy schema, from `rasm vendor crd` |

`schema.cue`, `resources.cue` and `platform.cue` are `package fleet` at the
module root; so is every `components/<name>/`, which is what lets CUE merge
the root files into each of them.

`aws-eu-dev` deploys `podinfo` twice -- as `podinfo` and as `podinfo-canary`
with its own namespace and `parameters` -- so `deploy/aws/eu-central-1/dev/aws-eu-dev/`
holds two component directories and two Applications for one component.
