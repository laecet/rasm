package main

import (
	"github.com/spf13/cobra"

	"github.com/laecet/rasm/v2/internal/crd"
	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/ui"
)

func vendorListCmd() *cobra.Command {
	var src string
	c := &cobra.Command{
		Use:   "list",
		Short: "List the vendored CRD schemas, their sources and versions",
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := model.ModuleRoot(src)
			if err != nil {
				return err
			}
			lock, err := crd.ReadLock(root)
			if err != nil {
				return err
			}
			schemas, err := crd.Vendored(root)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(schemas))
			for _, s := range schemas {
				e, ok := lock.Schemas[s.ImportPath]
				if !ok {
					rows = append(rows, []string{s.Kind, s.APIVersion, "(not in lock; vendored by hand or by timoni)", "", ""})
					continue
				}
				rows = append(rows, []string{s.Kind, s.APIVersion, e.Source, e.SourceVersion, e.VendoredAt})
			}
			ui.Table(cmd.OutOrStdout(), []string{"KIND", "API VERSION", "SOURCE", "VERSION", "VENDORED"}, rows)
			return nil
		},
	}
	c.Flags().StringVar(&src, "src", ".", "path to the CUE fleet module")
	return c
}
