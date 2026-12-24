package main

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/laecet/rasm/v2/internal/crd"
	"github.com/laecet/rasm/v2/internal/emit"
	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/ui"
)

func vendorUpdateCmd() *cobra.Command {
	var (
		src   string
		check bool
		yes   bool
	)
	c := &cobra.Command{
		Use:   "update",
		Short: "Re-fetch every URL and path source in the lock and regenerate its schemas",
		Long: `Re-vendors every schema whose lock entry names a URL or a path. Schemas
that came from charts and kustomizations are refreshed by ` + "`rasm vendor crds`" + `,
which renders them at the version the fleet deploys. --check writes
nothing and exits 1 if anything upstream changed, which is how a source
pinned to a branch rather than a tag is caught. On a terminal the schemas
that changed are listed and confirmed before being overwritten; --yes
skips the question.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := model.ModuleRoot(src)
			if err != nil {
				return err
			}
			st := ui.NewStyles()
			out := ui.Output(cmd.OutOrStdout())
			n, pending, err := crd.Refresh(cmd.Context(), root, func(source, skipped string) {
				fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s: skipped %s\n", source, skipped)
			})
			if err != nil {
				return err
			}
			changed := 0
			var stale []string // packages of kinds upstream no longer ships
			for _, r := range pending {
				for _, p := range r.Stale {
					stale = append(stale, p.Path)
					fmt.Fprintf(out, "%s cue.mod/gen/%s/types_gen.cue %s\n", st.Warn.Render("gone"), p.Path, st.Dim.Render(r.Source+" no longer ships "+p.Kinds))
				}
				for _, k := range r.Changed {
					fmt.Fprintf(out, "%s cue.mod/gen/%s/types_gen.cue %s\n", st.OK.Render("changed"), k, st.Dim.Render("from "+r.Source))
				}
				changed += len(r.Changed)
			}
			switch {
			case changed == 0 && len(stale) == 0:
				fmt.Fprintln(out, st.Dim.Render(fmt.Sprintf("%d URL and path sources checked; all current", n)))
				return nil
			case check:
				return checkFailed(fmt.Sprintf("cue.mod/gen is out of date: %d schema files would change, %d would be removed", changed, len(stale)))
			}
			if !yes && ui.CanPrompt() {
				ok, err := ui.Confirm(fmt.Sprintf("Overwrite %d and remove %d schema files under cue.mod/gen?", changed, len(stale)), "")
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(out, st.Dim.Render("left as they are"))
					return nil
				}
			}
			for _, r := range pending {
				if len(r.Changed) == 0 {
					continue
				}
				if _, err := r.Gen.Write(root); err != nil {
					return err
				}
			}
			if len(stale) > 0 {
				if err := crd.Drop(root, stale); err != nil {
					return err
				}
				emit.RemoveEmptyDirs(filepath.Join(root, "cue.mod", "gen"))
			}
			crd.Forget(root)
			fmt.Fprintln(out, st.Dim.Render(fmt.Sprintf("%d schema files written, %d removed", changed, len(stale))))
			return nil
		},
	}
	c.Flags().StringVar(&src, "src", ".", "path to the CUE fleet module")
	c.Flags().BoolVar(&check, "check", false, "write nothing; exit 1 if any schema would change")
	c.Flags().BoolVarP(&yes, "yes", "y", false, "overwrite without asking")
	return c
}
