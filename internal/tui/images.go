package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/chrisbliss18/vmyard/internal/catalog"
	"github.com/chrisbliss18/vmyard/internal/config"
	"github.com/chrisbliss18/vmyard/internal/images"
)

type imgMode int

const (
	imgList imgMode = iota
	imgConfirmRemove
	imgURLPrompt
)

type imgRow struct {
	Kind        string // "catalog" | "local"
	ID          string // catalog id, or filename for local-only
	Present     bool
	LocalPath   string // populated if a file exists
	Description string
}

type imagesLoadedMsg struct {
	rows []imgRow
	err  error
}
type imgActionDoneMsg struct {
	ok  string
	err error
}

type ImagesScreen struct {
	cfg    *config.Config
	table  table.Model
	input  textinput.Model
	mode   imgMode
	rows   []imgRow
	status string
	errMsg string
	width  int
	height int
}

func NewImagesScreen(cfg *config.Config) *ImagesScreen {
	columns := []table.Column{
		{Title: "KIND", Width: 10},
		{Title: "ID / FILE", Width: 38},
		{Title: "LOCAL", Width: 10},
		{Title: "DESCRIPTION", Width: 42},
	}
	t := table.New(
		table.WithColumns(columns),
		table.WithFocused(true),
		table.WithHeight(16),
	)
	s := table.DefaultStyles()
	s.Header = s.Header.
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color("240")).
		BorderBottom(true).
		Bold(true)
	s.Selected = s.Selected.
		Foreground(lipgloss.Color("0")).
		Background(lipgloss.Color("14")).
		Bold(true)
	t.SetStyles(s)

	ti := textinput.New()
	ti.Placeholder = "https://example.com/your-image.qcow2"
	ti.Prompt = "URL: "
	ti.CharLimit = 2048
	ti.Width = 60

	return &ImagesScreen{cfg: cfg, table: t, input: ti, mode: imgList}
}

func (s *ImagesScreen) Init() tea.Cmd {
	return loadImages(s.cfg)
}

func loadImages(cfg *config.Config) tea.Cmd {
	return func() tea.Msg {
		var rows []imgRow

		// Catalog entries
		for _, e := range catalog.All() {
			local := filepath.Join(cfg.ImagesDir, e.LocalName)
			present := false
			if _, err := os.Stat(local); err == nil {
				present = true
			}
			rows = append(rows, imgRow{
				Kind:        "catalog",
				ID:          e.ID,
				Present:     present,
				LocalPath:   ifPresent(present, local),
				Description: e.Description,
			})
		}

		// Local-only files (not matching any catalog LocalName)
		known := map[string]bool{}
		for _, e := range catalog.All() {
			known[e.LocalName] = true
		}
		locals, err := images.ListLocal(cfg.ImagesDir)
		if err != nil {
			return imagesLoadedMsg{err: err}
		}
		for _, l := range locals {
			name := filepath.Base(l.Path)
			if known[name] {
				continue
			}
			rows = append(rows, imgRow{
				Kind:        "local",
				ID:          name,
				Present:     true,
				LocalPath:   l.Path,
				Description: humanBytes(l.Size),
			})
		}
		return imagesLoadedMsg{rows: rows}
	}
}

func ifPresent(ok bool, path string) string {
	if ok {
		return path
	}
	return ""
}

func (s *ImagesScreen) Update(msg tea.Msg) (*ImagesScreen, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		s.width = m.Width
		s.height = m.Height
		s.table.SetHeight(max(6, m.Height-8))
		return s, nil

	case imagesLoadedMsg:
		if m.err != nil {
			s.errMsg = m.err.Error()
			return s, nil
		}
		s.errMsg = ""
		s.rows = m.rows
		s.table.SetRows(toImageTableRows(m.rows))
		return s, nil

	case imgActionDoneMsg:
		if m.err != nil {
			s.errMsg = m.err.Error()
			s.status = ""
		} else {
			s.status = m.ok
			s.errMsg = ""
		}
		return s, loadImages(s.cfg)

	case tea.KeyMsg:
		return s.handleKey(m)
	}

	if s.mode == imgURLPrompt {
		var cmd tea.Cmd
		s.input, cmd = s.input.Update(msg)
		return s, cmd
	}
	var cmd tea.Cmd
	s.table, cmd = s.table.Update(msg)
	return s, cmd
}

