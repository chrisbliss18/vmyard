package libvirtx

import (
	"bufio"
	"encoding/xml"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// HostBridge is a Linux bridge interface on the host.
type HostBridge struct {
	Name string
	Up   bool
	MTU  string
}

// PhysicalInterface is a physical ethernet/wifi interface suitable for
// macvtap or adding to a new bridge. Excludes bridges, vnet*, virbr*,
// docker*, veth*, tap*, tun*, loopback.
type PhysicalInterface struct {
	Name string
	Up   bool
}

// LibvirtNetwork is a virtual network managed by libvirt.
type LibvirtNetwork struct {
	Name        string
	Active      bool
	Autostart   bool
	ForwardMode string // "nat", "bridge", "route", "" (isolated)
	Bridge      string // underlying bridge device, when present
	Subnet      string // e.g. "192.168.122.0/24" when DHCP is defined
}

// dockerBridgeRe matches bridges created by Docker for user-defined networks.
var dockerBridgeRe = regexp.MustCompile(`^br-[0-9a-f]{12}$`)

// ListHostBridges returns bridge-type network interfaces on the host. Bridges
// owned by other subsystems (Docker, libvirt's virbr*) are filtered out —
// they are almost never the right attachment for a VM, and libvirt's own
// bridges already show up via ListLibvirtNetworks.
func ListHostBridges() ([]HostBridge, error) {
	out, err := exec.Command("ip", "-o", "link", "show", "type", "bridge").Output()
	if err != nil {
		return nil, err
	}
	var bridges []HostBridge
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		name, up, mtu := parseIPLine(line)
		if name == "" || isManagedBridge(name) {
			continue
		}
		bridges = append(bridges, HostBridge{Name: name, Up: up, MTU: mtu})
	}
	return bridges, nil
}

// isManagedBridge reports whether a bridge name belongs to Docker or libvirt
// and should therefore be hidden from the "host bridges" list.
func isManagedBridge(name string) bool {
	switch {
	case name == "docker0":
		return true
	case dockerBridgeRe.MatchString(name):
		return true
	case strings.HasPrefix(name, "virbr"):
		return true
	}
	return false
}

// ListPhysicalInterfaces returns interfaces that appear to be physical NICs
// (loopback, bridges, docker, veth, vnet, virbr, tap, tun are filtered out).
func ListPhysicalInterfaces() ([]PhysicalInterface, error) {
	out, err := exec.Command("ip", "-o", "link", "show").Output()
	if err != nil {
		return nil, err
	}
	var ifs []PhysicalInterface
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		if !strings.Contains(line, "link/ether") {
			continue
		}
		name, up, _ := parseIPLine(line)
		if name == "" || name == "lo" {
			continue
		}
		if hasAnyPrefix(name, "br", "vnet", "virbr", "docker", "veth", "tap", "tun") {
			continue
		}
		ifs = append(ifs, PhysicalInterface{Name: name, Up: up})
	}
	return ifs, nil
}

func hasAnyPrefix(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// parseIPLine extracts name, up state, and MTU from a single `ip -o link show`
// line. Example:
//
//	7: br0: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 9000 qdisc noqueue state UP ...
func parseIPLine(line string) (name string, up bool, mtu string) {
	colon := strings.Index(line, ":")
	if colon < 0 {
		return
	}
	rest := strings.TrimSpace(line[colon+1:])
	colon2 := strings.Index(rest, ":")
	if colon2 < 0 {
		return
	}
	name = strings.TrimSpace(rest[:colon2])
	// Strip @parent if present (e.g. "eth0@if12").
	if at := strings.Index(name, "@"); at >= 0 {
		name = name[:at]
	}
	up = strings.Contains(line, " state UP ") || strings.Contains(line, "state UP")
	if i := strings.Index(line, " mtu "); i >= 0 {
		remainder := line[i+5:]
		if j := strings.Index(remainder, " "); j > 0 {
			mtu = remainder[:j]
		}
	}
	return
}

// ListLibvirtNetworks returns defined libvirt virtual networks, active or not.
func ListLibvirtNetworks() ([]LibvirtNetwork, error) {
	out, err := exec.Command("virsh", "net-list", "--all", "--name").Output()
	if err != nil {
		return nil, err
	}
	var nets []LibvirtNetwork
	for _, name := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		info := fetchLibvirtNetworkInfo(name)
		info.Name = name
		nets = append(nets, info)
	}
	return nets, nil
}

