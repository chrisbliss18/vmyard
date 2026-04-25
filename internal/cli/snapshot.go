package cli

import (
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/chrisbliss18/vmyard/internal/libvirtx"
	"github.com/chrisbliss18/vmyard/internal/prompt"
	"github.com/chrisbliss18/vmyard/internal/ui"
	"github.com/chrisbliss18/vmyard/internal/zfs"
	"github.com/spf13/cobra"
)

const snapshotExplainer = `
There are two snapshot mechanisms available:

  zfs      - A ZFS snapshot of the VM's zvol. Instant, very cheap (copy-on-write),
             and ideal as a rollback point before a risky change. Captures disk
             state only. Works whether the VM is running or stopped, though
             snapshotting a running VM gives you a crash-consistent view only.
             Recommended default for this environment.

  libvirt  - A libvirt domain snapshot via virsh. For raw zvol-backed disks this
             requires an external qcow2 overlay (we pass --disk-only automatically),
             which shifts future writes into the overlay file. With --with-memory
             it also captures RAM state for a crash-safe checkpoint of a running
             VM. Heavier and more awkward than ZFS on this setup.
`

func newSnapshotCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "snapshot",
		Short: "Create, list, and delete VM snapshots",
		Long:  snapshotExplainer,
	}
	cmd.AddCommand(snapshotCreateCmd(), snapshotListCmd(), snapshotDeleteCmd())
	return cmd
}

func snapshotCreateCmd() *cobra.Command {
	var (
		snapType    string
		snapName    string
		description string
		withMemory  bool
		yes         bool
	)
	cmd := &cobra.Command{
		Use:   "create <vm>",
		Short: "Create a snapshot of a VM",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			vm := args[0]
			if !libvirtx.Exists(vm) {
				return fmt.Errorf("no such VM: %s", vm)
			}
			t, err := resolveSnapshotType(snapType, yes)
			if err != nil {
				return err
			}
			if snapName == "" {
				snapName = fmt.Sprintf("snap-%s", time.Now().UTC().Format("20060102-150405"))
			}

			switch t {
			case "zfs":
				dataset := cfg.ZvolParent + "/" + vm
				if !zfs.Exists(dataset) {
					return fmt.Errorf("zvol dataset not found: %s", dataset)
				}
				ui.Info("Creating ZFS snapshot %s@%s", dataset, snapName)
				if err := zfs.Snapshot(dataset, snapName); err != nil {
					return err
				}
				ui.Success("ZFS snapshot %s@%s created", dataset, snapName)
				return nil
			case "libvirt":
				opts := []string{"--atomic"}
				if !withMemory {
					opts = append(opts, "--disk-only")
				}
				ui.Info("Creating libvirt snapshot %q (opts: %v)", snapName, opts)
				if err := libvirtx.SnapshotCreateAs(vm, snapName, description, opts); err != nil {
					return err
				}
				ui.Success("libvirt snapshot %s created", snapName)
				return nil
			default:
				return fmt.Errorf("unknown snapshot type: %s", t)
			}
		},
	}
	cmd.Flags().StringVar(&snapType, "type", "", "zfs | libvirt (prompts with explainer if unset)")
	cmd.Flags().StringVarP(&snapName, "name", "n", "", "Snapshot name (default: snap-<timestamp>)")
	cmd.Flags().StringVar(&description, "description", "", "Description (libvirt only)")
	cmd.Flags().BoolVar(&withMemory, "with-memory", false, "Include RAM state (libvirt only; implies no --disk-only)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Assume the default type (zfs) when --type is unset")
	return cmd
}

func resolveSnapshotType(flag string, yes bool) (string, error) {
	if flag != "" {
		if flag != "zfs" && flag != "libvirt" {
			return "", fmt.Errorf("--type must be zfs or libvirt")
		}
		return flag, nil
	}
	if yes {
		return "zfs", nil
	}
	fmt.Print(snapshotExplainer)
	idx, _, err := prompt.Choice("Which snapshot type?", []string{"zfs (recommended)", "libvirt"}, 0)
	if err != nil {
		return "", err
	}
	if idx == 0 {
		return "zfs", nil
	}
	return "libvirt", nil
}

func snapshotListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list <vm>",
		Short: "List ZFS + libvirt snapshots for a VM",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			vm := args[0]
			if !libvirtx.Exists(vm) {
				return fmt.Errorf("no such VM: %s", vm)
			}
			dataset := cfg.ZvolParent + "/" + vm

			zfsSnaps, _ := zfs.ListSnapshots(dataset)
			libSnaps, _ := libvirtx.SnapshotList(vm)

			if len(zfsSnaps) == 0 && len(libSnaps) == 0 {
				fmt.Println("No snapshots.")
				return nil
			}

			tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
			fmt.Fprintln(tw, "TYPE\tNAME")
			for _, s := range zfsSnaps {
				fmt.Fprintf(tw, "zfs\t%s\n", s)
			}
			for _, s := range libSnaps {
				fmt.Fprintf(tw, "libvirt\t%s\n", s)
			}
			return tw.Flush()
		},
	}
}

func snapshotDeleteCmd() *cobra.Command {
	var snapType string
	cmd := &cobra.Command{
		Use:   "delete <vm> <snapshot>",
		Short: "Delete a snapshot",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			vm, snap := args[0], args[1]
			t, err := inferSnapshotType(vm, snap, snapType)
			if err != nil {
				return err
			}
			switch t {
			case "zfs":
				return zfs.DestroyRecursive(cfg.ZvolParent + "/" + vm + "@" + snap)
			case "libvirt":
				return libvirtx.SnapshotDelete(vm, snap)
			}
			return fmt.Errorf("unknown type")
		},
	}
	cmd.Flags().StringVar(&snapType, "type", "", "zfs | libvirt (inferred if unique)")
	return cmd
}

func inferSnapshotType(vm, snap, flag string) (string, error) {
	if flag != "" {
		return flag, nil
	}
	zfsSnaps, _ := zfs.ListSnapshots(cfg.ZvolParent + "/" + vm)
	libSnaps, _ := libvirtx.SnapshotList(vm)
	inZFS := contains(zfsSnaps, snap)
	inLib := contains(libSnaps, snap)
	switch {
	case inZFS && inLib:
		return "", fmt.Errorf("snapshot name %q exists in both zfs and libvirt; pass --type", snap)
	case inZFS:
		return "zfs", nil
	case inLib:
		return "libvirt", nil
	}
	return "", fmt.Errorf("snapshot %q not found in zfs or libvirt", snap)
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