func (s *ImagesScreen) handleKey(k tea.KeyMsg) (*ImagesScreen, tea.Cmd) {
	switch s.mode {
	case imgConfirmRemove:
		switch k.String() {
		case "y", "Y":
			s.mode = imgList
			row := s.selectedRow()
			if row == nil || row.LocalPath == "" {
				return s, nil
			}
			path := row.LocalPath
			return s, func() tea.Msg {
				if err := os.Remove(path); err != nil {
					return imgActionDoneMsg{err: err}
				}
				return imgActionDoneMsg{ok: "removed " + path}
			}
		case "n", "N", "esc":
			s.mode = imgList
			return s, nil
		}
		return s, nil

	case imgURLPrompt:
		switch k.Type {
		case tea.KeyEnter:
			url := strings.TrimSpace(s.input.Value())
			s.mode = imgList
			s.input.SetValue("")
			if url == "" {
				return s, nil
			}
			return s, runPending([]string{"images", "pull", "--url", url})
		case tea.KeyEsc:
			s.mode = imgList
			s.input.SetValue("")
			return s, nil
		}
		var cmd tea.Cmd
		s.input, cmd = s.input.Update(k)
		return s, cmd
	}

	switch k.String() {
	case "esc":
		return s, switchTo(screenDashboard)
	case "q", "ctrl+c":
		return s, tea.Quit
	case "R":
		return s, loadImages(s.cfg)
	case "p":
		row := s.selectedRow()
		if row == nil || row.Kind != "catalog" {
			s.errMsg = "select a catalog row to pull"
			return s, nil
		}
		return s, runPending([]string{"images", "pull", row.ID})
	case "P":
		s.mode = imgURLPrompt
		s.input.Focus()
		return s, textinput.Blink
	case "S":
		return s, runPending([]string{"images", "scan"})
	case "x":
		row := s.selectedRow()
		if row == nil || !row.Present {
			s.errMsg = "nothing to remove on this row"
			return s, nil
		}
		s.mode = imgConfirmRemove
		return s, nil
	}

	var cmd tea.Cmd
	s.table, cmd = s.table.Update(k)
	return s, cmd
}

func (s *ImagesScreen) selectedRow() *imgRow {
	sel := s.table.SelectedRow()
	if len(sel) == 0 {
		return nil
	}
	id := sel[1]
	for i := range s.rows {
		if s.rows[i].ID == id {
			return &s.rows[i]
		}
	}
	return nil
}

func (s *ImagesScreen) View() string {
	header := titleStyle.Render("vmyard") + dimStyle.Render("  •  images")
	body := s.table.View()

	var status string
	switch {
	case s.errMsg != "":
		status = errorStyle.Render("✗ " + s.errMsg)
	case s.status != "":
		status = successStyle.Render("✓ " + s.status)
	default:
		status = dimStyle.Render("")
	}

	hints := dimStyle.Render("p:pull catalog  P:pull URL  S:scan sources  x:remove local  R:refresh  esc:back  q:quit")

	main := lipgloss.JoinVertical(lipgloss.Left, header, "", body, "", status, hints)

	switch s.mode {
	case imgConfirmRemove:
		row := s.selectedRow()
		if row == nil {
			return main
		}
		msg := fmt.Sprintf("Remove local image file?\n\n  %s\n\n(y to confirm, n/esc to cancel)", row.LocalPath)
		return overlay(main, modalStyle.Render(msg), s.width, s.height)
	case imgURLPrompt:
		prompt := lipgloss.JoinVertical(lipgloss.Left,
			titleStyle.Render("Pull from URL"),
			"",
			s.input.View(),
			"",
			dimStyle.Render("enter: pull   esc: cancel"))
		return overlay(main, modalStyle.Render(prompt), s.width, s.height)
	}
	return main
}

func toImageTableRows(rows []imgRow) []table.Row {
	out := make([]table.Row, 0, len(rows))
	for _, r := range rows {
		local := "-"
		if r.Present {
			local = "present"
		} else {
			local = "missing"
		}
		desc := r.Description
		if len(desc) > 42 {
			desc = desc[:39] + "..."
		}
		out = append(out, table.Row{r.Kind, r.ID, local, desc})
	}
	return out
}

func humanBytes(b int64) string {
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
