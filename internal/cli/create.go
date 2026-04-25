package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/chrisbliss18/vmyard/internal/catalog"
	"github.com/chrisbliss18/vmyard/internal/cloudinit"
	"github.com/chrisbliss18/vmyard/internal/config"
	"github.com/chrisbliss18/vmyard/internal/images"
	"github.com/chrisbliss18/vmyard/internal/libvirtx"
	"github.com/chrisbliss18/vmyard/internal/meta"
	"github.com/chrisbliss18/vmyard/internal/prompt"
	"github.com/chrisbliss18/vmyard/internal/sizeutil"
	"github.com/chrisbliss18/vmyard/internal/ui"
	"github.com/chrisbliss18/vmyard/internal/zfs"
	"github.com/spf13/cobra"
)

var vmNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
var diskSizeRe = regexp.MustCompile(`^[0-9]+[GMTP]$`)

type createFlags struct {
	name          string
	disk          string
	memory        string
	vcpus         int
	bridge        string // deprecated: use network
	network       string
	user          string
	noUser        bool
	imageID       string // catalog id
	imageURL      string // custom URL
	imageFile     string // explicit local file
	osVariant     string // override for virt-install --osinfo
	sshKey        string
	postInstall   string
	upgrade       bool
	noUpgrade     bool
	yes           bool
	noWaitIP      bool
	waitTimeout   time.Duration
	keepOnFailure bool
	noAutoPull    bool
	noStart       bool
	noAutostart   bool
	firmware      string
	graphics      string
	timezone      string
	cpuModel      string
}

