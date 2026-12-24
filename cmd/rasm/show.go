package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	yaml "gopkg.in/yaml.v3"

	"github.com/laecet/rasm/v2/internal/emit"
	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/ui"
)

func showCmd() *cobra.Command {
	var (
		o      = fleetOptions{evalSelectedOnly: true}
		values bool
	)
	c := &cobra.Command{
		Use:   "show",
		Short: "Print rendered manifests to stdout instead of writing them",
		Long: `show renders the selected instances exactly as render would and prints the
manifests to stdout as one YAML stream, writing and pruning nothing. With
--values it prints what each instance evaluated to instead -- its charts
with their values, kustomizations, declared resources and Application
overrides -- which is the thing to look at when a render is not what you
expected. On a terminal with no selection it asks which instance.`,
		Example: `  rasm show --cluster aws-eu-central-1-dev --instance argocd
  rasm show --cluster aws-eu-central-1-dev --instance argocd | kubeconform -strict
  rasm show --cluster aws-eu-central-1-dev --instance argocd --values`,
		RunE: func(cmd *cobra.Command, args []string) error {
			pick := !o.filtered()
			if pick && !ui.CanPrompt() {
				return fmt.Errorf("show needs a selection: --cluster, --instance or --select (the whole fleet is a lot of YAML; use render for that)")
			}
			rep := o.reporter()
			defer rep.Finish("")
			f, insts, err := o.load(rep)
			if err != nil {
				return err
			}
			if pick {
				rep.Finish("")
				inst, err := pickInstance(insts)
				if err != nil {
					return err
				}
				insts = []model.Instance{inst}
				rep = o.reporter()
				defer rep.Finish("")
			}
			if values {
				rep.Finish("")
				for n, inst := range insts {
					if n > 0 {
						fmt.Println("---")
					}
					out, err := yaml.Marshal(evaluated(inst))
					if err != nil {
						return err
					}
					os.Stdout.Write(out)
				}
				return nil
			}
			rep.Stage("rendering", perCluster(insts))
			r, disk := o.newRenderer(f.ModuleRoot, rep)
			checks := newOutputChecker(f.ModuleRoot, disk)
			var streams [][]byte
			for _, inst := range insts {
				rep.Working(inst.Cluster.Name, inst.Slug())
				docs, err := renderDocs(r, checks, inst)
				if err != nil {
					return err
				}
				streams = append(streams, emit.Single(docs))
				rep.Done(inst.Cluster.Name, inst.Slug())
			}
			rep.Finish("")
			checks.print(os.Stderr, rep.Styles())
			for n, s := range streams {
				if len(s) == 0 {
					continue
				}
				if n > 0 {
					fmt.Println("---")
				}
				os.Stdout.Write(s)
			}
			return nil
		},
	}
	o.addFlags(c)
	o.addChartsFlag(c)
	c.Flags().BoolVar(&values, "values", false, "print what each instance evaluated to, not the manifests")
	return c
}

// shownInstance is what `show --values` prints: the instance as evaluated,
// in the order one reads it.
type shownInstance struct {
	Cluster        string           `yaml:"cluster"`
	Instance       string           `yaml:"instance"`
	Group          string           `yaml:"group,omitempty"`
	Component      string           `yaml:"component"`
	Package        string           `yaml:"package"`
	Wave           int              `yaml:"wave"`
	Namespace      string           `yaml:"namespace"`
	Source         string           `yaml:"applicationSource,omitempty"`
	Charts         []map[string]any `yaml:"charts,omitempty"`
	Kustomizations []any            `yaml:"kustomizations,omitempty"`
	Resources      []any            `yaml:"resources,omitempty"`
	Unchecked      []any            `yaml:"uncheckedResources,omitempty"`
	Application    any              `yaml:"application,omitempty"`
}

func evaluated(inst model.Instance) shownInstance {
	s := shownInstance{
		Cluster: inst.Cluster.Name, Instance: inst.Instance, Group: inst.Group, Component: inst.Component, Package: inst.Path,
		Wave: inst.SyncWave, Namespace: inst.Namespace, Source: inst.ApplicationSource,
	}
	for _, c := range inst.Charts {
		m := map[string]any{"name": c.Name, "release": c.Release, "namespace": c.Namespace}
		if c.Version != "" {
			m["version"] = c.Version
		}
		switch {
		case c.Git != nil:
			m["git"] = map[string]any{"url": c.Git.URL, "ref": c.Git.Ref, "path": c.Git.Path}
		case c.URL != "":
			m["url"] = c.URL
		case c.Repo != "":
			m["repo"] = c.Repo
		case c.Path != "":
			m["path"] = c.Path
		}
		m["values"] = fromJSON(c.Values)
		if c.Kustomize != nil {
			m["kustomize"] = fromJSON(c.Kustomize)
		}
		s.Charts = append(s.Charts, m)
	}
	for _, k := range inst.Kustomizations {
		s.Kustomizations = append(s.Kustomizations, fromJSON(k))
	}
	for _, r := range inst.Resources {
		s.Resources = append(s.Resources, fromJSON(r))
	}
	for _, r := range inst.Unchecked {
		s.Unchecked = append(s.Unchecked, fromJSON(r))
	}
	if len(inst.Application) > 0 {
		s.Application = fromJSON(inst.Application)
	}
	return s
}

// fromJSON decodes raw JSON into plain values YAML can print, keeping key
// order unspecified but deterministic (yaml.v3 sorts maps).
func fromJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := yaml.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	return v
}
