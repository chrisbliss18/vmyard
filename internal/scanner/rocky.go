package scanner

import (
	"fmt"
	"strconv"

	"github.com/chrisbliss18/vmyard/internal/catalog"
)

const rockyIndexURL = "https://dl.rockylinux.org/pub/rocky/"

type rockyScanner struct{}

func (rockyScanner) Name() string { return "rocky" }

func (rockyScanner) Scan() ([]catalog.Entry, error) {
	names, err := fetchDirListing(rockyIndexURL)
	if err != nil {
		return nil, fmt.Errorf("rocky index: %w", err)
	}
	var entries []catalog.Entry
	for _, n := range names {
		v, err := strconv.Atoi(n)
		if err != nil || v < 8 {
			continue
		}
		entries = append(entries, catalog.Entry{
			ID:           fmt.Sprintf("rocky-%d", v),
			Description:  fmt.Sprintf("Rocky Linux %d GenericCloud Base (latest)", v),
			ImageURL:     fmt.Sprintf("https://dl.rockylinux.org/pub/rocky/%d/images/x86_64/Rocky-%d-GenericCloud-Base.latest.x86_64.qcow2", v, v),
			ChecksumURL:  fmt.Sprintf("https://dl.rockylinux.org/pub/rocky/%d/images/x86_64/Rocky-%d-GenericCloud-Base.latest.x86_64.qcow2.CHECKSUM", v, v),
			ChecksumFile: fmt.Sprintf("Rocky-%d-GenericCloud-Base.latest.x86_64.qcow2", v),
			Format:       "bsd",
			Algorithm:    "sha256",
			LocalName:    fmt.Sprintf("rocky-%d.qcow2", v),
			OSInfo:       fmt.Sprintf("rocky%d", v),
		})
	}
	return entries, nil
}

func init() { Register(rockyScanner{}) }
