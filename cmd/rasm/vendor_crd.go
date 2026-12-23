package main

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/laecet/rasm/internal/crd"
	"github.com/laecet/rasm/internal/model"
)

func vendorCRDCmd() *cobra.Command {
	var (
		src   string
		files []string
		kinds []string
	)
	c := &cobra.Command{
		Use:   "crd -f <crd.yaml|url> [-f ...] [--kind Kind[.group],...]",
		Short: "Generate CUE schemas from one CRD manifest and say how to register them",
		Long: `Generates, with timoni's CRD importer built into rasm, one CUE package per
kind and version under cue.mod/gen/<group>/<kind>/<version>/ and records the
source in cue.mod/gen/crds.lock.json. The kind is declarable under Resources
from then on: rasm registers vendored kinds itself. A manifest holding many
CRDs (a controller's install.yaml) can be narrowed with --kind.

For the CRDs a fleet's charts and kustomizations ship, ` + "`rasm vendor crds`" + `
needs no URL at all.`,
		Example: `  rasm vendor crd -f https://raw.githubusercontent.com/cilium/cilium/v1.20.1/pkg/k8s/apis/cilium.io/client/crds/v2/ciliumclusterwidenetworkpolicies.yaml
  rasm vendor crd -f https://github.com/fluxcd/flux2/releases/download/v2.7.0/install.yaml --kind Kustomization,HelmRelease`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(files) == 0 {
				return fmt.Errorf("-f is required: a CRD YAML file or URL")
			}
			root, err := model.ModuleRoot(src)
			if err != nil {
				return err
			}
			gen := filepath.Join(root, "cue.mod", "gen")
			before, err := crd.Take(gen)
			if err != nil {
				return err
			}
			for _, f := range files {
				_, skipped, err := crd.Vendor(cmd.Context(), root, f, kinds)
				if err != nil {
					return fmt.Errorf("vendor crd -f %s: %w", f, err)
				}
				for _, sk := range skipped {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s: skipped %s\n", f, sk)
				}
			}
			after, err := crd.Take(gen)
			if err != nil {
				return err
			}
			return reportVendored(cmd, gen, before.Changed(after))
		},
	}
	c.Flags().StringArrayVarP(&files, "file", "f", nil, "CRD YAML file or URL (repeatable)")
	c.Flags().StringSliceVar(&kinds, "kind", nil, "only these kinds, as Kind or Kind.group (default: every CRD in the manifest)")
	c.Flags().StringVar(&src, "src", ".", "path to the CUE fleet module")
	return c
}
