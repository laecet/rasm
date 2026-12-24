package model

import (
	"cmp"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"cuelang.org/go/cue"
)

// Instance is one component deployed onto one cluster.
type Instance struct {
	Cluster Cluster
	// Component is the name in the wave entry; Instance names the output
	// directory and the Argo CD Application, and is unique per cluster --
	// or per Group, the parent Application the wave entry nests it under.
	Component string
	Instance  string
	Group     string
	// Path is the component's package directory, relative to the module
	// root; the entry package's for an inline component.
	Path      string
	Namespace string
	SyncWave  int
	// "kustomize" or "directory"; empty means directory.
	ApplicationSource string
	Charts            []Chart
	Kustomizations    []json.RawMessage
	// CRDs are the manifests the component asks to have vendored, beyond
	// what its charts and kustomizations ship.
	CRDs []string
	// VendorSkipCRDs are CRD names `rasm vendor crds` leaves out of the
	// component's charts and kustomizations.
	VendorSkipCRDs []string
	// Resources are the objects declared under Resources, and Unchecked those
	// under uncheckedResources.
	Resources []json.RawMessage
	Unchecked []json.RawMessage
	// CheckOutput is the component's checkOutput: "warn", "error" or "off".
	CheckOutput string
	// Merged into the argocd.argoproj.io/sync-options annotation of every
	// CustomResourceDefinition the component renders, from any source.
	CRDSyncOptions []string
	// Merged over the generated Application; nil when the component sets none.
	Application json.RawMessage
}

func (i Instance) OutputBase() string {
	return i.Cluster.Path
}

// Slug is the instance's path under components/ and applications/:
// group/instance when grouped, the instance alone otherwise.
func (i Instance) Slug() string {
	if i.Group == "" {
		return i.Instance
	}
	return i.Group + "/" + i.Instance
}

// ApplicationName is the name of the Argo CD Application rasm writes for
// the instance: the instance, unless the component's `application`
// overrides metadata.name.
func (i Instance) ApplicationName() string {
	if name := applicationNameIn(i.Application); name != "" {
		return name
	}
	return i.Instance
}

// DestinationNamespace is the namespace the instance's Application syncs into:
// the instance's, unless the component's `application` overrides
// spec.destination.namespace. An override of "" or null leaves none.
func (i Instance) DestinationNamespace() string {
	var over struct {
		Spec struct {
			Destination map[string]any `json:"destination"`
		} `json:"spec"`
	}
	if len(i.Application) > 0 && json.Unmarshal(i.Application, &over) == nil {
		if v, set := over.Spec.Destination["namespace"]; set {
			ns, _ := v.(string)
			return ns
		}
	}
	return i.Namespace
}

// inline reports whether the entry package declares the component itself,
// which takes precedence over a directory of the same name.
func (ev *evaluator) inline(name string) bool {
	return ev.comps.Exists() && ev.comps.LookupPath(cue.MakePath(cue.Str(name))).Exists()
}

func (ev *evaluator) component(e waveEntry) (cue.Value, *pkg, error) {
	if ev.inline(e.Name) {
		return ev.comps.LookupPath(cue.MakePath(cue.Str(e.Name))), ev.entry, nil
	}
	p, ok := ev.dirs[e.Path]
	if !ok {
		return cue.Value{}, nil, fmt.Errorf("component %q: package %s not loaded", e.Name, e.Path)
	}
	return p.value.LookupPath(cue.ParsePath("Component")), p, nil
}

