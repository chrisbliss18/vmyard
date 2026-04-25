package meta

import (
	"encoding/xml"
	"fmt"
	"time"

	"github.com/chrisbliss18/vmyard/internal/libvirtx"
)

const (
	// NamespaceURI is the XML namespace for vmyard metadata stored in libvirt domain XML.
	NamespaceURI = "https://github.com/chrisbliss18/vmyard"

	// Key must match the namespace prefix used in the XML (virsh convention).
	Key = "vmyard"

	legacyNamespaceURI = "https://github.com/gaarai/vmctl"
	legacyKey          = "vmctl"
)

// Info is the blob we store under <metadata><info xmlns="...">...</info></metadata>.
//
// We use a default xmlns rather than a prefixed xmlns:vmyard because libvirt
// (via libxml2's xmlNewNs) refuses to add a namespace to the element when one
// with the same prefix is already declared, failing with "internal error:
// failed to create a new XML namespace". virsh adds the vmyard prefix itself
// from the --key argument when storing the metadata.
type Info struct {
	XMLName        xml.Name `xml:"info"`
	XMLNS          string   `xml:"xmlns,attr"`
	Image          string   `xml:"image,omitempty"`
	SourceURL      string   `xml:"source-url,omitempty"`
	Created        string   `xml:"created,omitempty"`
	PostInstallURL string   `xml:"post-install-url,omitempty"`
	User           string   `xml:"user,omitempty"`
	Upgrade        string   `xml:"upgrade,omitempty"`  // "yes" | "no"
	Firmware       string   `xml:"firmware,omitempty"` // "bios" | "uefi" | "secure"
	CloneOf        string   `xml:"clone-of,omitempty"`
	Notes          string   `xml:"notes,omitempty"`
}

// New returns an Info with XMLNS set and Created filled with now().
func New() *Info {
	return &Info{
		XMLNS:   NamespaceURI,
		Created: time.Now().UTC().Format(time.RFC3339),
	}
}

// Marshal produces the XML string to hand to `virsh metadata --set`.
func (i *Info) Marshal() (string, error) {
	if i.XMLNS == "" {
		i.XMLNS = NamespaceURI
	}
	buf, err := xml.Marshal(i)
	if err != nil {
		return "", err
	}
	return string(buf), nil
}

// Save writes the blob to the domain's libvirt metadata.
func (i *Info) Save(domain string) error {
	i.XMLNS = NamespaceURI
	body, err := i.Marshal()
	if err != nil {
		return err
	}
	return libvirtx.MetadataSet(domain, NamespaceURI, Key, body)
}

// Load reads and parses the blob from the domain's libvirt metadata.
// Returns nil, nil if no metadata is present.
func Load(domain string) (*Info, error) {
	info, err := loadFrom(domain, NamespaceURI, Key, "vmyard")
	if info != nil || err != nil {
		return info, err
	}
	return loadFrom(domain, legacyNamespaceURI, legacyKey, "legacy vmctl")
}

func loadFrom(domain, namespaceURI, key, label string) (*Info, error) {
	raw, err := libvirtx.MetadataGet(domain, namespaceURI, key)
	if err != nil {
		// virsh exits non-zero when metadata is missing; treat as absent.
		return nil, nil
	}
	if raw == "" {
		return nil, nil
	}
	var i Info
	if err := xml.Unmarshal([]byte(raw), &i); err != nil {
		return nil, fmt.Errorf("parse %s metadata: %w", label, err)
	}
	return &i, nil
}
