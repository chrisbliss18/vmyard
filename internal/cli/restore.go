package cli

import (
	"fmt"

	"github.com/chrisbliss18/vmyard/internal/libvirtx"
	"github.com/chrisbliss18/vmyard/internal/prompt"
	"github.com/chrisbliss18/vmyard/internal/ui"
	"github.com/chrisbliss18/vmyard/internal/zfs"
	"github.com/spf13/cobra"
)

func newRestoreCmd() *cobra.Command {
	var snapType string
	var yes bool
	cmd := &cobra.Command{
		Use:   "restore <vm> <snapshot>",
		Short: "Restore a VM from a snapshot (zfs rollback or virsh snapshot-revert)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			vm, snap := args[0], args[1]
			if !libvirtx.Exists(vm) {
				return fmt.Errorf("no such VM: %s", vm)
			}
			t, err := inferSnapshotType(vm, snap, snapType)
			if err != nil {
				return err
			}

			state, _ := libvirtx.State(vm)
			if state == libvirtx.StateRunning {
				if !yes {
					ok, perr := prompt.Confirm(fmt.Sprintf("%s is running. Force-stop it before restore?", vm), false)
					if perr != nil {
						return perr
					}
					if !ok {
						return fmt.Errorf("aborted")
					}
				}
				ui.Info("Stopping %s (force)", vm)
				_ = libvirtx.Destroy(vm)
			}

			switch t {
			case "zfs":
				dataset := cfg.ZvolParent + "/" + vm
				if !yes {
					ok, perr := prompt.Confirm(
						fmt.Sprintf("zfs rollback will destroy any snapshots newer than %s@%s. Continue?", dataset, snap),
						false)
					if perr != nil {
						return perr
					}
					if !ok {
						return fmt.Errorf("aborted")
					}
				}
				ui.Info("Rolling back %s to @%s", dataset, snap)
				if err := zfs.Rollback(dataset, snap); err != nil {
					return err
				}
				ui.Success("rolled back %s to @%s", dataset, snap)
				return nil
			case "libvirt":
				ui.Info("Reverting %s to libvirt snapshot %s", vm, snap)
				if err := libvirtx.SnapshotRevert(vm, snap, yes); err != nil {
					return err
				}
				ui.Success("reverted %s to %s", vm, snap)
				return nil
			}
			return fmt.Errorf("unknown snapshot type")
		},
	}
	cmd.Flags().StringVar(&snapType, "type", "", "zfs | libvirt (inferred if unique)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip confirmations")
	return cmd
}
