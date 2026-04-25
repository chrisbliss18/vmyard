package scanner

import (
	"fmt"
	"strings"

	"github.com/chrisbliss18/vmyard/internal/catalog"
)

const ubuntuStreamsURL = "https://cloud-images.ubuntu.com/releases/streams/v1/com.ubuntu.cloud:released:download.json"

type ubuntuStreams struct {
	Products map[string]ubuntuProduct `json:"products"`
}

type ubuntuProduct struct {
	Release      string `json:"release"` // codename, e.g. "noble"
	Version      string `json:"version"` // "24.04"
	Arch         string `json:"arch"`
	ReleaseTitle string `json:"release_title"` // "24.04 LTS"
	Supported    bool   `json:"supported"`
}

type ubuntuScanner struct{}

func (ubuntuScanner) Name() string { return "ubuntu" }

func (ubuntuScanner) Scan() ([]catalog.Entry, error) {
	var doc ubuntuStreams
	if err := fetchJSON(ubuntuStreamsURL, &doc); err != nil {
		return nil, fmt.Errorf("ubuntu streams: %w", err)
	}

	seen := make(map[string]bool)
	var entries []catalog.Entry
	for key, p := range doc.Products {
		if !strings.HasPrefix(key, "com.ubuntu.cloud:server:") {
			continue
		}
		if p.Arch != "amd64" || !p.Supported {
			continue
		}
		if p.Version == "" || p.Release == "" {
			continue
		}
		// Deduplicate: one entry per version.
		if seen[p.Version] {
			continue
		}
		seen[p.Version] = true

		entries = append(entries, catalog.Entry{
			ID:           "ubuntu-" + p.Version,
			Description:  fmt.Sprintf("Ubuntu %s server cloud image", displayTitle(p)),
			ImageURL:     fmt.Sprintf("https://cloud-images.ubuntu.com/%s/current/%s-server-cloudimg-amd64.img", p.Release, p.Release),
			ChecksumURL:  fmt.Sprintf("https://cloud-images.ubuntu.com/%s/current/SHA256SUMS", p.Release),
			ChecksumFile: fmt.Sprintf("%s-server-cloudimg-amd64.img", p.Release),
			Format:       "hashline",
			Algorithm:    "sha256",
			LocalName:    fmt.Sprintf("ubuntu-%s.img", p.Version),
			OSInfo:       "ubuntu" + p.Version,
		})
	}
	return entries, nil
}

func displayTitle(p ubuntuProduct) string {
	if p.ReleaseTitle != "" {
		return p.ReleaseTitle
	}
	return p.Version
}

func init() { Register(ubuntuScanner{}) }
