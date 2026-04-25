package cli

import (
	"fmt"

	"github.com/chrisbliss18/vmyard/internal/libvirtx"
	"github.com/chrisbliss18/vmyard/internal/meta"
	"github.com/chrisbliss18/vmyard/internal/ui"
	"github.com/chrisbliss18/vmyard/internal/zfs"
	"github.com/spf13/cobra"
)

func newShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <vm>",
		Short: "Show detailed info for a VM",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runShow(args[0])
		},
	}
}

func runShow(name string) error {
	if !libvirtx.Exists(name) {
		return fmt.Errorf("no such VM: %s", name)
	}

	state, _ := libvirtx.State(name)
	ui.Heading(name)
	ui.PrintKV("State", string(state))

	if info, _ := meta.Load(name); info != nil {
		if info.Image != "" {
			ui.PrintKV("Image", info.Image)
		}
		if info.SourceURL != "" {
			ui.PrintKV("Source URL", info.SourceURL)
		}
		if info.Created != "" {
			ui.PrintKV("Created", info.Created)
		}
		if info.PostInstallURL != "" {
			ui.PrintKV("Post-install", info.PostInstallURL)
		}
		if info.Notes != "" {
			ui.PrintKV("Notes", info.Notes)
		}
	}

	ifs, _ := libvirtx.IfList(name)
	for i, ifx := range ifs {
		ui.PrintKV(fmt.Sprintf("IF %d MAC", i), ifx.MAC)
		ui.PrintKV(fmt.Sprintf("IF %d Source", i), ifx.Source)
	}

	if entries, src, err := libvirtx.IfAddrs(name); err == nil && len(entries) > 0 {
		for _, e := range entries {
			ui.PrintKV(fmt.Sprintf("IP (%s)", src), fmt.Sprintf("%s  [%s %s]", e.Addr, e.MAC, e.Proto))
		}
	}

	dataset := cfg.ZvolParent + "/" + name
	if zfs.Exists(dataset) {
		ui.PrintKV("ZVOL", zfs.ZvolPath(dataset))
		if snaps, err := zfs.ListSnapshots(dataset); err == nil && len(snaps) > 0 {
			for _, s := range snaps {
				ui.PrintKV("ZFS snapshot", s)
			}
		}
	}
	return nil
}