func fetchLibvirtNetworkInfo(name string) LibvirtNetwork {
	var info LibvirtNetwork
	if out, err := exec.Command("virsh", "net-info", name).Output(); err == nil {
		s := bufio.NewScanner(strings.NewReader(string(out)))
		for s.Scan() {
			line := s.Text()
			switch {
			case strings.HasPrefix(line, "Active:"):
				info.Active = strings.Contains(strings.ToLower(line), "yes")
			case strings.HasPrefix(line, "Autostart:"):
				info.Autostart = strings.Contains(strings.ToLower(line), "yes")
			case strings.HasPrefix(line, "Bridge:"):
				info.Bridge = strings.TrimSpace(strings.TrimPrefix(line, "Bridge:"))
			}
		}
	}
	if xmlOut, err := exec.Command("virsh", "net-dumpxml", name).Output(); err == nil {
		var parsed struct {
			Forward struct {
				Mode string `xml:"mode,attr"`
			} `xml:"forward"`
			IP []struct {
				Address string `xml:"address,attr"`
				Netmask string `xml:"netmask,attr"`
			} `xml:"ip"`
		}
		_ = xml.Unmarshal(xmlOut, &parsed)
		info.ForwardMode = parsed.Forward.Mode
		if len(parsed.IP) > 0 && parsed.IP[0].Address != "" {
			if parts := strings.Split(parsed.IP[0].Address, "."); len(parts) == 4 {
				info.Subnet = strings.Join(parts[:3], ".") + ".0/24"
			}
		}
	}
	return info
}

// CreateNATNetwork defines a new libvirt NAT network with a /24 subnet
// starting at subnetBase (e.g. "10.123.0" → gateway 10.123.0.1, DHCP
// 10.123.0.2–10.123.0.254). The network is started and autostart-enabled.
func CreateNATNetwork(name, subnetBase string) error {
	body := fmt.Sprintf(`<network>
  <name>%s</name>
  <forward mode='nat'/>
  <bridge name='virbr-%s' stp='on' delay='0'/>
  <ip address='%s.1' netmask='255.255.255.0'>
    <dhcp>
      <range start='%s.2' end='%s.254'/>
    </dhcp>
  </ip>
</network>
`, name, truncateBridgeName(name), subnetBase, subnetBase, subnetBase)

	cmd := exec.Command("virsh", "net-define", "/dev/stdin")
	cmd.Stdin = strings.NewReader(body)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("virsh net-define: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if err := exec.Command("virsh", "net-autostart", name).Run(); err != nil {
		return fmt.Errorf("virsh net-autostart: %w", err)
	}
	if err := exec.Command("virsh", "net-start", name).Run(); err != nil {
		return fmt.Errorf("virsh net-start: %w", err)
	}
	return nil
}

// truncateBridgeName keeps a bridge name inside Linux's IFNAMSIZ limit (15).
// "virbr-" prefix is 6 chars, so the unique suffix can be up to 9.
func truncateBridgeName(s string) string {
	const maxSuffix = 9
	if len(s) <= maxSuffix {
		return s
	}
	return s[:maxSuffix]
}