func (ev *evaluator) instantiate(pl clusterPlan, e waveEntry) (Instance, error) {
	cl := pl.cl
	comp, owner, err := ev.component(e)
	if err != nil {
		return Instance{}, err
	}
	field := fieldsOf(deploy(comp, pl, e))

	inst := Instance{Cluster: cl, Component: e.Name, Instance: e.Instance, Group: e.Group, SyncWave: e.Wave,
		Path: e.Path, Namespace: "default", CheckOutput: "warn"}
	if owner == ev.entry {
		inst.Path = ev.entryRel
	}
	if e.HasNamespace {
		inst.Namespace = e.Namespace
	}
	if v, err := field("namespace"); err != nil {
		return Instance{}, err
	} else if s, err := v.String(); err == nil {
		inst.Namespace = s
	}
	if v, err := field("syncWave"); err != nil {
		return Instance{}, err
	} else if w, err := v.Int64(); err == nil {
		inst.SyncWave = int(w)
	}
	if v, err := field("checkOutput"); err != nil {
		return Instance{}, err
	} else if s, err := v.String(); err == nil {
		inst.CheckOutput = s
	}
	if v, err := field("applicationSource"); err != nil {
		return Instance{}, err
	} else if s, err := v.String(); err == nil {
		inst.ApplicationSource = s
	}
	if a, err := field("application"); err != nil {
		return Instance{}, err
	} else if a.Exists() {
		b, err := a.MarshalJSON()
		if err != nil {
			return Instance{}, fmt.Errorf("application: %w", err)
		}
		if string(b) != "{}" {
			inst.Application = b
		}
	}
	if inst.Charts, err = readCharts(field, inst.Namespace, cl, ev.ModuleRoot); err != nil {
		return Instance{}, err
	}
	if inst.Kustomizations, err = rawList(field, "kustomizations"); err != nil {
		return Instance{}, err
	}
	for n, raw := range inst.Kustomizations {
		var k struct {
			Resources []string `json:"resources"`
		}
		if json.Unmarshal(raw, &k) == nil {
			for _, res := range k.Resources {
				if err := NoCredentials(res); err != nil {
					return Instance{}, fmt.Errorf("kustomizations[%d].resources: %w", n, err)
				}
			}
		}
	}
	if cs, err := field("crds"); err != nil {
		return Instance{}, err
	} else if cs.Exists() {
		if err := cs.Decode(&inst.CRDs); err != nil {
			return Instance{}, fmt.Errorf("crds: %w", err)
		}
		for _, u := range inst.CRDs {
			if err := NoCredentials(u); err != nil {
				return Instance{}, fmt.Errorf("crds: %w", err)
			}
		}
	}
	if sk, err := field("vendorSkipCRDs"); err != nil {
		return Instance{}, err
	} else if sk.Exists() {
		if err := sk.Decode(&inst.VendorSkipCRDs); err != nil {
			return Instance{}, fmt.Errorf("vendorSkipCRDs: %w", err)
		}
	}
	if so, err := field("crdSyncOptions"); err != nil {
		return Instance{}, err
	} else if so.Exists() {
		if err := so.Decode(&inst.CRDSyncOptions); err != nil {
			return Instance{}, fmt.Errorf("crdSyncOptions: %w", err)
		}
	}
	if ev.withoutResources {
		return inst, nil
	}
	// #Component rejects the field, but nothing makes a component unify with it,
	// and objects must not go missing without a word.
	if v, _ := field("resources"); v.Exists() {
		return Instance{}, fmt.Errorf("`resources` is not a field of a component; declare the objects under `Resources`, or under `uncheckedResources` to leave them unchecked")
	}
	if inst.Unchecked, err = rawList(field, "uncheckedResources"); err != nil {
		return Instance{}, err
	}
	for n, raw := range inst.Unchecked {
		if err := isObject(raw); err != nil {
			return Instance{}, fmt.Errorf("uncheckedResources[%d]: %w", n, err)
		}
	}
	if R, err := field("Resources"); err != nil {
		return Instance{}, err
	} else if R.Exists() {
		if inst.Resources, err = flattenResources(R, owner); err != nil {
			return Instance{}, err
		}
	}
	if len(inst.Charts) == 0 && len(inst.Kustomizations) == 0 && len(inst.Resources) == 0 && len(inst.Unchecked) == 0 {
		return Instance{}, fmt.Errorf("component declares no sources; it needs at least one of `charts`, `kustomizations`, `Resources` or `uncheckedResources`")
	}
	return inst, nil
}

