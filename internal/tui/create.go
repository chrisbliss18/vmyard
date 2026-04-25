package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/chrisbliss18/vmyard/internal/catalog"
	"github.com/chrisbliss18/vmyard/internal/config"
	"github.com/chrisbliss18/vmyard/internal/images"
	"github.com/chrisbliss18/vmyard/internal/libvirtx"
	"github.com/chrisbliss18/vmyard/internal/sizeutil"
)

var (
	vmNameRe   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	diskSizeRe = regexp.MustCompile(`^[0-9]+[GMTP]$`)
	urlRe      = regexp.MustCompile(`^https?://`)
)

type CreateScreen struct {
	cfg  *config.Config
	form *huh.Form

	name        string
	image       string // "catalog:<id>" | "file:<name>"
	disk        string
	memory      string
	vcpus       string
	network     string // spec string: bridge:br0, network:default, direct:eth0, none
	firmware    string // "bios" | "uefi" | "secure"
	graphics    string // "serial" | "vnc" | "spice"
	timezone    string
	cpuModel    string
	start       bool
	autostart   bool
	createUser  bool
	user        string
	sshKey      string
	postInstall string
	upgrade     bool

	noImages      bool // true when no images are locally available
	width, height int
	submitted     bool
}

func NewCreateScreen(cfg *config.Config) *CreateScreen {
	return &CreateScreen{cfg: cfg}
}

func (c *CreateScreen) Init() tea.Cmd {
	c.reset()
	if c.form == nil {
		return nil
	}
	return c.form.Init()
}

