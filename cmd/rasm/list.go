package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/laecet/rasm/v2/internal/model"
	"github.com/laecet/rasm/v2/internal/ui"
)

// listedCluster is one cluster in `rasm list --json`.
type listedCluster struct {
	Name      string            `json:"name"`
	Path      string            `json:"path"`
	Fields    map[string]string `json:"fields"`
	Instances []listedInstance  `json:"instances"`
}

type listedInstance struct {
	Instance  string `json:"instance"`
	Group     string `json:"group,omitempty"`
	Component string `json:"component"`
	Namespace string `json:"namespace"`
	Wave      int    `json:"wave"`
	Package   string `json:"package"`
}

func listCmd() *cobra.Command {
	var (
		o      = fleetOptions{evalSelectedOnly: true}
		asJSON bool
	)
	c := &cobra.Command{
		Use:   "list",
		Short: "List the clusters and their instances",
		Long: `list prints every cluster in the fleet with its deploy path and selectable
fields, and under it every instance in wave order with its component,
namespace and CUE package. --json gives the same as an array for scripts.`,
		Example: `  rasm list
  rasm list --select env=prod
  rasm list --json | jq -r '.[].name'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			rep := o.reporter()
			defer rep.Finish("")
			_, insts, err := o.load(rep)
			rep.Finish("")
			if err != nil {
				return err
			}
			listed := listClusters(insts)
			if asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(listed)
			}
			printList(listed)
			return nil
		},
	}
	o.addFlags(c)
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON instead of text")
	return c
}

// listClusters groups instances by cluster, clusters by name.
func listClusters(insts []model.Instance) []listedCluster {
	byName := map[string]*listedCluster{}
	for _, i := range insts {
		lc, ok := byName[i.Cluster.Name]
		if !ok {
			lc = &listedCluster{Name: i.Cluster.Name, Path: i.Cluster.Path, Fields: i.Cluster.Fields}
			if lc.Fields == nil {
				lc.Fields = map[string]string{}
			}
			byName[i.Cluster.Name] = lc
		}
		lc.Instances = append(lc.Instances, listedInstance{
			Instance: i.Instance, Group: i.Group, Component: i.Component, Namespace: i.Namespace, Wave: i.SyncWave, Package: i.Path,
		})
	}
	out := make([]listedCluster, 0, len(byName))
	for _, lc := range byName {
		out = append(out, *lc)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

func printList(listed []listedCluster) {
	st := ui.NewStyles()
	tty := ui.Interactive(os.Stdout)
	for n, lc := range listed {
		if n > 0 {
			fmt.Println()
		}
		fields := describeFields(lc.Fields)
		if tty {
			fmt.Printf("%s  %s  %s\n", st.Title.Render(lc.Name), st.Dim.Render("deploy/"+lc.Path), st.Dim.Render(fields))
		} else {
			fmt.Printf("%s  deploy/%s  %s\n", lc.Name, lc.Path, fields)
		}
		rows := make([][]string, 0, len(lc.Instances))
		for _, in := range lc.Instances {
			inst := in.Instance
			if in.Group != "" {
				inst = in.Group + "/" + in.Instance
			}
			rows = append(rows, []string{fmt.Sprint(in.Wave), inst, in.Component, in.Namespace, in.Package})
		}
		ui.Table(os.Stdout, []string{"WAVE", "INSTANCE", "COMPONENT", "NAMESPACE", "PACKAGE"}, rows)
	}
}

// describeFields renders the selectable fields as key=value, skipping the
// ones already on the line.
func describeFields(fields map[string]string) string {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		if k == "name" || k == "path" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+fields[k])
	}
	return strings.Join(parts, " ")
}
