package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/chrisbliss18/vmyard/internal/libvirtx"
	"github.com/chrisbliss18/vmyard/internal/prompt"
	"github.com/chrisbliss18/vmyard/internal/ui"
	"github.com/chrisbliss18/vmyard/internal/zfs"
	"github.com/spf13/cobra"
)

func newStartCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "start <vm>",
		Short: "Start a VM",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := libvirtx.Start(args[0]); err != nil {
				return err
			}
			ui.Success("started %s", args[0])
			return nil
		},
	}
}

func newStopCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "stop <vm>",
		Short: "Shut down a VM",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if force {
				if err := libvirtx.Destroy(args[0]); err != nil {
					return err
				}
				ui.Success("force-stopped %s", args[0])
				return nil
			}
			if err := libvirtx.Shutdown(args[0]); err != nil {
				return err
			}
			ui.Success("shutdown requested for %s", args[0])
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "Force power-off (virsh destroy)")
	return cmd
}

func newRestartCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "restart <vm>",
		Short: "Reboot a VM",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := libvirtx.Reboot(args[0]); err != nil {
				return err
			}
			ui.Success("reboot requested for %s", args[0])
			return nil
		},
	}
}

func newDestroyCmd() *cobra.Command {
	var yes, keepDisk bool
	cmd := &cobra.Command{
		Use:   "destroy <vm>",
		Short: "Undefine a VM and (optionally) delete its zvol + seed ISO",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if !libvirtx.Exists(name) {
				return fmt.Errorf("no such VM: %s", name)
			}

			if !yes {
				fmt.Printf("This will undefine the libvirt domain %q", name)
				if !keepDisk {
					fmt.Print(" AND DESTROY ITS ZVOL and seed ISO")
				}
				fmt.Println(".")
				ok, err := prompt.Confirm("Proceed?", false)
				if err != nil {
					return err
				}
				if !ok {
					fmt.Println("Aborted.")
					return nil
				}
			}

			if state, _ := libvirtx.State(name); state == libvirtx.StateRunning {
				ui.Info("Stopping %s (force)", name)
				_ = libvirtx.Destroy(name)
			}

			ui.Info("Undefining %s", name)
			if err := libvirtx.Undefine(name); err != nil {
				return err
			}

			if !keepDisk {
				dataset := cfg.ZvolParent + "/" + name
				if zfs.Exists(dataset) {
					ui.Info("Destroying ZVOL %s", dataset)
					if err := zfs.DestroyRecursive(dataset); err != nil {
						ui.Warn("zvol destroy failed: %v", err)
					}
				}
				seed := filepath.Join(cfg.SeedDir, name+"-seed.iso")
				if _, err := os.Stat(seed); err == nil {
					ui.Info("Removing seed ISO %s", seed)
					_ = os.Remove(seed)
				}
			}
			ui.Success("destroyed %s", name)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip confirmation")
	cmd.Flags().BoolVar(&keepDisk, "keep-disk", false, "Keep zvol and seed ISO")
	return cmd
}
