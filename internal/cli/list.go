package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/chrisbliss18/vmyard/internal/libvirtx"
	"github.com/chrisbliss18/vmyard/internal/meta"
	"github.com/spf13/cobra"
)

func newListCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List VMs",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runList(asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output as JSON")
	return cmd
}

type listRow struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	MAC     string `json:"mac,omitempty"`
	IP      string `json:"ip,omitempty"`
	Image   string `json:"image,omitempty"`
	Created string `json:"created,omitempty"`
}

func runList(asJSON bool) error {
	names, err := libvirtx.ListAll()
	if err != nil {
		return err
	}

	rows := make([]listRow, 0, len(names))
	for _, n := range names {
		state, _ := libvirtx.State(n)
		row := listRow{Name: n, State: string(state)}
		if ifs, err := libvirtx.IfList(n); err == nil && len(ifs) > 0 {
			row.MAC = ifs[0].MAC
		}
		if entries, _, err := libvirtx.IfAddrs(n); err == nil && len(entries) > 0 {
			row.IP = libvirtx.PreferredAddr(entries)
		}
		if info, _ := meta.Load(n); info != nil {
			row.Image = info.Image
			row.Created = info.Created
		}
		rows = append(rows, row)
	}

	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rows)
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSTATE\tMAC\tIP\tIMAGE\tCREATED")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			r.Name, r.State, dashIfEmpty(r.MAC), dashIfEmpty(r.IP),
			dashIfEmpty(r.Image), dashIfEmpty(r.Created))
	}
	return tw.Flush()
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