func (c *CreateScreen) reset() {
	c.name = ""
	c.disk = c.cfg.DefaultDisk
	c.memory = fmt.Sprintf("%dM", c.cfg.DefaultMemoryMB)
	c.vcpus = strconv.Itoa(c.cfg.DefaultVCPUs)
	c.firmware = "uefi"
	c.graphics = "serial"
	c.timezone = c.cfg.DefaultTimezone
	if c.timezone == "" {
		c.timezone = "UTC"
	}
	c.cpuModel = "host-passthrough"
	c.start = true
	c.autostart = true
	c.createUser = true
	c.user = c.cfg.DefaultUser
	c.sshKey = detectSSHKey(c.cfg)
	c.postInstall = ""
	c.upgrade = true
	c.submitted = false

	c.image = ""
	imageOpts := availableImageOptions(c.cfg)
	if len(imageOpts) == 0 {
		c.noImages = true
		c.form = nil
		return
	}
	c.noImages = false
	c.image = imageOpts[0].Value

	netOpts, netDescs := availableNetworkOptions(c.cfg)
	if len(netOpts) > 0 {
		c.network = netOpts[0].Value
	}

	c.form = huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title("VM name").
				Description("Leave empty to auto-generate (ubuntu2404-vm-NN)").
				Value(&c.name).
				Validate(validateOptionalName),

			huh.NewSelect[string]().
				Title("Image").
				Description("Pulled images from the catalog plus any local-only files").
				Options(imageOpts...).
				Value(&c.image),

			huh.NewInput().
				Title("Disk size").
				Value(&c.disk).
				Validate(validateDiskSize),

			huh.NewInput().
				Title("Memory").
				Description("e.g. 4G, 512M, 0.5G; bare number = MiB").
				Value(&c.memory).
				Validate(validateMemory),

			huh.NewInput().
				Title("vCPU count").
				Value(&c.vcpus).
				Validate(validatePositiveIntMin(1)),

			huh.NewSelect[string]().
				Title("Network").
				Options(netOpts...).
				DescriptionFunc(func() string {
					if d, ok := netDescs[c.network]; ok {
						return d
					}
					return "Select a network attachment for the VM."
				}, &c.network).
				Value(&c.network),

			huh.NewSelect[string]().
				Title("Firmware").
				Options(
					huh.NewOption("uefi  (OVMF, default)", "uefi"),
					huh.NewOption("bios  (SeaBIOS, legacy)", "bios"),
					huh.NewOption("secure  (UEFI + Secure Boot)", "secure"),
				).
				DescriptionFunc(func() string {
					switch c.firmware {
					case "bios":
						return "SeaBIOS on i440fx. Use only for guests that don't support UEFI; modern cloud images prefer UEFI."
					case "secure":
						return "UEFI + Secure Boot + SMM on q35. Required for Windows 11 and any OS that won't boot without Secure Boot. Pick only when the guest demands it."
					default:
						return "OVMF firmware. Matches what modern cloud images expect. Safe default."
					}
				}, &c.firmware).
				Value(&c.firmware),

			huh.NewSelect[string]().
				Title("Graphics").
				Options(
					huh.NewOption("serial  (headless)", "serial"),
					huh.NewOption("vnc", "vnc"),
					huh.NewOption("spice", "spice"),
				).
				DescriptionFunc(func() string {
					switch c.graphics {
					case "vnc":
						return "VNC server on 127.0.0.1 (port auto-allocated). Connect with a VNC client. Useful when an installer hangs before serial is usable, or for desktop guests. Tunnel via SSH — don't expose to the LAN."
					case "spice":
						return "SPICE server on 127.0.0.1. Richer than VNC: audio, clipboard, USB redirect. Use when you need those; VNC is lighter."
					default:
						return "Headless: no graphical display, serial console via `virsh console`. Smallest footprint; right answer for servers."
					}
				}, &c.graphics).
				Value(&c.graphics),

			huh.NewSelect[string]().
				Title("CPU model").
				Options(
					huh.NewOption("host-passthrough  (default)", "host-passthrough"),
					huh.NewOption("host-model", "host-model"),
					huh.NewOption("max", "max"),
					huh.NewOption("qemu64  (portable)", "qemu64"),
				).
				DescriptionFunc(func() string {
					switch c.cpuModel {
					case "host-model":
						return "Libvirt picks the closest named CPU matching the host. Live-migratable to hosts in the same family. Slightly fewer features than passthrough."
					case "max":
						return "Every feature QEMU supports. Similar to host-passthrough in practice, slower init. Rarely the right pick."
					case "qemu64":
						return "Generic portable CPU. Safe for migration to very different hosts; costs performance."
					default:
						return "Exposes the exact host CPU. Best performance; required for some nested-virt workloads. NOT live-migratable to different-CPU hosts."
					}
				}, &c.cpuModel).
				Value(&c.cpuModel),

			huh.NewConfirm().
				Title("Create a default VM user?").
				Description("Disable this when a post-install script will set up accounts").
				Value(&c.createUser),
		),

		huh.NewGroup(
			huh.NewInput().
				Title("VM user").
				Value(&c.user).
				Validate(validateNonEmpty),

			huh.NewInput().
				Title("SSH public key path").
				Value(&c.sshKey).
				Validate(validateSSHKey),
		).WithHideFunc(func() bool { return !c.createUser }),

		huh.NewGroup(
			huh.NewInput().
				Title("Timezone").
				Description("IANA zone, e.g. America/New_York, Europe/London, UTC. Applied via cloud-init on first boot. Leave empty to keep the image's default.").
				Value(&c.timezone),

			huh.NewInput().
				Title("Post-install script URL").
				Description("Leave empty for none; http:// or https://").
				Value(&c.postInstall).
				Validate(validateOptionalURL),

			huh.NewConfirm().
				Title("Run apt upgrade on first boot?").
				Value(&c.upgrade),

			huh.NewConfirm().
				Title("Start the VM after defining it?").
				Description("Off = define only (shut off); use `vmyard start <name>` later. Useful for batch builds or pre-staging VMs.").
				Value(&c.start),

			huh.NewConfirm().
				Title("Enable autostart on host boot?").
				Description("On = `virsh autostart` so the VM comes up with the hypervisor. Turn off for test fixtures you don't want running on every reboot.").
				Value(&c.autostart),
		),
	).WithShowHelp(true).WithShowErrors(true)
}

