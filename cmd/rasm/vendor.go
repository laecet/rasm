package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/laecet/rasm/v2/internal/crd"
	"github.com/laecet/rasm/v2/internal/ui"
)

func vendorCmd() *cobra.Command {
	c := &cobra.Command{Use: "vendor", Short: "Vendor CRD schemas into cue.mod/gen"}
	c.AddCommand(vendorCRDsCmd())
	c.AddCommand(&cobra.Command{Use: "crd", Hidden: true, DisableFlagParsing: true,
		RunE: func(*cobra.Command, []string) error {
			return errors.New("unknown command `rasm vendor crd`; to vendor one manifest, use `rasm vendor crds -f <file or url>`")
		}})
	c.AddCommand(vendorListCmd())
	c.AddCommand(vendorUpdateCmd())
	c.AddCommand(vendorPruneCmd())
	return c
}

// reportVendored prints what changed under cue.mod/gen.
func reportVendored(cmd *cobra.Command, gen string, changed []string) error {
	out := ui.Output(cmd.OutOrStdout())
	st := ui.NewStyles()
	if len(changed) == 0 {
		fmt.Fprintln(out, st.Dim.Render("nothing new under cue.mod/gen; every schema was already vendored at this version"))
		return nil
	}
	for _, rel := range changed {
		schemas, err := crd.Parse(gen, rel)
		if err != nil {
			fmt.Fprintf(out, "%s cue.mod/gen/%s %s\n", st.OK.Render("wrote"), rel, st.Dim.Render(fmt.Sprintf("(%v)", err)))
			continue
		}
		kinds := make([]string, 0, len(schemas))
		for _, s := range schemas {
			kinds = append(kinds, s.Kind+" ("+s.APIVersion+")")
		}
		fmt.Fprintf(out, "%s cue.mod/gen/%s %s\n", st.OK.Render("wrote"), rel, st.Dim.Render(strings.Join(kinds, ", ")))
	}
	fmt.Fprintln(out, st.Dim.Render("declarable under Resources now; rasm registers vendored kinds itself"))
	return nil
}

// shortSource is a source label fit for a row: the chart or the file name
// without the origin.
func shortSource(label string) string { return crd.ParseSource(label).Short() }
