package cli

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/chrisbliss18/vmyard/internal/catalog"
	"github.com/chrisbliss18/vmyard/internal/config"
	"github.com/chrisbliss18/vmyard/internal/scanner"
	"github.com/chrisbliss18/vmyard/internal/ui"
	"github.com/spf13/cobra"
)

func imagesScanCmd() *cobra.Command {
	var (
		addAll  bool
		dryRun  bool
		sources []string
	)
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Discover new distro releases and offer to add them to custom_catalog",
		Long: `Scan registered distro sources for new catalog entries.

Entries whose IDs are already in the catalog (built-in or custom) are skipped.
New entries are presented for selection and, once accepted, appended to
custom_catalog: in ~/.config/vmyard/config.yaml (with a .bak of the previous
file). A new entry's URL is trusted from a known pattern; the first
` + "`vmyard images pull`" + ` will fail loudly if the URL is wrong.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runImagesScan(sources, addAll, dryRun)
		},
	}
	cmd.Flags().BoolVar(&addAll, "add-all", false, "Accept every newly-discovered entry without prompting")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "List discovered entries without writing to config")
	cmd.Flags().StringSliceVar(&sources, "sources", nil,
		fmt.Sprintf("Restrict to specific scanners (available: %s)", strings.Join(scanner.Names(), ", ")))
	return cmd
}

func runImagesScan(sources []string, addAll, dryRun bool) error {
	known := map[string]bool{}
	for _, e := range catalog.All() {
		known[e.ID] = true
	}

	fmt.Println("Scanning sources concurrently...")
	results := scanner.ScanAll(sources)
	fmt.Println()

	var newCandidates []catalog.Entry
	ok, fail := 0, 0
	for _, r := range results {
		if r.Err != nil {
			ui.Warn("%s: %v", r.Name, r.Err)
			fail++
			continue
		}
		newCount := 0
		for _, e := range r.Entries {
			if !known[e.ID] {
				newCandidates = append(newCandidates, e)
				newCount++
			}
		}
		ui.Success("%s: found %d releases, %d new", r.Name, len(r.Entries), newCount)
		ok++
	}

	if len(newCandidates) == 0 {
		fmt.Println()
		ui.Info("No new entries to add. (%d sources OK, %d failed)", ok, fail)
		return nil
	}

	sort.Slice(newCandidates, func(i, j int) bool {
		return newCandidates[i].ID < newCandidates[j].ID
	})

	fmt.Println()
	ui.Heading(fmt.Sprintf("%d new entries found:", len(newCandidates)))
	for i, e := range newCandidates {
		fmt.Printf("  %2d) %s — %s\n", i+1, e.ID, e.Description)
	}

	if dryRun {
		fmt.Println()
		ui.Info("dry-run: no changes made")
		return nil
	}

	var accepted []catalog.Entry
	if addAll {
		accepted = newCandidates
	} else {
		sel, err := promptSelection(newCandidates)
		if err != nil {
			return err
		}
		accepted = sel
	}

	if len(accepted) == 0 {
		fmt.Println("Nothing added.")
		return nil
	}

	cfg.CustomCatalog = append(cfg.CustomCatalog, accepted...)
	if err := config.Save(cfg); err != nil {
		return fmt.Errorf("save config: %w", err)
	}

	fmt.Println()
	ui.Success("Added %d entries to custom_catalog", len(accepted))
	for _, e := range accepted {
		fmt.Printf("  - %s  (%s)\n", e.ID, e.Description)
	}
	fmt.Println()
	fmt.Println(ui.Dim("Backup of previous config at ~/.config/vmyard/config.yaml.bak"))
	return nil
}

var scanReader = bufio.NewReader(os.Stdin)

func promptSelection(candidates []catalog.Entry) ([]catalog.Entry, error) {
	for {
		fmt.Print("\nAdd which? (a=all, n=none, e.g. 1,3-5, q=cancel): ")
		line, err := scanReader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		s := strings.TrimSpace(line)
		switch s {
		case "":
			fmt.Println("Enter a selection.")
			continue
		case "a", "A", "all":
			return candidates, nil
		case "n", "N", "none":
			return nil, nil
		case "q", "Q", "quit", "cancel":
			return nil, fmt.Errorf("cancelled")
		}
		indices, err := parseRangeSpec(s, len(candidates))
		if err != nil {
			fmt.Println(err)
			continue
		}
		out := make([]catalog.Entry, 0, len(indices))
		for _, i := range indices {
			out = append(out, candidates[i-1])
		}
		return out, nil
	}
}

// parseRangeSpec parses "1,3-5" into [1,3,4,5]. Indices are 1-based.
func parseRangeSpec(s string, max int) ([]int, error) {
	seen := map[int]bool{}
	var out []int
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.Contains(p, "-") {
			endpoints := strings.SplitN(p, "-", 2)
			start, err1 := strconv.Atoi(strings.TrimSpace(endpoints[0]))
			end, err2 := strconv.Atoi(strings.TrimSpace(endpoints[1]))
			if err1 != nil || err2 != nil || start < 1 || end < start || end > max {
				return nil, fmt.Errorf("invalid range: %s", p)
			}
			for i := start; i <= end; i++ {
				if !seen[i] {
					seen[i] = true
					out = append(out, i)
				}
			}
		} else {
			n, err := strconv.Atoi(p)
			if err != nil || n < 1 || n > max {
				return nil, fmt.Errorf("invalid number: %s", p)
			}
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty selection")
	}
	return out, nil
}
