package libvirtx

import (
	"bytes"
	"crypto/rand"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// DomainState mirrors the strings reported by virsh dominfo "State:".
type DomainState string

const (
	StateRunning    DomainState = "running"
	StateShutoff    DomainState = "shut off"
	StatePaused     DomainState = "paused"
	StateCrashed    DomainState = "crashed"
	StateIdle       DomainState = "idle"
	StateInShutdown DomainState = "in shutdown"
	StateUnknown    DomainState = "unknown"
)

type Interface struct {
	MAC    string
	Source string
	Model  string
	Target string
}

type AddrEntry struct {
	MAC   string
	Proto string
	Addr  string // may include CIDR mask
}

// PreferredAddr returns the first usable address from entries: a routable
// IPv4 if present, otherwise a routable IPv6, otherwise the first entry.
// Loopback (127/8, ::1) and link-local (169.254/16, fe80::/10) addresses
// are skipped — the qemu-guest-agent reports them but they're never what
// the user wants to see in a "VM IP" column.
func PreferredAddr(entries []AddrEntry) string {
	if len(entries) == 0 {
		return ""
	}
	var v6 string
	for _, e := range entries {
		host := e.Addr
		if i := strings.Index(host, "/"); i >= 0 {
			host = host[:i]
		}
		ip := net.ParseIP(host)
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		if ip.To4() != nil {
			return e.Addr
		}
		if v6 == "" {
			v6 = e.Addr
		}
	}
	if v6 != "" {
		return v6
	}
	return entries[0].Addr
}

// Exists reports whether a domain with that name exists (running or defined).
func Exists(name string) bool {
	return exec.Command("virsh", "dominfo", name).Run() == nil
}

// ListAll returns domain names (running and shut-off).
func ListAll() ([]string, error) {
	out, err := exec.Command("virsh", "list", "--all", "--name").Output()
	if err != nil {
		return nil, fmt.Errorf("virsh list: %w", err)
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			names = append(names, line)
		}
	}
	return names, nil
}

// State returns the live state of a domain.
func State(name string) (DomainState, error) {
	out, err := exec.Command("virsh", "domstate", name).Output()
	if err != nil {
		return StateUnknown, err
	}
	return DomainState(strings.TrimSpace(string(out))), nil
}

// DumpXML returns the full libvirt XML for a domain.
func DumpXML(name string) ([]byte, error) {
	return exec.Command("virsh", "dumpxml", name).Output()
}

// IfList returns the attached interfaces for a domain.
func IfList(name string) ([]Interface, error) {
	out, err := exec.Command("virsh", "domiflist", name).Output()
	if err != nil {
		return nil, err
	}
	return parseIfList(out), nil
}

// IfAddrs attempts to resolve IPs for a domain by trying the qemu-guest-agent
// first, then falling back to the host ARP table. It returns whatever entries
// were found (possibly empty).
func IfAddrs(name string) ([]AddrEntry, string, error) {
	for _, src := range []string{"agent", "arp"} {
		out, err := exec.Command("virsh", "domifaddr", name, "--source", src).Output()
		if err != nil {
			continue
		}
		entries := parseIfAddr(out)
		if len(entries) > 0 {
			return entries, src, nil
		}
	}
	return nil, "", nil
}

// WaitForIP polls IfAddrs until an IP is returned or the deadline passes.
func WaitForIP(name string, timeout time.Duration) ([]AddrEntry, string, error) {
	deadline := time.Now().Add(timeout)
	for {
		entries, src, err := IfAddrs(name)
		if err == nil && len(entries) > 0 {
			return entries, src, nil
		}
		if time.Now().After(deadline) {
			return nil, "", errors.New("timed out waiting for IP")
		}
		time.Sleep(2 * time.Second)
	}
}

func Start(name string) error     { return run("virsh", "start", name) }
func Shutdown(name string) error  { return run("virsh", "shutdown", name) }
func Reboot(name string) error    { return run("virsh", "reboot", name) }
func Destroy(name string) error   { return run("virsh", "destroy", name) }
func Autostart(name string) error { return run("virsh", "autostart", name) }

// Undefine removes a domain definition. Best-effort; tries extra flags that
// are only relevant for some guests.
func Undefine(name string) error {
	if err := exec.Command("virsh", "undefine", name, "--nvram", "--managed-save", "--snapshots-metadata").Run(); err == nil {
		return nil
	}
	return run("virsh", "undefine", name)
}

// MetadataSet writes a metadata XML blob under the vmyard namespace.
func MetadataSet(domain, namespaceURI, key, xmlBody string) error {
	return run("virsh", "metadata", domain, namespaceURI,
		"--key", key,
		"--set", xmlBody,
		"--config", "--live")
}