func newCreateCmd() *cobra.Command {
	f := &createFlags{}
	cmd := &cobra.Command{
		Use:   "create [name]",
		Short: "Create a new VM",
		Long: `Create a new VM backed by a ZFS zvol.

Any flags left unset will be prompted for interactively. Use --yes to skip
the final confirmation when all required flags are provided.

The VM name can be passed as a positional argument or via --name.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && f.name == "" {
				f.name = args[0]
			}
			return runCreate(f)
		},
	}
	cmd.Flags().StringVar(&f.name, "name", "", "VM hostname/name (default: auto-generated)")
	cmd.Flags().StringVar(&f.disk, "disk", "", "Disk size (e.g. 40G)")
	cmd.Flags().StringVar(&f.memory, "memory", "", "Memory size (e.g. 4G, 512M, 0.5G; bare number = MiB)")
	cmd.Flags().IntVar(&f.vcpus, "vcpus", 0, "vCPU count")
	cmd.Flags().StringVar(&f.network, "network", "",
		"Network attachment: bridge:<name> | network:<libvirt-net> | direct:<iface>[:mode] | none")
	cmd.Flags().StringVar(&f.bridge, "bridge", "", "Deprecated alias for --network bridge:<name>")
	_ = cmd.Flags().MarkDeprecated("bridge", "use --network bridge:<name> instead")
	cmd.Flags().StringVar(&f.user, "user", "", "Default VM user")
	cmd.Flags().BoolVar(&f.noUser, "no-user", false, "Do not create any user (emits `users: []` in cloud-init; post-install script must set up access)")
	cmd.Flags().StringVar(&f.imageID, "image", "", "Catalog image ID (see `vmyard images list`)")
	cmd.Flags().StringVar(&f.imageURL, "url", "", "Custom image URL to pull (skips catalog verification)")
	cmd.Flags().StringVar(&f.imageFile, "image-file", "", "Use an existing image file already in the images directory")
	cmd.Flags().StringVar(&f.osVariant, "os-variant", "", "libosinfo id to pass to virt-install (e.g. ubuntu24.04); inferred from catalog when unset")
	cmd.Flags().StringVar(&f.sshKey, "ssh-key", "", "Path to SSH public key")
	cmd.Flags().StringVar(&f.postInstall, "post-install", "", "Post-install script URL to run via cloud-init")
	cmd.Flags().BoolVar(&f.upgrade, "upgrade", false, "Run apt upgrade on first boot")
	cmd.Flags().BoolVar(&f.noUpgrade, "no-upgrade", false, "Skip apt upgrade on first boot")
	cmd.Flags().BoolVarP(&f.yes, "yes", "y", false, "Skip the final confirmation")
	cmd.Flags().BoolVar(&f.noWaitIP, "no-wait-ip", false, "Return immediately after virt-install instead of waiting for the DHCP lease")
	cmd.Flags().DurationVar(&f.waitTimeout, "wait-timeout", 120*time.Second, "How long to wait for the VM to report its IP")
	cmd.Flags().BoolVar(&f.keepOnFailure, "keep-on-failure", false, "Do not roll back the zvol / seed ISO / domain when a create step fails (for debugging)")
	cmd.Flags().BoolVar(&f.noAutoPull, "no-auto-pull", false, "Error out if a selected catalog image is not already downloaded (default: auto-pull)")
	cmd.Flags().BoolVar(&f.noStart, "no-start", false, "Define the VM but don't start it (run `vmyard start <name>` later)")
	cmd.Flags().BoolVar(&f.noAutostart, "no-autostart", false, "Don't enable autostart on host boot")
	cmd.Flags().StringVar(&f.firmware, "firmware", "", "Firmware: uefi (default, OVMF) | bios (SeaBIOS, legacy) | secure (UEFI + Secure Boot)")
	cmd.Flags().StringVar(&f.graphics, "graphics", "", "Graphics: serial (default, headless) | vnc | spice (both bind 127.0.0.1)")
	cmd.Flags().StringVar(&f.timezone, "timezone", "", "IANA timezone for cloud-init (e.g. America/New_York)")
	cmd.Flags().StringVar(&f.cpuModel, "cpu-model", "", "CPU model: host-passthrough (default) | host-model | max | <named>")
	return cmd
}

func runCreate(f *createFlags) error {
	if err := ensureHostTools(); err != nil {
		return err
	}
	if err := ensureCoreDirs(); err != nil {
		return err
	}

	name, err := resolveName(f.name)
	if err != nil {
		return err
	}

	disk, err := resolveDisk(f.disk)
	if err != nil {
		return err
	}

	memory, err := resolveMemory(f.memory)
	if err != nil {
		return err
	}

	vcpus, err := resolveVCPUs(f.vcpus)
	if err != nil {
		return err
	}

	netSpec, err := resolveNetwork(f)
	if err != nil {
		return err
	}

	createUser, err := resolveCreateUser(f)
	if err != nil {
		return err
	}

	var user, sshKeyPath string
	var pub []byte
	if createUser {
		user, err = resolveUser(f.user)
		if err != nil {
			return err
		}
		sshKeyPath, err = resolveSSHKey(f.sshKey)
		if err != nil {
			return err
		}
		pub, err = os.ReadFile(sshKeyPath)
		if err != nil {
			return fmt.Errorf("read ssh key: %w", err)
		}
	}

	imagePath, imageID, imageSourceURL, osInfo, err := resolveImage(f)
	if err != nil {
		return err
	}
	if f.osVariant != "" {
		osInfo = f.osVariant
	}
	if osInfo == "" {
		osInfo = "detect=on,require=off"
	}

	postInstall, err := resolvePostInstall(f.postInstall, f.yes)
	if err != nil {
		return err
	}

	doUpgrade, err := resolveUpgrade(f.upgrade, f.noUpgrade)
	if err != nil {
		return err
	}

	firmware, err := resolveFirmware(f.firmware, f.yes)
	if err != nil {
		return err
	}

	graphics, err := resolveGraphics(f.graphics, f.yes)
	if err != nil {
		return err
	}

	timezone, err := resolveTimezone(f.timezone, f.yes)
	if err != nil {
		return err
	}

	cpuModel, err := resolveCPUModel(f.cpuModel, f.yes)
	if err != nil {
		return err
	}

	fmt.Println()
	ui.Heading("Summary")
	ui.PrintKV("VM name", name)
	ui.PrintKV("Disk size", disk)
	ui.PrintKV("Memory", fmt.Sprintf("%d MB", memory))
	ui.PrintKV("vCPUs", fmt.Sprintf("%d", vcpus))
	ui.PrintKV("Network", netSpec.Summary())
	if createUser {
		ui.PrintKV("VM user", user)
		ui.PrintKV("SSH key", sshKeyPath)
	} else {
		ui.PrintKV("VM user", "(none — post-install is expected to set up access)")
	}
	ui.PrintKV("Image", imagePath)
	ui.PrintKV("OS variant", osInfo)
	ui.PrintKV("Firmware", firmware)
	ui.PrintKV("Graphics", graphics)
	ui.PrintKV("CPU model", cpuModel)
	if timezone != "" {
		ui.PrintKV("Timezone", timezone)
	}
	ui.PrintKV("Start on create", yn(!f.noStart))
	ui.PrintKV("Autostart on host boot", yn(!f.noAutostart))
	if postInstall != "" {
		ui.PrintKV("Post-install", postInstall)
	}
	ui.PrintKV("First-boot upgrade", yn(doUpgrade))
	if !createUser && postInstall == "" {
		fmt.Println()
		ui.Warn("No user will be created AND no post-install URL is set — the VM will have no login unless its image bakes one in.")
	}
	fmt.Println()

	if !f.yes {
		ok, err := prompt.Confirm("Create this VM now?", true)
		if err != nil {
			return err
		}
		if !ok {
			fmt.Println("Aborted.")
			return nil
		}
	}

	// === Build ===
	zvolDataset := cfg.ZvolParent + "/" + name
	zvolPath := zfs.ZvolPath(zvolDataset)
	seedISO := filepath.Join(cfg.SeedDir, name+"-seed.iso")

	var (
		zvolCreated   bool
		seedWritten   bool
		domainDefined bool
		success       bool
	)
	defer func() {
		if success || f.keepOnFailure {
			return
		}
		if !zvolCreated && !seedWritten && !domainDefined {
			return
		}
		fmt.Println()
		ui.Warn("Rolling back partial create of %s", name)
		if domainDefined {
			_ = libvirtx.Destroy(name)
			if err := libvirtx.Undefine(name); err != nil {
				ui.Warn("  undefine failed: %v", err)
			} else {
				ui.Info("  removed libvirt domain %s", name)
			}
		}
		if seedWritten {
			if err := os.Remove(seedISO); err == nil {
				ui.Info("  removed seed ISO %s", seedISO)
			}
		}
		if zvolCreated {
			if err := zfs.DestroyRecursive(zvolDataset); err != nil {
				ui.Warn("  zvol destroy failed: %v  (manual: sudo zfs destroy %s)", err, zvolDataset)
			} else {
				ui.Info("  destroyed ZVOL %s", zvolDataset)
			}
		}
	}()

	ui.Info("Creating ZVOL %s (%s)", zvolDataset, disk)
	if err := zfs.CreateZvol(zvolDataset, disk); err != nil {
		return err
	}
	zvolCreated = true

	tmpdir, err := os.MkdirTemp("", "vmyard-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpdir)

	ui.Info("Preparing installer image")
	tmpimg := filepath.Join(tmpdir, "installer.img")
	if err := decompressIfNeeded(imagePath, tmpimg); err != nil {
		return err
	}

	srcFormat, err := zfs.DetectFormat(tmpimg)
	if err != nil {
		return err
	}

	ui.Info("Writing installer image into ZVOL (this streams %s → raw zvol)", srcFormat)
	if err := zfs.ConvertImageToZvol(tmpimg, srcFormat, zvolPath); err != nil {
		return err
	}

	ui.Info("Generating cloud-init seed ISO at %s", seedISO)
	if err := cloudinit.BuildSeedISO(cloudinit.Options{
		VMName:         name,
		User:           user,
		SSHPubKey:      string(pub),
		NoUser:         !createUser,
		Timezone:       timezone,
		PostInstallURL: postInstall,
		DoUpgrade:      doUpgrade,
	}, tmpdir, seedISO); err != nil {
		return err
	}
	seedWritten = true

	ui.Info("Defining libvirt domain (osinfo=%s, firmware=%s)", osInfo, firmware)
	if err := runVirtInstall(virtInstallOpts{
		Name:     name,
		Memory:   memory,
		VCPUs:    vcpus,
		Network:  netSpec,
		ZvolPath: zvolPath,
		SeedISO:  seedISO,
		OSInfo:   osInfo,
		Firmware: firmware,
		Graphics: graphics,
		CPUModel: cpuModel,
		Start:    !f.noStart,
	}); err != nil {
		return err
	}
	domainDefined = true

	if !f.noAutostart {
		if err := libvirtx.Autostart(name); err != nil {
			ui.Warn("autostart failed: %v", err)
		}
	}

	info := meta.New()
	info.Image = imageID
	info.SourceURL = imageSourceURL
	info.PostInstallURL = postInstall
	info.User = user
	info.Upgrade = yn(doUpgrade)
	info.Firmware = firmware
	if err := info.Save(name); err != nil {
		ui.Warn("failed to write vmyard metadata: %v", err)
	}

	success = true
	ui.Success("VM %s created.", name)

	ifs, _ := libvirtx.IfList(name)
	if len(ifs) > 0 {
		ui.PrintKV("MAC", ifs[0].MAC)
	}
	ui.PrintKV("ZVOL", zvolPath)
	ui.PrintKV("Seed ISO", seedISO)

	if f.noStart {
		fmt.Println()
		ui.Info("VM defined but not started (use `vmyard start %s` to boot it).", name)
	} else if !f.noWaitIP {
		fmt.Println()
		ui.Info("Waiting up to %s for DHCP lease via qemu-guest-agent...", f.waitTimeout)
		entries, src, err := libvirtx.WaitForIP(name, f.waitTimeout)
		if err != nil {
			ui.Warn("%v (try `vmyard show %s` later)", err, name)
		} else {
			for _, e := range entries {
				ui.PrintKV("IP ("+src+")", fmt.Sprintf("%s  [%s %s]", e.Addr, e.MAC, e.Proto))
			}
		}
	}

	fmt.Println()
	fmt.Println(ui.Dim("Useful commands:"))
	fmt.Printf("  vmyard show %s\n", name)
	fmt.Printf("  vmyard stop %s\n", name)
	fmt.Printf("  virsh console %s\n", name)
	return nil
}

// --- helpers ---

func ensureHostTools() error {
	required := []string{"virsh", "virt-install", "qemu-img", "cloud-localds", "zfs", "sgdisk"}
	for _, t := range required {
		if _, err := exec.LookPath(t); err != nil {
			return fmt.Errorf("required tool not found on PATH: %s", t)
		}
	}
	return nil
}

func ensureCoreDirs() error {
	if _, err := os.Stat(cfg.ImagesDir); err != nil {
		return fmt.Errorf("images dir %s: %w", cfg.ImagesDir, err)
	}
	if err := os.MkdirAll(cfg.SeedDir, 0o755); err != nil {
		return err
	}
	if !zfs.Exists(cfg.ZvolParent) {
		return fmt.Errorf("zvol parent dataset does not exist: %s", cfg.ZvolParent)
	}
	return nil
}

func resolveName(flag string) (string, error) {
	if flag != "" {
		if err := validateName(flag); err != nil {
			return "", err
		}
		if nameTaken(flag) {
			return "", fmt.Errorf("name already in use: %s", flag)
		}
		return flag, nil
	}
	def := autoGenerateName()
	for {
		n, err := prompt.String("VM hostname/name", def)
		if err != nil {
			return "", err
		}
		if err := validateName(n); err != nil {
			fmt.Println(err)
			continue
		}
		if nameTaken(n) {
			fmt.Println("Name conflicts with an existing VM, zvol, or seed ISO.")
			continue
		}
		return n, nil
	}
}

func validateName(n string) error {
	if !vmNameRe.MatchString(n) || len(n) > 63 {
		return fmt.Errorf("invalid name — use letters, digits, dots, underscores, dashes (≤63 chars)")
	}
	return nil
}

func nameTaken(n string) bool {
	if libvirtx.Exists(n) {
		return true
	}
	if zfs.Exists(cfg.ZvolParent + "/" + n) {
		return true
	}
	if _, err := os.Stat(filepath.Join(cfg.SeedDir, n+"-seed.iso")); err == nil {
		return true
	}
	return false
}

func autoGenerateName() string {
	for i := 1; ; i++ {
		n := fmt.Sprintf("ubuntu2404-vm-%02d", i)
		if !nameTaken(n) {
			return n
		}
	}
}

func resolveDisk(flag string) (string, error) {
	if flag == "" {
		for {
			s, err := prompt.String("Disk size", cfg.DefaultDisk)
			if err != nil {
				return "", err
			}
			if diskSizeRe.MatchString(s) {
				return s, nil
			}
			fmt.Println("Invalid disk size. Examples: 20G, 40G, 100G, 1T")
		}
	}
	if !diskSizeRe.MatchString(flag) {
		return "", fmt.Errorf("invalid disk size: %s (use forms like 40G, 1T)", flag)
	}
	return flag, nil
}

func resolveMemory(flag string) (int, error) {
	if flag == "" {
		for {
			s, err := prompt.String("Memory (e.g. 4G, 512M)", fmt.Sprintf("%dM", cfg.DefaultMemoryMB))
			if err != nil {
				return 0, err
			}
			mb, perr := sizeutil.ParseMemoryMB(s)
			if perr != nil {
				fmt.Println(perr)
				continue
			}
			if mb < 512 {
				fmt.Println("memory must be ≥ 512 MiB")
				continue
			}
			return mb, nil
		}
	}
	mb, err := sizeutil.ParseMemoryMB(flag)
	if err != nil {
		return 0, err
	}
	if mb < 512 {
		return 0, fmt.Errorf("memory must be ≥ 512 MiB")
	}
	return mb, nil
}

func resolveVCPUs(flag int) (int, error) {
	if flag == 0 {
		return prompt.Int("vCPU count", cfg.DefaultVCPUs)
	}
	if flag < 1 {
		return 0, fmt.Errorf("vcpus must be ≥ 1")
	}
	return flag, nil
}

func resolveNetwork(f *createFlags) (libvirtx.NetworkSpec, error) {
	if f.network != "" && f.bridge != "" {
		return libvirtx.NetworkSpec{}, fmt.Errorf("--network and --bridge cannot both be set")
	}
	if f.network != "" {
		spec, err := libvirtx.ParseNetworkSpec(f.network)
		if err != nil {
			return spec, err
		}
		if err := validateNetworkSpec(spec); err != nil {
			return spec, err
		}
		return spec, nil
	}
	if f.bridge != "" {
		spec := libvirtx.NetworkSpec{Type: "bridge", Source: f.bridge}
		if err := validateNetworkSpec(spec); err != nil {
			return spec, err
		}
		return spec, nil
	}
	if f.yes {
		// Non-interactive: fall back to the configured default bridge if it exists.
		spec := libvirtx.NetworkSpec{Type: "bridge", Source: cfg.DefaultBridge}
		if err := validateNetworkSpec(spec); err != nil {
			return spec, fmt.Errorf("default bridge %q unavailable and no --network given: %w", cfg.DefaultBridge, err)
		}
		return spec, nil
	}
	return interactiveNetwork()
}

func validateNetworkSpec(spec libvirtx.NetworkSpec) error {
	switch spec.Type {
	case "bridge":
		if err := exec.Command("ip", "link", "show", spec.Source).Run(); err != nil {
			return fmt.Errorf("host bridge %q not found", spec.Source)
		}
	case "network":
		nets, err := libvirtx.ListLibvirtNetworks()
		if err != nil {
			return err
		}
		for _, n := range nets {
			if n.Name == spec.Source {
				if !n.Active {
					return fmt.Errorf("libvirt network %q exists but is not active (virsh net-start %s)", spec.Source, spec.Source)
				}
				return nil
			}
		}
		return fmt.Errorf("libvirt network %q not found", spec.Source)
	case "direct":
		if err := exec.Command("ip", "link", "show", spec.Source).Run(); err != nil {
			return fmt.Errorf("interface %q not found for direct/macvtap", spec.Source)
		}
	case "none":
		// always ok
	default:
		return fmt.Errorf("unknown network type %q", spec.Type)
	}
	return nil
}

type netOption struct {
	label string
	fn    func() (libvirtx.NetworkSpec, error)
}

func interactiveNetwork() (libvirtx.NetworkSpec, error) {
	bridges, _ := libvirtx.ListHostBridges()
	networks, _ := libvirtx.ListLibvirtNetworks()
	interfaces, _ := libvirtx.ListPhysicalInterfaces()

	var opts []netOption
	defaultIdx := 0

	for _, b := range bridges {
		bb := b.Name
		badge := ""
		note := "     VM joins your LAN directly; DHCP from your router. Works for services reachable from anywhere on the network."
		if !b.Up {
			badge = " (DOWN)"
			note = "     Bridge is down — VM will have no link."
		}
		if b.Name == cfg.DefaultBridge && b.Up {
			badge += " [recommended]"
			defaultIdx = len(opts)
		}
		label := fmt.Sprintf("Host bridge: %s%s\n%s", bb, badge, note)
		opts = append(opts, netOption{label, func() (libvirtx.NetworkSpec, error) {
			return libvirtx.NetworkSpec{Type: "bridge", Source: bb}, nil
		}})
	}

	for _, n := range networks {
		if !n.Active {
			continue
		}
		name := n.Name
		var desc string
		switch n.ForwardMode {
		case "nat":
			desc = "NAT'd; VM gets internet out via host, but is NOT reachable from your LAN. Uses libvirt's dnsmasq for DHCP."
		case "bridge":
			desc = "Bridged via host's " + n.Bridge + "; VM on the LAN directly."
		case "route":
			desc = "Routed via host; no NAT. Requires upstream routing to the subnet."
		case "":
			desc = "Isolated; VM reaches host (and other VMs on the same net) only — no internet."
		default:
			desc = "mode=" + n.ForwardMode
		}
		if n.Subnet != "" {
			desc += " Subnet " + n.Subnet + "."
		}
		label := fmt.Sprintf("Libvirt network: %s\n     %s", name, desc)
		opts = append(opts, netOption{label, func() (libvirtx.NetworkSpec, error) {
			return libvirtx.NetworkSpec{Type: "network", Source: name}, nil
		}})
	}

	for _, i := range interfaces {
		if !i.Up {
			continue
		}
		iface := i.Name
		note := "     Slightly faster than a bridge with no host-side bridge device needed. BUT the VM CANNOT talk to the host (Linux macvtap limitation)."
		label := fmt.Sprintf("Direct/macvtap on %s\n%s", iface, note)
		opts = append(opts, netOption{label, func() (libvirtx.NetworkSpec, error) {
			return libvirtx.NetworkSpec{Type: "direct", Source: iface}, nil
		}})
	}

	opts = append(opts, netOption{
		"Create new libvirt NAT network\n     Defines a fresh NAT'd virtual network (dnsmasq + auto-picked /24), enables autostart, attaches the VM. Good for one-off isolated stacks.",
		createNewNATInteractive,
	})

	opts = append(opts, netOption{
		"No network\n     VM has no NIC at all. Useful for fully offline testing.",
		func() (libvirtx.NetworkSpec, error) {
			return libvirtx.NetworkSpec{Type: "none"}, nil
		},
	})

	labels := make([]string, len(opts))
	for i, o := range opts {
		labels[i] = o.label
	}
	idx, _, err := prompt.Choice("Networking:", labels, defaultIdx)
	if err != nil {
		return libvirtx.NetworkSpec{}, err
	}
	return opts[idx].fn()
}

func createNewNATInteractive() (libvirtx.NetworkSpec, error) {
	name, err := prompt.String("New NAT network name", "vmyard-nat")
	if err != nil {
		return libvirtx.NetworkSpec{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return libvirtx.NetworkSpec{}, fmt.Errorf("name is required")
	}
	subnet, err := libvirtx.FindFreeNATSubnet()
	if err != nil {
		return libvirtx.NetworkSpec{}, err
	}
	ui.Info("Will define network %q with subnet %s.0/24 (gateway %s.1, DHCP %s.2-%s.254)",
		name, subnet, subnet, subnet, subnet)
	ok, err := prompt.Confirm("Create and autostart this network?", true)
	if err != nil {
		return libvirtx.NetworkSpec{}, err
	}
	if !ok {
		return libvirtx.NetworkSpec{}, fmt.Errorf("aborted")
	}
	if err := libvirtx.CreateNATNetwork(name, subnet); err != nil {
		return libvirtx.NetworkSpec{}, err
	}
	ui.Success("Created libvirt NAT network %q (%s.0/24)", name, subnet)
	return libvirtx.NetworkSpec{Type: "network", Source: name}, nil
}

func resolveUser(flag string) (string, error) {
	if flag != "" {
		return flag, nil
	}
	return prompt.String("Default VM username", cfg.DefaultUser)
}

// resolveCreateUser decides whether to create a default user. --no-user wins
// outright. Otherwise: if --user is set (non-empty) we create one; if --yes is
// set but --user isn't, we fall back to the config default (no prompt); only
// in a pure-interactive run do we ask.
func resolveCreateUser(f *createFlags) (bool, error) {
	if f.noUser {
		return false, nil
	}
	if f.user != "" {
		return true, nil
	}
	if f.yes {
		return true, nil
	}
	return prompt.Confirm("Create a default VM user?", true)
}

func resolveImage(f *createFlags) (path, id, source, osinfo string, err error) {
	// Priority: --image-file, --url, --image, then interactive.
	if f.imageFile != "" {
		full := f.imageFile
		if !filepath.IsAbs(full) {
			full = filepath.Join(cfg.ImagesDir, full)
		}
		if _, err := os.Stat(full); err != nil {
			return "", "", "", "", fmt.Errorf("image file not found: %s", full)
		}
		return full, "custom:" + filepath.Base(full), "", osinfoForFilename(filepath.Base(full)), nil
	}
	if f.imageURL != "" {
		return "", "", "", "", fmt.Errorf("--url not supported yet for create; use `vmyard images pull --url ...` first, then --image-file")
	}
	if f.imageID != "" {
		e := catalog.Find(f.imageID)
		if e == nil {
			return "", "", "", "", fmt.Errorf("unknown catalog image id: %s", f.imageID)
		}
		full, perr := ensureCatalogPresent(e, f)
		if perr != nil {
			return "", "", "", "", perr
		}
		return full, e.ID, e.ImageURL, e.OSInfo, nil
	}

	// Interactive: choose from catalog + local files.
	opts := buildInteractiveImageOptions()
	if len(opts) == 0 {
		return "", "", "", "", fmt.Errorf("no catalog entries and no images in %s", cfg.ImagesDir)
	}
	labels := make([]string, len(opts))
	for i, o := range opts {
		labels[i] = o.label
	}
	idx, _, err := prompt.Choice("Available installer images:", labels, 0)
	if err != nil {
		return "", "", "", "", err
	}
	chosen := opts[idx]
	if chosen.catalog != nil {
		full, perr := ensureCatalogPresent(chosen.catalog, f)
		if perr != nil {
			return "", "", "", "", perr
		}
		return full, chosen.catalog.ID, chosen.catalog.ImageURL, chosen.catalog.OSInfo, nil
	}
	return chosen.localPath, "local:" + filepath.Base(chosen.localPath), "", osinfoForFilename(filepath.Base(chosen.localPath)), nil
}

type interactiveImageOption struct {
	label     string
	catalog   *catalog.Entry
	localPath string // only set for local-only files
}

func buildInteractiveImageOptions() []interactiveImageOption {
	var opts []interactiveImageOption

	for i := range catalog.All() {
		e := catalog.All()[i]
		local := filepath.Join(cfg.ImagesDir, e.LocalName)
		present := false
		if _, err := os.Stat(local); err == nil {
			present = true
		}
		label := fmt.Sprintf("%s — %s", e.ID, e.Description)
		if !present {
			label += "  (will pull)"
		}
		opts = append(opts, interactiveImageOption{label: label, catalog: &e})
	}

	// Local-only files (not matching any catalog LocalName).
	known := map[string]bool{}
	for _, e := range catalog.All() {
		known[e.LocalName] = true
	}
	entries, err := os.ReadDir(cfg.ImagesDir)
	if err == nil {
		for _, en := range entries {
			if en.IsDir() {
				continue
			}
			n := en.Name()
			if known[n] {
				continue
			}
			switch filepath.Ext(n) {
			case ".img", ".qcow2", ".qcow", ".raw":
			default:
				if !strings.HasSuffix(n, ".img.xz") && !strings.HasSuffix(n, ".qcow2.xz") {
					continue
				}
			}
			path := filepath.Join(cfg.ImagesDir, n)
			opts = append(opts, interactiveImageOption{label: n + "  (local file)", localPath: path})
		}
	}
	return opts
}

// ensureCatalogPresent returns the local path for a catalog entry, pulling it
// first if it's missing. Interactive mode confirms before downloading unless
// --yes was passed; --no-auto-pull disables pulling entirely.
func ensureCatalogPresent(e *catalog.Entry, f *createFlags) (string, error) {
	full := filepath.Join(cfg.ImagesDir, e.LocalName)
	if _, err := os.Stat(full); err == nil {
		return full, nil
	}
	if f.noAutoPull {
		return "", fmt.Errorf("catalog image %s not downloaded; run `vmyard images pull %s` (or drop --no-auto-pull)", e.ID, e.ID)
	}
	if !f.yes {
		ok, err := prompt.Confirm(fmt.Sprintf("%s is not yet downloaded. Pull it now?", e.ID), true)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", fmt.Errorf("aborted: image %s not available", e.ID)
		}
	}
	if err := os.MkdirAll(cfg.ImagesDir, 0o755); err != nil {
		return "", err
	}
	ui.Info("Pulling catalog image %s", e.ID)
	pulled, err := images.PullCatalog(e, cfg.ImagesDir, os.Stdout)
	if err != nil {
		return "", fmt.Errorf("auto-pull of %s failed: %w", e.ID, err)
	}
	ui.Success("pulled %s", e.ID)
	return pulled, nil
}

// osinfoForFilename tries to match a filename against a catalog LocalName
// so that explicit-file selections still get a specific --osinfo value.
// Returns "" when nothing matches (caller falls back to detect=on,require=off).
func osinfoForFilename(name string) string {
	for _, e := range catalog.All() {
		if e.LocalName == name {
			return e.OSInfo
		}
	}
	return ""
}

func resolveSSHKey(flag string) (string, error) {
	if flag != "" {
		p := config.ExpandTilde(flag)
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("ssh key not found: %s", p)
		}
		return p, nil
	}
	detected := ""
	for _, cand := range cfg.SSHKeyCandidates {
		p := config.ExpandTilde(cand)
		if _, err := os.Stat(p); err == nil {
			detected = p
			break
		}
	}
	for {
		s, err := prompt.String("SSH public key file", detected)
		if err != nil {
			return "", err
		}
		if s == "" {
			fmt.Println("SSH public key is required.")
			continue
		}
		s = config.ExpandTilde(s)
		if _, err := os.Stat(s); err != nil {
			fmt.Printf("Not found: %s\n", s)
			continue
		}
		return s, nil
	}
}

func resolvePostInstall(flag string, nonInteractive bool) (string, error) {
	if flag != "" {
		if err := validateURL(flag); err != nil {
			return "", err
		}
		return flag, nil
	}
	if nonInteractive {
		return "", nil
	}
	for {
		s, err := prompt.String("Post-install script URL (empty for none)", "")
		if err != nil {
			return "", err
		}
		if s == "" {
			return "", nil
		}
		if err := validateURL(s); err == nil {
			return s, nil
		}
		fmt.Println("Enter an http:// or https:// URL, or leave empty.")
	}
}

func validateURL(s string) error {
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return nil
	}
	return fmt.Errorf("not an http(s) URL")
}

func resolveFirmware(flag string, yes bool) (string, error) {
	if flag != "" {
		switch flag {
		case "bios", "uefi", "secure":
			return flag, nil
		default:
			return "", fmt.Errorf("--firmware must be bios, uefi, or secure")
		}
	}
	if yes {
		return "uefi", nil
	}
	labels := []string{
		"uefi\n     OVMF firmware (default). Matches what modern cloud images expect. Pick this unless you have a reason not to.",
		"bios\n     SeaBIOS (legacy). Forces i440fx machine type. Use only for guests that don't support UEFI.",
		"secure\n     UEFI + Secure Boot + SMM on a q35 machine. Required for Windows 11 install and any OS that refuses to boot without Secure Boot. Heavier to set up; only enable if your guest demands it.",
	}
	idx, _, err := prompt.Choice("Firmware:", labels, 0)
	if err != nil {
		return "", err
	}
	return []string{"uefi", "bios", "secure"}[idx], nil
}

func resolveGraphics(flag string, yes bool) (string, error) {
	if flag != "" {
		switch flag {
		case "serial", "vnc", "spice":
			return flag, nil
		default:
			return "", fmt.Errorf("--graphics must be serial, vnc, or spice")
		}
	}
	if yes {
		return "serial", nil
	}
	labels := []string{
		"serial\n     Headless: no graphical display, serial console only via `virsh console`. Smallest footprint; right answer for servers.",
		"vnc\n     Exposes a VNC server on 127.0.0.1 (port auto-allocated from 5900). Connect with any VNC client. Useful for installers that hang before the serial console comes up, or for desktop guests. Tunnel via SSH — do not expose to the LAN.",
		"spice\n     SPICE server on 127.0.0.1. Richer than VNC (audio, clipboard, USB redirect). Use when you need those; stick with VNC otherwise.",
	}
	idx, _, err := prompt.Choice("Graphics:", labels, 0)
	if err != nil {
		return "", err
	}
	return []string{"serial", "vnc", "spice"}[idx], nil
}

func resolveTimezone(flag string, yes bool) (string, error) {
	if flag != "" {
		return strings.TrimSpace(flag), nil
	}
	def := cfg.DefaultTimezone
	if def == "" {
		def = "UTC"
	}
	if yes {
		return def, nil
	}
	s, err := prompt.String("Timezone (IANA; e.g. America/New_York, Europe/London, UTC)", def)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(s), nil
}

func resolveCPUModel(flag string, yes bool) (string, error) {
	if flag != "" {
		return flag, nil
	}
	if yes {
		return "host-passthrough", nil
	}
	labels := []string{
		"host-passthrough\n     Exposes the exact host CPU to the guest. Best performance and feature access; required for some nested-virt workloads. VM is NOT live-migratable to a host with a different CPU.",
		"host-model\n     Libvirt picks the closest named CPU model matching the host. Live-migratable to hosts in the same family. Slightly fewer features than passthrough.",
		"max\n     Exposes every feature QEMU supports. Similar to host-passthrough in behavior, slower to initialize. Rarely the right pick.",
		"qemu64\n     Generic, portable CPU. Safe for live-migration between very different hosts; costs some performance. Use when migration matters more than perf.",
	}
	idx, _, err := prompt.Choice("CPU model:", labels, 0)
	if err != nil {
		return "", err
	}
	return []string{"host-passthrough", "host-model", "max", "qemu64"}[idx], nil
}

func resolveUpgrade(yes, no bool) (bool, error) {
	switch {
	case yes && no:
		return false, fmt.Errorf("--upgrade and --no-upgrade are mutually exclusive")
	case yes:
		return true, nil
	case no:
		return false, nil
	}
	return prompt.Confirm("Run apt package upgrade on first boot?", true)
}

func decompressIfNeeded(src, dst string) error {
	if strings.HasSuffix(src, ".xz") {
		out, err := os.Create(dst)
		if err != nil {
			return err
		}
		defer out.Close()
		cmd := exec.Command("xz", "-dc", src)
		cmd.Stdout = out
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
	return copyFile(src, dst)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return nil
}

type virtInstallOpts struct {
	Name     string
	Memory   int
	VCPUs    int
	Network  libvirtx.NetworkSpec
	ZvolPath string
	SeedISO  string
	OSInfo   string
	Firmware string // "bios" | "uefi" | "secure"
	Graphics string // "serial" | "vnc" | "spice"
	CPUModel string // "host-passthrough" | "host-model" | "max" | <named model>
	Start    bool   // when false, --noreboot is added so the domain is only defined
}

func runVirtInstall(opts virtInstallOpts) error {
	args := []string{
		"--name", opts.Name,
		"--memory", fmt.Sprintf("%d", opts.Memory),
		"--vcpus", fmt.Sprintf("%d", opts.VCPUs),
		"--osinfo", opts.OSInfo,
		"--disk", fmt.Sprintf("path=%s,format=raw,bus=virtio,discard=unmap", opts.ZvolPath),
		"--disk", fmt.Sprintf("path=%s,device=cdrom", opts.SeedISO),
		"--network", opts.Network.VirtInstallArg(),
		"--console", "pty,target_type=serial",
		"--virt-type", "kvm",
		"--import",
		"--noautoconsole",
	}
	switch opts.Graphics {
	case "vnc":
		args = append(args, "--graphics", "vnc,listen=127.0.0.1")
	case "spice":
		args = append(args, "--graphics", "spice,listen=127.0.0.1")
	default: // "serial" or empty
		args = append(args, "--graphics", "none")
	}
	if opts.CPUModel != "" {
		args = append(args, "--cpu", opts.CPUModel)
	}
	switch opts.Firmware {
	case "bios":
		// Pin i440fx for SeaBIOS. virt-install picks q35 from libosinfo for
		// modern guests, but SeaBIOS doesn't traverse q35's pcie-root-ports
		// when searching for a boot device — virtio-blk attached behind one
		// is invisible and the guest hangs at "no bootable device".
		args = append(args, "--machine", "pc")
	case "uefi":
		// Pin SB=disabled so libvirt picks OVMF_CODE_4M.fd, not the
		// MS-keys-enrolled OVMF_CODE_4M.ms.fd which the firmware
		// autoselector prefers by descriptor priority. The .ms variant
		// rejects unsigned/unverifiable binaries on a fresh varstore and
		// drops to UiApp instead of booting the cloud image's shim/grub.
		args = append(args, "--boot", "uefi,firmware.feature0.name=secure-boot,firmware.feature0.enabled=no")
	case "secure":
		args = append(args,
			"--boot", "uefi,firmware.feature0.name=secure-boot,firmware.feature0.enabled=yes",
			"--features", "smm.state=on",
			"--machine", "q35",
		)
	}
	if !opts.Start {
		args = append(args, "--noreboot")
	}

	cmd := exec.Command("virt-install", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func yn(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
