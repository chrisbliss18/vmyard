package catalog

import (
	"fmt"
	"sort"
	"strings"
)

// Entry describes a curated cloud image. Can be built-in (compiled) or loaded
// from `custom_catalog` in ~/.config/vmyard/config.yaml.
type Entry struct {
	ID           string `yaml:"id"` // short name used on the CLI, e.g. "ubuntu-24.04"
	Description  string `yaml:"description"`
	ImageURL     string `yaml:"image_url"`
	ChecksumURL  string `yaml:"checksum_url"`
	ChecksumFile string `yaml:"checksum_file"` // name of the image as it appears in the checksum document
	Format       string `yaml:"format"`        // "hashline" (hash  [*]filename) or "bsd" (SHA256 (filename) = hash)
	Algorithm    string `yaml:"algorithm"`     // "sha256" | "sha512"
	LocalName    string `yaml:"local_name"`    // filename used when saved into IMAGES_DIR
	OSInfo       string `yaml:"os_info"`       // libosinfo short id (e.g. "ubuntu24.04"); passed to virt-install --osinfo
}

// Validate reports the first missing/invalid field, if any.
func (e *Entry) Validate() error {
	switch "" {
	case e.ID:
		return fmt.Errorf("id is required")
	case e.ImageURL:
		return fmt.Errorf("image_url is required")
	case e.ChecksumURL:
		return fmt.Errorf("checksum_url is required")
	case e.ChecksumFile:
		return fmt.Errorf("checksum_file is required")
	case e.Format:
		return fmt.Errorf("format is required (hashline|bsd)")
	case e.Algorithm:
		return fmt.Errorf("algorithm is required (sha256|sha512)")
	case e.LocalName:
		return fmt.Errorf("local_name is required")
	}
	if e.Format != "hashline" && e.Format != "bsd" {
		return fmt.Errorf("format must be 'hashline' or 'bsd', got %q", e.Format)
	}
	if e.Algorithm != "sha256" && e.Algorithm != "sha512" {
		return fmt.Errorf("algorithm must be 'sha256' or 'sha512', got %q", e.Algorithm)
	}
	return nil
}

// customEntries are merged with the built-in list in All(). User-supplied
// entries with an ID matching a built-in entry override the built-in.
var customEntries []Entry

// SetCustom installs user-provided catalog entries. Call once at startup.
func SetCustom(entries []Entry) {
	customEntries = entries
}

// All returns the built-in catalog merged with any user-supplied entries,
// sorted alphabetically by ID. If a custom entry has the same ID as a
// built-in, the custom one replaces the built-in (so users can override a
// broken URL without a rebuild).
// Entries may break over time when distros bump their published images;
// updating the catalog is expected maintenance.
func All() []Entry {
	builtin := builtin()
	override := make(map[string]bool, len(customEntries))
	for _, e := range customEntries {
		override[e.ID] = true
	}
	out := make([]Entry, 0, len(builtin)+len(customEntries))
	for _, e := range builtin {
		if !override[e.ID] {
			out = append(out, e)
		}
	}
	out = append(out, customEntries...)
	sort.Slice(out, func(i, j int) bool {
		return naturalLess(out[i].ID, out[j].ID)
	})
	return out
}

// naturalLess compares two strings treating runs of ASCII digits as numbers.
// So "alma-9" < "alma-10" and "rocky-9" < "rocky-10", which plain lexicographic
// order would get backward.
func naturalLess(a, b string) bool {
	return sortKey(a) < sortKey(b)
}

