package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/chrisbliss18/vmyard/internal/cloudinit"
	"github.com/chrisbliss18/vmyard/internal/libvirtx"
	"github.com/chrisbliss18/vmyard/internal/meta"
	"github.com/chrisbliss18/vmyard/internal/prompt"
	"github.com/chrisbliss18/vmyard/internal/ui"
	"github.com/chrisbliss18/vmyard/internal/zfs"
	"github.com/spf13/cobra"
)

type cloneFlags struct {
	linked bool
	full   bool
	user   string
	sshKey string
	yes    bool
	start  bool
}

func newCloneCmd() *cobra.Command {
	f := &cloneFlags{}
	cmd := &cobra.Command{
		Use:   "clone <src> <dst>",
		Short: "Clone a VM (ZFS-backed)",
		Long: `Clone a VM by snapshotting its zvol and creating a new libvirt domain.

  --linked   near-instant, uses zfs clone (new VM depends on src snapshot).
  --full     independent, uses zfs send|recv (copies all blocks).

The source VM must be shut off.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runClone(args[0], args[1], f)
		},
	}
	cmd.Flags().BoolVar(&f.linked, "linked", false, "Linked clone via `zfs clone` (default)")
	cmd.Flags().BoolVar(&f.full, "full", false, "Full clone via `zfs send | zfs receive`")
	cmd.Flags().StringVar(&f.user, "user", "", "Override default VM user for the new cloud-init seed")
	cmd.Flags().StringVar(&f.sshKey, "ssh-key", "", "Override SSH public key path for the new cloud-init seed")
	cmd.Flags().BoolVarP(&f.yes, "yes", "y", false, "Skip confirmations (auto-stop source if running)")
	cmd.Flags().BoolVar(&f.start, "start", false, "Start the clone after defining it")
	return cmd
}

func runClone(src, dst string, f *cloneFlags) error {
	if err := ensureHostTools(); err != nil {
		return err
	}
	if err := ensureCoreDirs(); err != nil {
		return err
	}
	if f.linked && f.full {
		return fmt.Errorf("--linked and --full are mutually exclusive")
	}
	useLinked := !f.full // linked is the default
	_ = useLinked        // variable kept for clarity

	if !libvirtx.Exists(src) {
		return fmt.Errorf("no such source VM: %s", src)
	}
	if err := validateName(dst); err != nil {
		return err
	}
	if nameTaken(dst) {
		return fmt.Errorf("destination name already in use: %s", dst)
	}

	srcState, _ := libvirtx.State(src)
	if srcState == libvirtx.StateRunning {
		if !f.yes {
			ok, err := prompt.Confirm(fmt.Sprintf("%s is running. Force-stop for a clean clone?", src), false)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("source must be stopped; aborted")
			}
		}
		ui.Info("Stopping %s (force)", src)
		_ = libvirtx.Destroy(src)
	}

	srcDataset := cfg.ZvolParent + "/" + src
	dstDataset := cfg.ZvolParent + "/" + dst
	if !zfs.Exists(srcDataset) {
		return fmt.Errorf("source zvol dataset missing: %s", srcDataset)
	}

	snapName := "clone-" + time.Now().UTC().Format("20060102-150405")
	ui.Info("Snapshotting source: %s@%s", srcDataset, snapName)
	if err := zfs.Snapshot(srcDataset, snapName); err != nil {
		return err
	}
	srcSnapshot := srcDataset + "@" + snapName

	if f.full {
		ui.Info("Full clone (zfs send|recv) %s -> %s", srcSnapshot, dstDataset)
		if err := zfs.SendRecv(srcSnapshot, dstDataset); err != nil {
			return err
		}
	} else {
		ui.Info("Linked clone (zfs clone) %s -> %s", srcSnapshot, dstDataset)
		if err := zfs.Clone(srcSnapshot, dstDataset); err != nil {
			return err
		}
	}

	// Resolve user/ssh-key for regenerated seed ISO using source metadata when available.
	info, _ := meta.Load(src)
	user := f.user
	if user == "" && info != nil {
		user = info.User
	}
	if user == "" {
		user = cfg.DefaultUser
	}
	doUpgrade := false
	if info != nil && info.Upgrade == "yes" {
		doUpgrade = true
	}

	sshKeyPath, err := resolveSSHKey(f.sshKey)
	if err != nil {
		return err
	}
	pub, err := os.ReadFile(sshKeyPath)
	if err != nil {
		return err
	}

	newSeedISO := filepath.Join(cfg.SeedDir, dst+"-seed.iso")
	oldSeedISO := filepath.Join(cfg.SeedDir, src+"-seed.iso")

	tmpdir, err := os.MkdirTemp("", "vmyard-clone-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpdir)

	ui.Info("Generating cloud-init seed ISO for %s", dst)
	if err := cloudinit.BuildSeedISO(cloudinit.Options{
		VMName:         dst,
		User:           user,
		SSHPubKey:      string(pub),
		PostInstallURL: "", // don't re-run post-install on clones
		DoUpgrade:      doUpgrade,
	}, tmpdir, newSeedISO); err != nil {
		return err
	}

	// Rewrite source XML for the new domain.
	srcXML, err := libvirtx.DumpXMLInactive(src)
	if err != nil {
		return fmt.Errorf("dumpxml src: %w", err)
	}

	newXML := libvirtx.RewriteDomainXML(srcXML, libvirtx.CloneRewrite{
		NewName:     dst,
		NewMAC:      libvirtx.GenerateMAC(),
		OldZvolPath: zfs.ZvolPath(srcDataset),
		NewZvolPath: zfs.ZvolPath(dstDataset),
		OldSeedPath: oldSeedISO,
		NewSeedPath: newSeedISO,
	})

	ui.Info("Defining libvirt domain %s", dst)
	if err := libvirtx.Define(newXML); err != nil {
		return err
	}

	if err := libvirtx.Autostart(dst); err != nil {
		ui.Warn("autostart failed: %v", err)
	}

	dstInfo := meta.New()
	if info != nil {
		dstInfo.Image = info.Image
		dstInfo.SourceURL = info.SourceURL
		dstInfo.User = user
		dstInfo.Upgrade = info.Upgrade
	} else {
		dstInfo.User = user
	}
	dstInfo.CloneOf = src
	if err := dstInfo.Save(dst); err != nil {
		ui.Warn("failed to write vmyard metadata: %v", err)
	}

	ui.Success("cloned %s -> %s (%s)", src, dst, cloneTypeLabel(f.full))

	if f.start {
		if err := libvirtx.Start(dst); err != nil {
			ui.Warn("start failed: %v", err)
		} else {
			ui.Success("started %s", dst)
		}
	}

	fmt.Println()
	fmt.Println(ui.Dim("Notes:"))
	if !f.full {
		fmt.Printf("  - Linked clone depends on snapshot %s; destroying the source will fail until this clone is destroyed or promoted.\n", srcSnapshot)
	}
	fmt.Printf("  - A new MAC was assigned; the guest will get a fresh DHCP lease on first boot.\n")
	fmt.Printf("  - cloud-init will re-run on first boot (new instance-id) to reset the hostname to %s.\n", dst)
	fmt.Printf("  - /etc/machine-id is inherited from the source. If your DHCP server fingerprints by\n")
	fmt.Printf("    machine-id, run `truncate -s0 /etc/machine-id && systemd-machine-id-setup` in the clone.\n")
	return nil
}

func cloneTypeLabel(full bool) string {
	if full {
		return "full"
	}
	return "linked"
}