// isObject rejects a document without a kind or apiVersion, which would be
// taken for an empty one and dropped.
func isObject(raw json.RawMessage) error {
	var o struct{ APIVersion, Kind string }
	switch err := json.Unmarshal(raw, &o); {
	case err != nil:
		return err
	case o.Kind == "":
		return fmt.Errorf("the object has no kind")
	case o.APIVersion == "":
		return fmt.Errorf("the object has no apiVersion")
	}
	return nil
}

// deploy fills a wave entry's deployment into its component.
func deploy(comp cue.Value, pl clusterPlan, e waveEntry) cue.Value {
	// Every FillPath is a Unify, and a Unify evaluates the whole value it
	// returns. Filled into the component one field at a time, the component
	// was evaluated once per field, four to six times an instance. So the
	// fields are gathered in a value of their own, which is small, and the
	// component unifies with it once.
	//
	// A wave entry's namespace lands in `namespace`, where the schema's
	// default yields to it.
	d := comp.Context().CompileString("{}").
		FillPath(cue.ParsePath("instance"), e.Instance).
		FillPath(cue.ParsePath("wave"), e.Wave)
	if e.HasNamespace {
		d = d.FillPath(cue.ParsePath("namespace"), e.Namespace)
	}
	// Both parameter sources unify: the cluster's parameters map keyed by
	// instance -- group/instance for a grouped one, so a tenant and a
	// component of one name never share an entry -- and the wave entry's own.
	if p := pl.cv.LookupPath(cue.MakePath(cue.Str("parameters"), cue.Str(e.slug()))); p.Exists() {
		d = d.FillPath(cue.ParsePath("parameters"), p)
	}
	if e.Params.Exists() {
		d = d.FillPath(cue.ParsePath("parameters"), e.Params)
	}
	// The cluster last: it is the large one, and each fill above evaluates
	// what is gathered so far.
	d = d.FillPath(cue.ParsePath("cluster"), pl.cv)
	return comp.Unify(d)
}

// Only the fields rasm reads are evaluated, as a `cue export` of them
// would -- not the whole component. A hidden helper that nothing uses is
// free to be incomplete or even invalid, as `cue export` allows. A field that
// is read and is in error fails here, instead of quietly taking the fallback.
func fieldsOf(r cue.Value) func(string) (cue.Value, error) {
	return func(path string) (cue.Value, error) {
		v := r.LookupPath(cue.ParsePath(path))
		if !v.Exists() {
			return v, nil
		}
		if err := v.Err(); err != nil {
			return v, err
		}
		return v, nil
	}
}

// rawList reads a list field as one JSON document per element.
func rawList(field func(string) (cue.Value, error), name string) ([]json.RawMessage, error) {
	v, err := field(name)
	if err != nil || !v.Exists() {
		return nil, err
	}
	li, err := v.List()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	var out []json.RawMessage
	for n := 0; li.Next(); n++ {
		b, err := li.Value().MarshalJSON()
		if err != nil {
			return nil, fmt.Errorf("%s[%d]: %w", name, n, err)
		}
		out = append(out, b)
	}
	return out, nil
}

