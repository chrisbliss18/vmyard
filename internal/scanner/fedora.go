package scanner

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/chrisbliss18/vmyard/internal/catalog"
)

const fedoraIndexURL = "https://dl.fedoraproject.org/pub/fedora/linux/releases/"

// fedoraMinVersion is the oldest Fedora release whose URL pattern we support.
// Older releases used a slightly different filename layout and are EOL anyway.
const fedoraMinVersion = 41

type fedoraScanner struct{}

func (fedoraScanner) Name() string { return "fedora" }

func (fedoraScanner) Scan() ([]catalog.Entry, error) {
	names, err := fetchDirListing(fedoraIndexURL)
	if err != nil {
		return nil, fmt.Errorf("fedora index: %w", err)
	}
	var versions []int
	for _, n := range names {
		v, err := strconv.Atoi(n)
		if err == nil && v >= fedoraMinVersion {
			versions = append(versions, v)
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(versions)))

	var entries []catalog.Entry
	for _, v := range versions {
		entry, err := fedoraBuildEntry(v)
		if err != nil {
			// Skip this version but keep going; e.g. release dir exists but
			// Cloud/x86_64/images/ isn't populated yet for a new release.
			continue
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func fedoraBuildEntry(version int) (catalog.Entry, error) {
	dir := fmt.Sprintf("https://dl.fedoraproject.org/pub/fedora/linux/releases/%d/Cloud/x86_64/images/", version)
	files, err := fetchDirListing(dir)
	if err != nil {
		return catalog.Entry{}, err
	}

	prefix := fmt.Sprintf("Fedora-Cloud-Base-Generic-%d-", version)
	suffix := ".x86_64.qcow2"

	var bestFile, bestBuild string
	for _, f := range files {
		if !strings.HasPrefix(f, prefix) || !strings.HasSuffix(f, suffix) {
			continue
		}
		build := strings.TrimSuffix(strings.TrimPrefix(f, prefix), suffix)
		if buildNumGreater(build, bestBuild) {
			bestFile = f
			bestBuild = build
		}
	}
	if bestFile == "" {
		return catalog.Entry{}, fmt.Errorf("no matching image in %s", dir)
	}

	checksumFile := fmt.Sprintf("Fedora-Cloud-%d-%s-x86_64-CHECKSUM", version, bestBuild)
	return catalog.Entry{
		ID:           fmt.Sprintf("fedora-%d", version),
		Description:  fmt.Sprintf("Fedora %d Cloud Base Generic", version),
		ImageURL:     dir + bestFile,
		ChecksumURL:  dir + checksumFile,
		ChecksumFile: bestFile,
		Format:       "bsd",
		Algorithm:    "sha256",
		LocalName:    fmt.Sprintf("fedora-%d.qcow2", version),
		OSInfo:       fmt.Sprintf("fedora%d", version),
	}, nil
}

// buildNumGreater reports whether a is numerically greater than b for
// dot-separated numeric strings like "1.4" vs "1.14".
func buildNumGreater(a, b string) bool {
	if b == "" {
		return true
	}
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	n := len(pa)
	if len(pb) < n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		ai, _ := strconv.Atoi(pa[i])
		bi, _ := strconv.Atoi(pb[i])
		if ai != bi {
			return ai > bi
		}
	}
	return len(pa) > len(pb)
}

func init() { Register(fedoraScanner{}) }
