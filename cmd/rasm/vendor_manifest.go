package main

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/laecet/rasm/v2/internal/crd"
	"github.com/laecet/rasm/v2/internal/model"
)

// vendorManifests vendors CRD manifests by hand, for `rasm vendor crds -f`.
func vendorManifests(cmd *cobra.Command, src string, files, kinds []string) error {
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
			return fmt.Errorf("vendor crds -f %s: %w", f, err)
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
}