// readCharts reads `charts`, defaulting each chart's release and namespace,
// validating its source, and rejecting a release deployed twice.
func readCharts(field func(string) (cue.Value, error), namespace string, cl Cluster, moduleRoot string) ([]Chart, error) {
	cs, err := field("charts")
	if err != nil || !cs.Exists() {
		return nil, err
	}
	li, err := cs.List()
	if err != nil {
		return nil, fmt.Errorf("charts: %w", err)
	}
	var out []Chart
	seen := map[string]bool{}
	for n := 0; li.Next(); n++ {
		var c Chart
		b, err := li.Value().MarshalJSON()
		if err != nil {
			return nil, fmt.Errorf("charts[%d]: %w", n, err)
		}
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("charts[%d]: %w", n, err)
		}
		if c.Name == "" {
			return nil, fmt.Errorf("charts[%d]: `name` is required", n)
		}
		if err := validateChartSource(n, &c, moduleRoot); err != nil {
			return nil, err
		}
		if err := validateChartKustomize(n, &c); err != nil {
			return nil, err
		}
		if c.Release == "" {
			c.Release = c.Name
		}
		if c.Namespace == "" {
			c.Namespace = namespace
		}
		if len(c.Values) == 0 {
			c.Values = json.RawMessage("{}")
		}
		c.KubeVersion = cl.KubernetesVersion
		c.APIVersions = cl.APIVersions
		id := c.Release + "@" + c.Namespace
		if seen[id] {
			return nil, fmt.Errorf("charts[%d]: duplicate release %q in namespace %q; give one a distinct `release`", n, c.Release, c.Namespace)
		}
		seen[id] = true
		out = append(out, c)
	}
	return out, nil
}

// flattenResources turns the Kind -> name -> object registry into documents,
// sorted by kind then name so output does not depend on where in the
// component each object was declared. Marshalling is what evaluates the
// object against its vendored schema; a wrong field surfaces here.
func flattenResources(R cue.Value, owner *pkg) ([]json.RawMessage, error) {
	kinds, err := R.Fields()
	if err != nil {
		return nil, fmt.Errorf("Resources: %w", err)
	}
	type obj struct {
		kind, name string
		body       json.RawMessage
	}
	var objs []obj
	for kinds.Next() {
		sel := kinds.Selector()
		if sel.LabelType() != cue.StringLabel {
			continue
		}
		kind := sel.Unquoted()
		if !owner.registered[kind] {
			return nil, fmt.Errorf("Resources.%s: kind %q has no schema, so nothing would check its fields; vendor it (`rasm vendor crds`, or `rasm vendor crds -f <crd.yaml or url>` for one that no chart ships). Besides Kubernetes' own, the kinds with a schema are: %s",
				kind, kind, cmp.Or(strings.Join(owner.RegisteredKinds(), ", "), "none"))
		}
		names, err := kinds.Value().Fields()
		if err != nil {
			return nil, fmt.Errorf("Resources.%s: %w", kind, err)
		}
		for names.Next() {
			nsel := names.Selector()
			if nsel.LabelType() != cue.StringLabel {
				continue
			}
			if av := names.Value().LookupPath(cue.ParsePath("apiVersion")); av.Exists() && av.Validate(cue.Concrete(true)) != nil {
				return nil, fmt.Errorf("Resources.%s.%s: apiVersion is not determined: kind %q has schemas in more than one API group (`rasm vendor list` shows the vendored ones); set apiVersion on the object, or prune the schemas you do not use (`rasm vendor prune`)",
					kind, nsel.Unquoted(), kind)
			}
			b, err := names.Value().MarshalJSON()
			if err != nil {
				return nil, fmt.Errorf("Resources: %w", err)
			}
			if err := isObject(b); err != nil {
				return nil, fmt.Errorf("Resources.%s.%s: %w; is the component declared as `#Component & {...}`, which fills it in?", kind, nsel.Unquoted(), err)
			}
			objs = append(objs, obj{kind: kind, name: nsel.Unquoted(), body: b})
		}
		// Fields yields only resolved keys: an object whose name is an incomplete
		// expression was skipped above and the render would silently lose it.
		// After the loop, so an object that is reachable fails with its own,
		// more specific error first.
		if err := kinds.Value().Validate(cue.Concrete(true)); err != nil {
			return nil, fmt.Errorf("Resources.%s: %w", kind, err)
		}
	}
	sort.SliceStable(objs, func(a, b int) bool {
		if objs[a].kind != objs[b].kind {
			return objs[a].kind < objs[b].kind
		}
		return objs[a].name < objs[b].name
	})
	out := make([]json.RawMessage, len(objs))
	for i, o := range objs {
		out[i] = o.body
	}
	return out, nil
}
