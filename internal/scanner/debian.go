package scanner

import (
	"fmt"

	"github.com/chrisbliss18/vmyard/internal/catalog"
)

const debianIndexURL = "https://cloud.debian.org/images/cloud/"

// debianCodenames maps known Debian stable codenames to their version number
// and human-friendly name. Add new rows when Debian freezes a new release.
// The scanner still works for unknown codenames that appear in the index
// listing, but such rows are skipped here to keep the catalog predictable.
var debianCodenames = map[string]debianInfo{
	"bullseye": {Version: "11", Title: "Bullseye"},
	"bookworm": {Version: "12", Title: "Bookworm"},
	"trixie":   {Version: "13", Title: "Trixie"},
	"forky":    {Version: "14", Title: "Forky"},
}

type debianInfo struct {
	Version string
	Title   string
}

type debianScanner struct{}

func (debianScanner) Name() string { return "debian" }

func (debianScanner) Scan() ([]catalog.Entry, error) {
	names, err := fetchDirListing(debianIndexURL)
	if err != nil {
		return nil, fmt.Errorf("debian index: %w", err)
	}
	var entries []catalog.Entry
	for _, codename := range names {
		info, ok := debianCodenames[codename]
		if !ok {
			continue
		}
		entries = append(entries, catalog.Entry{
			ID:           "debian-" + info.Version,
			Description:  fmt.Sprintf("Debian %s (%s) genericcloud", info.Version, info.Title),
			ImageURL:     fmt.Sprintf("https://cloud.debian.org/images/cloud/%s/latest/debian-%s-genericcloud-amd64.qcow2", codename, info.Version),
			ChecksumURL:  fmt.Sprintf("https://cloud.debian.org/images/cloud/%s/latest/SHA512SUMS", codename),
			ChecksumFile: fmt.Sprintf("debian-%s-genericcloud-amd64.qcow2", info.Version),
			Format:       "hashline",
			Algorithm:    "sha512",
			LocalName:    fmt.Sprintf("debian-%s.qcow2", info.Version),
			OSInfo:       "debian" + info.Version,
		})
	}
	return entries, nil
}

func init() { Register(debianScanner{}) }