func (c *CreateScreen) Update(msg tea.Msg) (*CreateScreen, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		c.width = m.Width
		c.height = m.Height
		if c.form != nil {
			c.form = c.form.WithWidth(m.Width).WithHeight(max(m.Height-4, 12))
		}
		return c, nil

	case tea.KeyMsg:
		// Intercept ESC as "back to dashboard" (before form can abort).
		if m.Type == tea.KeyEsc {
			return c, switchTo(screenDashboard)
		}
		// When no images available, any key returns to dashboard.
		if c.noImages {
			if m.String() == "i" {
				return c, switchTo(screenImages)
			}
			if m.String() == "q" || m.Type == tea.KeyCtrlC {
				return c, tea.Quit
			}
			return c, nil
		}
	}

	if c.noImages {
		return c, nil
	}
	if c.form == nil {
		c.reset()
	}

	form, cmd := c.form.Update(msg)
	if f, ok := form.(*huh.Form); ok {
		c.form = f
	}

	switch c.form.State {
	case huh.StateCompleted:
		if c.submitted {
			return c, nil
		}
		c.submitted = true
		return c, runPending(c.buildArgs())
	case huh.StateAborted:
		return c, switchTo(screenDashboard)
	}
	return c, cmd
}

func (c *CreateScreen) View() string {
	header := titleStyle.Render("vmyard") + dimStyle.Render("  •  create VM")
	hints := dimStyle.Render("tab/shift-tab: move  enter: next  esc: cancel  (to create a new libvirt NAT network, quit and run `vmyard create`)")
	if c.noImages {
		msg := modalStyle.Render(
			"No installer images are available locally.\n\n" +
				"Go to the images screen and pull one from the catalog first.\n\n" +
				dimStyle.Render("i: images screen   esc: back to dashboard"))
		return header + "\n\n" + msg
	}
	if c.form == nil {
		return header + "\n\n(initializing...)\n\n" + hints
	}
	return header + "\n\n" + c.form.View() + "\n" + hints
}

func (c *CreateScreen) buildArgs() []string {
	args := []string{"create", "--yes"}
	if c.name != "" {
		args = append(args, "--name", c.name)
	}
	switch {
	case strings.HasPrefix(c.image, "catalog:"):
		args = append(args, "--image", strings.TrimPrefix(c.image, "catalog:"))
	case strings.HasPrefix(c.image, "file:"):
		args = append(args, "--image-file", strings.TrimPrefix(c.image, "file:"))
	}
	args = append(args, "--disk", c.disk)
	args = append(args, "--memory", c.memory)
	args = append(args, "--vcpus", c.vcpus)
	args = append(args, "--network", c.network)
	if c.createUser {
		args = append(args, "--user", c.user)
		args = append(args, "--ssh-key", c.sshKey)
	} else {
		args = append(args, "--no-user")
	}
	if strings.TrimSpace(c.postInstall) != "" {
		args = append(args, "--post-install", strings.TrimSpace(c.postInstall))
	}
	if c.upgrade {
		args = append(args, "--upgrade")
	} else {
		args = append(args, "--no-upgrade")
	}
	args = append(args, "--firmware", c.firmware)
	args = append(args, "--graphics", c.graphics)
	args = append(args, "--cpu-model", c.cpuModel)
	if tz := strings.TrimSpace(c.timezone); tz != "" {
		args = append(args, "--timezone", tz)
	}
	if !c.start {
		args = append(args, "--no-start")
	}
	if !c.autostart {
		args = append(args, "--no-autostart")
	}
	return args
}

// --- helpers ---