// sortKey zero-pads each numeric run in s so that standard string comparison
// orders numbers correctly. Width 10 is comfortably beyond any realistic
// version or release number.
func sortKey(s string) string {
	var b strings.Builder
	i := 0
	for i < len(s) {
		if isASCIIDigit(s[i]) {
			j := i
			for j < len(s) && isASCIIDigit(s[j]) {
				j++
			}
			run := s[i:j]
			if pad := 10 - len(run); pad > 0 {
				b.WriteString(strings.Repeat("0", pad))
			}
			b.WriteString(run)
			i = j
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func isASCIIDigit(c byte) bool { return c >= '0' && c <= '9' }

func builtin() []Entry {
	return []Entry{
		{
			ID:           "ubuntu-24.04",
			Description:  "Ubuntu 24.04 LTS (Noble) server cloud image",
			ImageURL:     "https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img",
			ChecksumURL:  "https://cloud-images.ubuntu.com/noble/current/SHA256SUMS",
			ChecksumFile: "noble-server-cloudimg-amd64.img",
			Format:       "hashline",
			Algorithm:    "sha256",
			LocalName:    "ubuntu-24.04.img",
			OSInfo:       "ubuntu24.04",
		},
		{
			ID:           "ubuntu-22.04",
			Description:  "Ubuntu 22.04 LTS (Jammy) server cloud image",
			ImageURL:     "https://cloud-images.ubuntu.com/jammy/current/jammy-server-cloudimg-amd64.img",
			ChecksumURL:  "https://cloud-images.ubuntu.com/jammy/current/SHA256SUMS",
			ChecksumFile: "jammy-server-cloudimg-amd64.img",
			Format:       "hashline",
			Algorithm:    "sha256",
			LocalName:    "ubuntu-22.04.img",
			OSInfo:       "ubuntu22.04",
		},
		{
			ID:           "ubuntu-20.04",
			Description:  "Ubuntu 20.04 LTS (Focal) server cloud image",
			ImageURL:     "https://cloud-images.ubuntu.com/focal/current/focal-server-cloudimg-amd64.img",
			ChecksumURL:  "https://cloud-images.ubuntu.com/focal/current/SHA256SUMS",
			ChecksumFile: "focal-server-cloudimg-amd64.img",
			Format:       "hashline",
			Algorithm:    "sha256",
			LocalName:    "ubuntu-20.04.img",
			OSInfo:       "ubuntu20.04",
		},
		{
			ID:           "debian-12",
			Description:  "Debian 12 (Bookworm) genericcloud",
			ImageURL:     "https://cloud.debian.org/images/cloud/bookworm/latest/debian-12-genericcloud-amd64.qcow2",
			ChecksumURL:  "https://cloud.debian.org/images/cloud/bookworm/latest/SHA512SUMS",
			ChecksumFile: "debian-12-genericcloud-amd64.qcow2",
			Format:       "hashline",
			Algorithm:    "sha512",
			LocalName:    "debian-12.qcow2",
			OSInfo:       "debian12",
		},
		{
			ID:           "debian-11",
			Description:  "Debian 11 (Bullseye) genericcloud",
			ImageURL:     "https://cloud.debian.org/images/cloud/bullseye/latest/debian-11-genericcloud-amd64.qcow2",
			ChecksumURL:  "https://cloud.debian.org/images/cloud/bullseye/latest/SHA512SUMS",
			ChecksumFile: "debian-11-genericcloud-amd64.qcow2",
			Format:       "hashline",
			Algorithm:    "sha512",
			LocalName:    "debian-11.qcow2",
			OSInfo:       "debian11",
		},
		{
			ID:           "fedora-40",
			Description:  "Fedora 40 Cloud Base Generic",
			ImageURL:     "https://download.fedoraproject.org/pub/fedora/linux/releases/40/Cloud/x86_64/images/Fedora-Cloud-Base-Generic.x86_64-40-1.14.qcow2",
			ChecksumURL:  "https://download.fedoraproject.org/pub/fedora/linux/releases/40/Cloud/x86_64/images/Fedora-Cloud-40-1.14-x86_64-CHECKSUM",
			ChecksumFile: "Fedora-Cloud-Base-Generic.x86_64-40-1.14.qcow2",
			Format:       "bsd",
			Algorithm:    "sha256",
			LocalName:    "fedora-40.qcow2",
			OSInfo:       "fedora40",
		},
		{
			ID:           "rocky-9",
			Description:  "Rocky Linux 9 GenericCloud Base (latest)",
			ImageURL:     "https://dl.rockylinux.org/pub/rocky/9/images/x86_64/Rocky-9-GenericCloud-Base.latest.x86_64.qcow2",
			ChecksumURL:  "https://dl.rockylinux.org/pub/rocky/9/images/x86_64/Rocky-9-GenericCloud-Base.latest.x86_64.qcow2.CHECKSUM",
			ChecksumFile: "Rocky-9-GenericCloud-Base.latest.x86_64.qcow2",
			Format:       "bsd",
			Algorithm:    "sha256",
			LocalName:    "rocky-9.qcow2",
			OSInfo:       "rocky9",
		},
		{
			ID:           "alma-9",
			Description:  "AlmaLinux 9 GenericCloud (latest)",
			ImageURL:     "https://repo.almalinux.org/almalinux/9/cloud/x86_64/images/AlmaLinux-9-GenericCloud-latest.x86_64.qcow2",
			ChecksumURL:  "https://repo.almalinux.org/almalinux/9/cloud/x86_64/images/CHECKSUM",
			ChecksumFile: "AlmaLinux-9-GenericCloud-latest.x86_64.qcow2",
			Format:       "bsd",
			Algorithm:    "sha256",
			LocalName:    "alma-9.qcow2",
			OSInfo:       "almalinux9",
		},
		{
			ID:           "arch",
			Description:  "Arch Linux cloud image (rolling)",
			ImageURL:     "https://geo.mirror.pkgbuild.com/images/latest/Arch-Linux-x86_64-cloudimg.qcow2",
			ChecksumURL:  "https://geo.mirror.pkgbuild.com/images/latest/Arch-Linux-x86_64-cloudimg.qcow2.SHA256",
			ChecksumFile: "Arch-Linux-x86_64-cloudimg.qcow2",
			Format:       "hashline",
			Algorithm:    "sha256",
			LocalName:    "arch.qcow2",
			OSInfo:       "archlinux",
		},
	}
}

// Find returns the catalog entry with the given ID, or nil.
func Find(id string) *Entry {
	for i := range All() {
		e := All()[i]
		if e.ID == id {
			return &e
		}
	}
	return nil
}