// FindFreeNATSubnet returns a /24 base ("10.N.0") that does not collide with
// the IPv4 subnet of any existing libvirt network.
func FindFreeNATSubnet() (string, error) {
	inUse := map[string]bool{}
	nets, err := ListLibvirtNetworks()
	if err == nil {
		for _, n := range nets {
			if n.Subnet == "" {
				continue
			}
			if parts := strings.Split(n.Subnet, "."); len(parts) >= 3 {
				inUse[strings.Join(parts[:3], ".")] = true
			}
		}
	}
	for i := 100; i <= 199; i++ {
		base := fmt.Sprintf("10.%d.0", i)
		if !inUse[base] {
			return base, nil
		}
	}
	return "", fmt.Errorf("no free /24 in 10.100.0.0/24 .. 10.199.0.0/24")
}

// NetworkSpec describes the network attachment for a VM. Callers parse from a
// user-supplied string (ParseNetworkSpec) or build directly.
type NetworkSpec struct {
	Type   string // "bridge" | "network" | "direct" | "none"
	Source string // bridge/network/interface name (empty for "none")
	Mode   string // macvtap mode for direct: bridge (default), vepa, private, passthrough
}

// VirtInstallArg renders the spec as the value expected by `virt-install --network`.
func (n NetworkSpec) VirtInstallArg() string {
	switch n.Type {
	case "bridge":
		return fmt.Sprintf("bridge=%s,model=virtio", n.Source)
	case "network":
		return fmt.Sprintf("network=%s,model=virtio", n.Source)
	case "direct":
		mode := n.Mode
		if mode == "" {
			mode = "bridge"
		}
		return fmt.Sprintf("type=direct,source=%s,source_mode=%s,model=virtio", n.Source, mode)
	case "none":
		return "none"
	}
	return ""
}

// String renders the spec in the `--network` flag form.
func (n NetworkSpec) String() string {
	switch n.Type {
	case "bridge":
		return "bridge:" + n.Source
	case "network":
		return "network:" + n.Source
	case "direct":
		if n.Mode == "" || n.Mode == "bridge" {
			return "direct:" + n.Source
		}
		return "direct:" + n.Source + ":" + n.Mode
	case "none":
		return "none"
	}
	return ""
}

// Summary is a short human-readable description.
func (n NetworkSpec) Summary() string {
	switch n.Type {
	case "bridge":
		return "host bridge " + n.Source
	case "network":
		return "libvirt network " + n.Source
	case "direct":
		mode := n.Mode
		if mode == "" {
			mode = "bridge"
		}
		return fmt.Sprintf("direct/macvtap on %s (mode=%s)", n.Source, mode)
	case "none":
		return "no network"
	}
	return ""
}

// ParseNetworkSpec accepts: bridge:<name>, network:<name>,
// direct:<iface>[:mode], none, or a bare name (treated as bridge:<name>).
func ParseNetworkSpec(s string) (NetworkSpec, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return NetworkSpec{}, fmt.Errorf("empty network spec")
	}
	if s == "none" {
		return NetworkSpec{Type: "none"}, nil
	}
	parts := strings.SplitN(s, ":", 3)
	switch parts[0] {
	case "bridge":
		if len(parts) < 2 || parts[1] == "" {
			return NetworkSpec{}, fmt.Errorf("use bridge:<name>")
		}
		return NetworkSpec{Type: "bridge", Source: parts[1]}, nil
	case "network":
		if len(parts) < 2 || parts[1] == "" {
			return NetworkSpec{}, fmt.Errorf("use network:<name>")
		}
		return NetworkSpec{Type: "network", Source: parts[1]}, nil
	case "direct":
		if len(parts) < 2 || parts[1] == "" {
			return NetworkSpec{}, fmt.Errorf("use direct:<iface>[:mode]")
		}
		mode := ""
		if len(parts) >= 3 {
			mode = parts[2]
		}
		if mode != "" && mode != "bridge" && mode != "vepa" && mode != "private" && mode != "passthrough" {
			return NetworkSpec{}, fmt.Errorf("direct mode must be bridge, vepa, private, or passthrough")
		}
		return NetworkSpec{Type: "direct", Source: parts[1], Mode: mode}, nil
	}
	// Bare bridge-name back-compat.
	return NetworkSpec{Type: "bridge", Source: s}, nil
}
