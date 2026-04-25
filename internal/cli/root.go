package cli

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"

	"github.com/chrisbliss18/vmyard/internal/catalog"
	"github.com/chrisbliss18/vmyard/internal/config"
	"github.com/chrisbliss18/vmyard/internal/tui"
	"github.com/spf13/cobra"
)

var cfg *config.Config

func Execute() error {
	c, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	cfg = c
	catalog.SetCustom(cfg.CustomCatalog)

	root := &cobra.Command{
		Use:   "vmyard",
		Short: "VM manager for KVM/libvirt with ZFS zvol storage",
		Long: `vmyard creates and manages KVM/libvirt virtual machines backed by ZFS zvols.

Run with no arguments to launch the interactive TUI, or use a subcommand for scripting.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTUILoop(cfg)
		},
	}

	root.AddCommand(
		newCreateCmd(),
		newListCmd(),
		newShowCmd(),
		newStartCmd(),
		newStopCmd(),
		newRestartCmd(),
		newDestroyCmd(),
		newImagesCmd(),
		newCloneCmd(),
		newSnapshotCmd(),
		newRestoreCmd(),
		newVersionCmd(),
	)

	return root.Execute()
}

// runTUILoop launches the TUI and re-enters it after any subprocess action
// requested from within the TUI (e.g. create, images pull) completes. Exits
// only when the user quits the TUI normally.
func runTUILoop(cfg *config.Config) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}

	for {
		pending, err := tui.Run(cfg)
		if err != nil {
			return err
		}
		if pending == nil {
			return nil
		}

		sub := exec.Command(exe, pending.Args...)
		sub.Stdin = os.Stdin
		sub.Stdout = os.Stdout
		sub.Stderr = os.Stderr
		if runErr := sub.Run(); runErr != nil {
			fmt.Fprintf(os.Stderr, "\n(subcommand exited with error: %v)\n", runErr)
		}

		// The subprocess may have written to ~/.config/vmyard/config.yaml
		// (e.g. `images scan` adds entries to custom_catalog). Reload so the
		// next TUI cycle sees the fresh catalog + config.
		if fresh, rerr := config.Load(); rerr == nil {
			cfg = fresh
			catalog.SetCustom(cfg.CustomCatalog)
		} else {
			fmt.Fprintf(os.Stderr, "(could not reload config after subcommand: %v)\n", rerr)
		}

		fmt.Print("\nPress enter to return to the TUI (ctrl-c to exit)... ")
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			return nil
		}
	}
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print vmyard version",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Println("vmyard 0.2.0")
		},
	}
}