// MetadataGet reads the metadata XML blob for a key.
func MetadataGet(domain, namespaceURI, key string) (string, error) {
	out, err := exec.Command("virsh", "metadata", domain, namespaceURI,
		"--key", key, "--config").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func parseIfList(out []byte) []Interface {
	var ifs []Interface
	lines := strings.Split(string(out), "\n")
	// Skip header (first two lines: header, separator); parse rows.
	for i, line := range lines {
		if i < 2 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		ifs = append(ifs, Interface{
			Target: fields[0],
			// Type field is fields[1] (e.g., "bridge")
			Source: fields[2],
			Model:  fields[3],
			MAC:    fields[4],
		})
	}
	return ifs
}

func parseIfAddr(out []byte) []AddrEntry {
	var entries []AddrEntry
	lines := strings.Split(string(out), "\n")
	for i, line := range lines {
		if i < 2 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		// Name MAC Protocol Address
		entries = append(entries, AddrEntry{
			MAC:   fields[1],
			Proto: fields[2],
			Addr:  fields[3],
		})
	}
	return entries
}

// ParsedDomainXML is a trimmed view used by `show`.
type ParsedDomainXML struct {
	Name   string `xml:"name"`
	UUID   string `xml:"uuid"`
	Memory int    `xml:"memory"`
	VCPU   int    `xml:"vcpu"`
	OS     struct {
		Type string `xml:"type"`
	} `xml:"os"`
	Devices struct {
		Disks []struct {
			Device string `xml:"device,attr"`
			Source struct {
				Dev  string `xml:"dev,attr"`
				File string `xml:"file,attr"`
			} `xml:"source"`
			Target struct {
				Dev string `xml:"dev,attr"`
			} `xml:"target"`
		} `xml:"disk"`
	} `xml:"devices"`
}

func ParseDomain(raw []byte) (*ParsedDomainXML, error) {
	var p ParsedDomainXML
	if err := xml.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Define defines a new domain from XML. Writes to a temp file because
// `virsh define` takes a path, not stdin (in older versions).
func Define(xmlBody []byte) error {
	cmd := exec.Command("virsh", "define", "/dev/stdin")
	cmd.Stdin = bytes.NewReader(xmlBody)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("virsh define: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// DumpXMLInactive returns the domain XML as defined (not the running instance view).
func DumpXMLInactive(name string) ([]byte, error) {
	return exec.Command("virsh", "dumpxml", "--inactive", name).Output()
}

// GenerateMAC returns a random MAC in KVM's QEMU OUI (52:54:00).
func GenerateMAC() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return fmt.Sprintf("52:54:00:%02x:%02x:%02x", b[0], b[1], b[2])
}

var (
	xmlNameRe   = regexp.MustCompile(`(?s)<name>[^<]*</name>`)
	xmlUUIDRe   = regexp.MustCompile(`(?s)\s*<uuid>[^<]*</uuid>\s*`)
	xmlMACRe    = regexp.MustCompile(`<mac address='[^']*'\s*/>`)
	xmlMACReDbl = regexp.MustCompile(`<mac address="[^"]*"\s*/>`)
)

// RewriteClonedXML takes a dumpxml body and produces XML suitable for `virsh
// define` as a brand-new domain based on src. The caller supplies the new
// domain name, zvol path, seed ISO path, and MAC; the UUID is stripped so
// libvirt allocates a fresh one.
type CloneRewrite struct {
	NewName     string
	NewMAC      string
	OldZvolPath string // e.g. /dev/zvol/pool/vmyard/zvols/src
	NewZvolPath string
	OldSeedPath string // e.g. /var/lib/vmyard/seed/src-seed.iso
	NewSeedPath string
}

// RewriteDomainXML applies the renames in-place to a dumpxml byte slice.
func RewriteDomainXML(raw []byte, r CloneRewrite) []byte {
	s := string(raw)

	// Replace <name>...</name> (first match — it's the domain name near the top).
	s = xmlNameRe.ReplaceAllStringFunc(s, func(_ string) string {
		return "<name>" + r.NewName + "</name>"
	})

	// Strip the UUID line; libvirt will generate a new one on define.
	s = xmlUUIDRe.ReplaceAllString(s, "\n  ")

	// Replace first MAC (single or double quoted).
	replaced := false
	s = xmlMACRe.ReplaceAllStringFunc(s, func(match string) string {
		if replaced {
			return match
		}
		replaced = true
		return fmt.Sprintf("<mac address='%s'/>", r.NewMAC)
	})
	if !replaced {
		s = xmlMACReDbl.ReplaceAllStringFunc(s, func(match string) string {
			if replaced {
				return match
			}
			replaced = true
			return fmt.Sprintf(`<mac address="%s"/>`, r.NewMAC)
		})
	}

	// Swap zvol path.
	if r.OldZvolPath != "" && r.NewZvolPath != "" {
		s = strings.ReplaceAll(s, r.OldZvolPath, r.NewZvolPath)
	}

	// Swap seed ISO path.
	if r.OldSeedPath != "" && r.NewSeedPath != "" {
		s = strings.ReplaceAll(s, r.OldSeedPath, r.NewSeedPath)
	}

	return []byte(s)
}

// SnapshotCreateAs creates a libvirt snapshot. opts is the raw arg list
// following the snapshot name (e.g. ["--disk-only", "--atomic"]).
func SnapshotCreateAs(domain, snapName, description string, opts []string) error {
	args := []string{"snapshot-create-as", domain, snapName}
	if description != "" {
		args = append(args, "--description", description)
	}
	args = append(args, opts...)
	return run("virsh", args...)
}

// SnapshotList returns libvirt snapshot names for a domain.
func SnapshotList(domain string) ([]string, error) {
	out, err := exec.Command("virsh", "snapshot-list", domain, "--name").Output()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			names = append(names, line)
		}
	}
	return names, nil
}

// SnapshotDelete removes a libvirt snapshot.
func SnapshotDelete(domain, snapName string) error {
	return run("virsh", "snapshot-delete", domain, snapName)
}

// SnapshotRevert reverts to a libvirt snapshot.
func SnapshotRevert(domain, snapName string, force bool) error {
	args := []string{"snapshot-revert", domain, snapName}
	if force {
		args = append(args, "--force")
	}
	return run("virsh", args...)
}
