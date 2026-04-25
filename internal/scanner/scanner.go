// Package scanner discovers new cloud-image releases from distro publishers
// and produces catalog.Entry candidates that can be added to the user's
// custom_catalog. Each scanner is registered via init() in its own file.
package scanner

import (
	"sync"

	"github.com/chrisbliss18/vmyard/internal/catalog"
)

// Scanner discovers catalog entries from a single source (one distro).
type Scanner interface {
	Name() string
	Scan() ([]catalog.Entry, error)
}

// Result carries either discovered entries or a scan error.
type Result struct {
	Name    string
	Entries []catalog.Entry
	Err     error
}

var registry []Scanner

// Register installs a Scanner. Called from init() in each scanner file.
func Register(s Scanner) { registry = append(registry, s) }

// Names returns the names of all registered scanners, in registration order.
func Names() []string {
	out := make([]string, len(registry))
	for i, s := range registry {
		out[i] = s.Name()
	}
	return out
}

// ScanAll runs registered scanners concurrently, returning one Result per
// scanner. If sources is non-empty, only scanners whose names appear in the
// slice are run; unknown names are ignored.
func ScanAll(sources []string) []Result {
	selected := selectScanners(sources)
	results := make([]Result, len(selected))
	var wg sync.WaitGroup
	for i, s := range selected {
		wg.Add(1)
		go func(i int, s Scanner) {
			defer wg.Done()
			entries, err := s.Scan()
			results[i] = Result{Name: s.Name(), Entries: entries, Err: err}
		}(i, s)
	}
	wg.Wait()
	return results
}

func selectScanners(sources []string) []Scanner {
	if len(sources) == 0 {
		return registry
	}
	wanted := make(map[string]bool, len(sources))
	for _, s := range sources {
		wanted[s] = true
	}
	out := make([]Scanner, 0, len(registry))
	for _, s := range registry {
		if wanted[s.Name()] {
			out = append(out, s)
		}
	}
	return out
}
