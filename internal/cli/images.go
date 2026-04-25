package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/chrisbliss18/vmyard/internal/catalog"
	"github.com/chrisbliss18/vmyard/internal/images"
	"github.com/chrisbliss18/vmyard/internal/ui"
	"github.com/spf13/cobra"
)

func newImagesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "images",
		Short: "Manage installer images (catalog + local)",
	}
	cmd.AddCommand(imagesListCmd(), imagesPullCmd(), imagesRemoveCmd(), imagesScanCmd())
	return cmd
}

func imagesListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List catalog entries and local images",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runImagesList()
		},
	}
}

func runImagesList() error {
	ui.Heading("Catalog")
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tLOCAL\tDESCRIPTION")
	for _, e := range catalog.All() {
		local := "-"
		if _, err := os.Stat(filepath.Join(cfg.ImagesDir, e.LocalName)); err == nil {
			local = "present"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", e.ID, local, e.Description)
	}
	tw.Flush()

	fmt.Println()
	ui.Heading(fmt.Sprintf("Local images in %s", cfg.ImagesDir))
	locals, err := images.ListLocal(cfg.ImagesDir)
	if err != nil {
		return err
	}
	if len(locals) == 0 {
		fmt.Println("  (none)")
		return nil
	}
	tw2 := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw2, "FILE\tSIZE\tMODIFIED")
	for _, l := range locals {
		fmt.Fprintf(tw2, "%s\t%s\t%s\n",
			filepath.Base(l.Path),
			humanSize(l.Size),
			l.ModTime.Format("2006-01-02 15:04"))
	}
	return tw2.Flush()
}

func imagesPullCmd() *cobra.Command {
	var url string
	cmd := &cobra.Command{
		Use:   "pull [<catalog-id>]",
		Short: "Download an image from the catalog, or from a custom URL with --url",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := os.MkdirAll(cfg.ImagesDir, 0o755); err != nil {
				return err
			}
			if url != "" {
				ui.Info("Downloading %s (unverified)", url)
				p, err := images.PullURL(url, cfg.ImagesDir, os.Stdout)
				if err != nil {
					return err
				}
				ui.Success("saved %s", p)
				return nil
			}
			if len(args) != 1 {
				return fmt.Errorf("specify a catalog ID or --url <URL>")
			}
			e := catalog.Find(args[0])
			if e == nil {
				return fmt.Errorf("unknown catalog ID: %s", args[0])
			}
			ui.Info("Downloading %s (%s)", e.ID, e.ImageURL)
			ui.Info("Expected checksum source: %s", e.ChecksumURL)
			p, err := images.PullCatalog(e, cfg.ImagesDir, os.Stdout)
			if err != nil {
				return err
			}
			ui.Success("verified and saved %s", p)
			return nil
		},
	}
	cmd.Flags().StringVar(&url, "url", "", "Download from a custom URL instead of the catalog")
	return cmd
}

func imagesRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "remove <file-or-id>",
		Aliases: []string{"rm"},
		Short:   "Delete a local image (by filename or catalog ID)",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := args[0]
			if e := catalog.Find(target); e != nil {
				target = e.LocalName
			}
			full := target
			if !filepath.IsAbs(full) {
				full = filepath.Join(cfg.ImagesDir, target)
			}
			if _, err := os.Stat(full); err != nil {
				return fmt.Errorf("not found: %s", full)
			}
			if err := images.Remove(full); err != nil {
				return err
			}
			ui.Success("removed %s", full)
			return nil
		},
	}
}

func humanSize(b int64) string {
	const (
		kb = 1 << 10
		mb = 1 << 20
		gb = 1 << 30
	)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.2f GiB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.1f MiB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.1f KiB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