// availableNetworkOptions returns huh Select options (value = spec string)
// and a parallel map of per-value descriptions shown below the select.
// Only runtime-available attachments are listed; "create new NAT network"
// is CLI-only because it needs extra prompts.
func availableNetworkOptions(cfg *config.Config) ([]huh.Option[string], map[string]string) {
	descs := map[string]string{}
	var opts []huh.Option[string]

	bridges, _ := libvirtx.ListHostBridges()
	for _, b := range bridges {
		if !b.Up {
			continue
		}
		value := "bridge:" + b.Name
		label := "Host bridge: " + b.Name
		desc := "VM joins your LAN directly; DHCP from your router. Reachable from anywhere on the LAN."
		if b.Name == cfg.DefaultBridge {
			label += "  (recommended)"
		}
		opts = append(opts, huh.NewOption(label, value))
		descs[value] = desc
	}

	nets, _ := libvirtx.ListLibvirtNetworks()
	for _, n := range nets {
		if !n.Active {
			continue
		}
		value := "network:" + n.Name
		label := "Libvirt network: " + n.Name
		var desc string
		switch n.ForwardMode {
		case "nat":
			desc = "NAT'd; VM reaches internet via host, but is NOT reachable from your LAN. DHCP comes from libvirt's dnsmasq."
		case "bridge":
			desc = "Bridged via host's " + n.Bridge + "; VM on the LAN directly."
		case "route":
			desc = "Routed via host; no NAT. Upstream must route the subnet."
		case "":
			desc = "Isolated network; VM reaches host and other VMs on the same net only — no internet."
		default:
			desc = "Libvirt network mode=" + n.ForwardMode + "."
		}
		if n.Subnet != "" {
			desc += " Subnet " + n.Subnet + "."
		}
		opts = append(opts, huh.NewOption(label, value))
		descs[value] = desc
	}

	ifs, _ := libvirtx.ListPhysicalInterfaces()
	for _, i := range ifs {
		if !i.Up {
			continue
		}
		value := "direct:" + i.Name
		opts = append(opts, huh.NewOption("Direct/macvtap: "+i.Name, value))
		descs[value] = "Slightly faster than a bridge, no bridge device needed. But the VM CANNOT talk to the host (Linux macvtap limitation). Fine when host↔VM is not required."
	}

	opts = append(opts, huh.NewOption("No network", "none"))
	descs["none"] = "VM has no NIC at all. Useful for fully offline test instances."

	return opts, descs
}

func availableImageOptions(cfg *config.Config) []huh.Option[string] {
	var opts []huh.Option[string]

	// Every catalog entry is selectable. If it isn't pulled yet, the CLI
	// create flow auto-pulls before proceeding, so we just mark it.
	for _, e := range catalog.All() {
		local := filepath.Join(cfg.ImagesDir, e.LocalName)
		present := false
		if _, err := os.Stat(local); err == nil {
			present = true
		}
		label := fmt.Sprintf("%s — %s", e.ID, e.Description)
		if !present {
			label += "  (will pull)"
		}
		opts = append(opts, huh.NewOption(label, "catalog:"+e.ID))
	}

	known := map[string]bool{}
	for _, e := range catalog.All() {
		known[e.LocalName] = true
	}
	if locals, err := images.ListLocal(cfg.ImagesDir); err == nil {
		for _, l := range locals {
			base := filepath.Base(l.Path)
			if known[base] {
				continue
			}
			opts = append(opts, huh.NewOption(base+"  (local file)", "file:"+base))
		}
	}
	return opts
}

func detectSSHKey(cfg *config.Config) string {
	for _, p := range cfg.SSHKeyCandidates {
		expanded := config.ExpandTilde(p)
		if _, err := os.Stat(expanded); err == nil {
			return expanded
		}
	}
	return ""
}

func validateOptionalName(s string) error {
	if s == "" {
		return nil
	}
	if !vmNameRe.MatchString(s) || len(s) > 63 {
		return fmt.Errorf("letters, digits, dots, underscores, dashes only (≤63 chars)")
	}
	return nil
}

func validateDiskSize(s string) error {
	if !diskSizeRe.MatchString(s) {
		return fmt.Errorf("use forms like 40G, 100G, 1T")
	}
	return nil
}

func validateMemory(s string) error {
	mb, err := sizeutil.ParseMemoryMB(s)
	if err != nil {
		return err
	}
	if mb < 512 {
		return fmt.Errorf("must be ≥ 512 MiB")
	}
	return nil
}

func validatePositiveIntMin(min int) func(string) error {
	return func(s string) error {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			return fmt.Errorf("must be an integer")
		}
		if n < min {
			return fmt.Errorf("must be ≥ %d", min)
		}
		return nil
	}
}

func validateNonEmpty(s string) error {
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("required")
	}
	return nil
}

func validateSSHKey(s string) error {
	if s == "" {
		return fmt.Errorf("ssh public key path is required")
	}
	p := config.ExpandTilde(s)
	if _, err := os.Stat(p); err != nil {
		return fmt.Errorf("file not found: %s", p)
	}
	return nil
}

func validateOptionalURL(s string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if !urlRe.MatchString(s) {
		return fmt.Errorf("must be http:// or https:// (or empty)")
	}
	return nil
}
