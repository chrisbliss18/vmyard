package scanner

import (
	"fmt"
	"strconv"

	"github.com/chrisbliss18/vmyard/internal/catalog"
)

const almaIndexURL = "https://repo.almalinux.org/almalinux/"

type almaScanner struct{}

func (almaScanner) Name() string { return "alma" }

func (almaScanner) Scan() ([]catalog.Entry, error) {
	names, err := fetchDirListing(almaIndexURL)
	if err != nil {
		return nil, fmt.Errorf("alma index: %w", err)
	}
	var entries []catalog.Entry
	for _, n := range names {
		v, err := strconv.Atoi(n)
		if err != nil || v < 8 {
			continue
		}
		entries = append(entries, catalog.Entry{
			ID:           fmt.Sprintf("alma-%d", v),
			Description:  fmt.Sprintf("AlmaLinux %d GenericCloud (latest)", v),
			ImageURL:     fmt.Sprintf("https://repo.almalinux.org/almalinux/%d/cloud/x86_64/images/AlmaLinux-%d-GenericCloud-latest.x86_64.qcow2", v, v),
			ChecksumURL:  fmt.Sprintf("https://repo.almalinux.org/almalinux/%d/cloud/x86_64/images/CHECKSUM", v),
			ChecksumFile: fmt.Sprintf("AlmaLinux-%d-GenericCloud-latest.x86_64.qcow2", v),
			Format:       "bsd",
			Algorithm:    "sha256",
			LocalName:    fmt.Sprintf("alma-%d.qcow2", v),
			OSInfo:       fmt.Sprintf("almalinux%d", v),
		})
	}
	return entries, nil
}

func init() { Register(almaScanner{}) }
