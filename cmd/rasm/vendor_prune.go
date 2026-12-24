package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/laecet/rasm/v2/internal/crd"
	"github.com/laecet/rasm/v2/internal/emit"
	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/ui"
)

func vendorPruneCmd() *cobra.Command {
	var (
		o     fleetOptions
		check bool
		yes   bool
	)
	c := &cobra.Command{
		Use:   "prune",
		Short: "Remove vendored schemas that no component uses and no chart ships",
		Long: `Evaluates the fleet, collects the apiVersion and kind of every object
declared under Resources, and removes from cue.mod/gen each package that
none of them uses, that no CUE file of the module imports, and that is not
in the lock (not shipped by a chart or kustomization, not vendored by rasm
vendor crd). Schemas left behind by a controller that is gone, or vendored
for a trial, go away; so does the ambiguity they cause when two groups
define one kind. The core Kubernetes schemas under k8s.io/ are never
touched.

--check removes nothing and exits 1 if anything would be removed. On a
terminal the packages are listed and confirmed before removal; --yes
skips the question. --cluster, --instance and --select are refused:
usage is always the whole fleet's.`,
		Example: `  rasm vendor prune --check
  rasm vendor prune`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if o.filtered() {
				return fmt.Errorf("vendor prune decides from the whole fleet's usage; drop %s", o.describe())
			}
			rep := o.reporter()
			defer rep.Finish("")
			f, _, err := o.load(rep)
			rep.Finish("")
			if err != nil {
				return err
			}
			used := usedKinds(f.Instances)
			prune, kept, err := crd.Unused(f.ModuleRoot, used)
			if err != nil {
				return err
			}
			st := ui.NewStyles()
			out := ui.Output(cmd.OutOrStdout())
			if len(prune) == 0 {
				fmt.Fprintln(out, st.Dim.Render("nothing to prune: every vendored schema is used or shipped by a chart"))
				return nil
			}
			for _, p := range prune {
				fmt.Fprintf(out, "%s cue.mod/gen/%s\n", st.Warn.Render("✂ unused"), p)
			}
			keptNote := fmt.Sprintf("%d kept (%d used by components)", kept, len(used))
			if check {
				fmt.Fprintln(out, st.Dim.Render(fmt.Sprintf("%d packages would be removed; %s", len(prune), keptNote)))
				return checkFailed(fmt.Sprintf("%d vendored packages are unused", len(prune)))
			}
			if !yes && ui.CanPrompt() {
				ok, err := ui.Confirm(fmt.Sprintf("Remove %d unused packages from cue.mod/gen?", len(prune)), "")
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(out, st.Dim.Render("left in place"))
					return nil
				}
			}
			for _, p := range prune {
				if err := os.RemoveAll(filepath.Join(f.ModuleRoot, "cue.mod", "gen", filepath.FromSlash(p))); err != nil {
					return err
				}
			}
			emit.RemoveEmptyDirs(filepath.Join(f.ModuleRoot, "cue.mod", "gen"))
			crd.Forget(f.ModuleRoot)
			fmt.Fprintln(out, st.Dim.Render(fmt.Sprintf("%d packages removed; %s", len(prune), keptNote)))
			return nil
		},
	}
	o.addFlags(c)
	c.Flags().BoolVar(&check, "check", false, "remove nothing; exit 1 if anything would be removed")
	c.Flags().BoolVarP(&yes, "yes", "y", false, "remove without asking")
	return c
}

// usedKinds is the crd.KindKey of every object the instances declare under
// Resources.
func usedKinds(insts []model.Instance) map[string]bool {
	used := map[string]bool{}
	for _, inst := range insts {
		for _, raw := range inst.Resources {
			var m struct {
				APIVersion string `json:"apiVersion"`
				Kind       string `json:"kind"`
			}
			if json.Unmarshal(raw, &m) == nil && m.Kind != "" {
				used[crd.KindKey(m.APIVersion, m.Kind)] = true
			}
		}
	}
	return used
}
