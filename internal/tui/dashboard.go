package tui

import (
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/table"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/chrisbliss18/vmyard/internal/config"
	"github.com/chrisbliss18/vmyard/internal/libvirtx"
	"github.com/chrisbliss18/vmyard/internal/meta"
	"github.com/chrisbliss18/vmyard/internal/zfs"
)

// withSudo runs `sudo -v` interactively (suspending the TUI) when the sudo
// cache is stale, then dispatches action. Without this, sudo's password
// prompt fights the TUI for stdin and the user sees a ghost prompt that
// can't accept input — typically discovered when destroy succeeds at the
// libvirt level but the zvol survives because zfs destroy never got a
// password.
func withSudo(action tea.Cmd) tea.Cmd {
	if exec.Command("sudo", "-n", "true").Run() == nil {
		return action
	}
	return tea.Sequence(
		tea.ExecProcess(exec.Command("sudo", "-v"), func(err error) tea.Msg {
			if err != nil {
				return actionDoneMsg{err: fmt.Errorf("sudo authentication failed: %w", err)}
			}
			return nil
		}),
		action,
	)
}

type dashMode int

const (
	dashList dashMode = iota
	dashConfirmDestroy
	dashHelp
)

type vmRow struct {
	Name  string
	State string
	MAC   string
	IP    string
	Image string
}

// --- messages ---

type refreshMsg struct{}
type vmsLoadedMsg struct {
	rows []vmRow
	err  error
}
type actionDoneMsg struct {
	ok  string
	err error
}

// Dashboard is the VM list / command screen.
type Dashboard struct {
	cfg    *config.Config
	table  table.Model
	mode   dashMode
	status string
	errMsg string
	width  int
	height int
	rows   []vmRow
}

func NewDashboard(cfg *config.Config) *Dashboard {
	columns := []table.Column{
		{Title: "NAME", Width: 22},
		{Title: "STATE", Width: 12},
		{Title: "MAC", Width: 19},
		{Title: "IP", Width: 18},
		{Title: "IMAGE", Width: 16},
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

	return &Dashboard{cfg: cfg, table: t, mode: dashList}
}

func (d *Dashboard) Init() tea.Cmd {
	return tea.Batch(loadVMs(), tickEvery())
}

func loadVMs() tea.Cmd {
	return func() tea.Msg {
		names, err := libvirtx.ListAll()
		if err != nil {
			return vmsLoadedMsg{err: err}
		}
		rows := make([]vmRow, 0, len(names))
		for _, n := range names {
			state, _ := libvirtx.State(n)
			row := vmRow{Name: n, State: string(state)}
			if ifs, err := libvirtx.IfList(n); err == nil && len(ifs) > 0 {
				row.MAC = ifs[0].MAC
			}
			if entries, _, err := libvirtx.IfAddrs(n); err == nil && len(entries) > 0 {
				row.IP = libvirtx.PreferredAddr(entries)
			}
			if info, _ := meta.Load(n); info != nil {
				row.Image = info.Image
			}
			rows = append(rows, row)
		}
		return vmsLoadedMsg{rows: rows}
	}
}

func tickEvery() tea.Cmd {
	return tea.Tick(5*time.Second, func(time.Time) tea.Msg { return refreshMsg{} })
}

func (d *Dashboard) Update(msg tea.Msg) (*Dashboard, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		d.width = msg.Width
		d.height = msg.Height
		d.table.SetHeight(max(6, msg.Height-8))
		return d, nil

	case refreshMsg:
		return d, tea.Batch(loadVMs(), tickEvery())

	case vmsLoadedMsg:
		if msg.err != nil {
			d.errMsg = msg.err.Error()
			return d, nil
		}
		d.errMsg = ""
		d.rows = msg.rows
		d.table.SetRows(toTableRows(msg.rows))
		return d, nil

	case actionDoneMsg:
		if msg.err != nil {
			d.errMsg = msg.err.Error()
			d.status = ""
		} else {
			d.status = msg.ok
			d.errMsg = ""
		}
		return d, loadVMs()

	case tea.KeyMsg:
		return d.handleKey(msg)
	}

	var cmd tea.Cmd
	d.table, cmd = d.table.Update(msg)
	return d, cmd
}

func (d *Dashboard) handleKey(k tea.KeyMsg) (*Dashboard, tea.Cmd) {
	if d.mode == dashHelp {
		d.mode = dashList
		return d, nil
	}
	if d.mode == dashConfirmDestroy {
		switch k.String() {
		case "y", "Y":
			name := d.selected()
			d.mode = dashList
			return d, withSudo(doDestroy(d.cfg, name))
		case "n", "N", "esc", "q":
			d.mode = dashList
			d.status = "destroy cancelled"
			return d, nil
		}
		return d, nil
	}

	switch k.String() {
	case "q", "ctrl+c":
		return d, tea.Quit
	case "?":
		d.mode = dashHelp
		return d, nil
	case "R":
		return d, loadVMs()
	case "n":
		return d, switchTo(screenCreate)
	case "i":
		return d, switchTo(screenImages)
	case "s":
		if name := d.selected(); name != "" {
			return d, doStart(name)
		}
	case "S":
		if name := d.selected(); name != "" {
			return d, doShutdown(name)
		}
	case "F":
		if name := d.selected(); name != "" {
			return d, doForceStop(name)
		}
	case "r":
		if name := d.selected(); name != "" {
			return d, doRestart(name)
		}
	case "p":
		if name := d.selected(); name != "" {
			return d, withSudo(doSnapshot(d.cfg, name))
		}
	case "d":
		if d.selected() != "" {
			d.mode = dashConfirmDestroy
		}
		return d, nil
	}

	var cmd tea.Cmd
	d.table, cmd = d.table.Update(k)
	return d, cmd
}

func (d *Dashboard) selected() string {
	row := d.table.SelectedRow()
	if len(row) == 0 {
		return ""
	}
	return row[0]
}

func (d *Dashboard) View() string {
	header := titleStyle.Render("vmyard") + dimStyle.Render("  •  interactive dashboard")
	body := d.table.View()

	var status string
	switch {
	case d.errMsg != "":
		status = errorStyle.Render("✗ " + d.errMsg)
	case d.status != "":
		status = successStyle.Render("✓ " + d.status)
	default:
		status = dimStyle.Render("press ? for help")
	}

	hints := dimStyle.Render(
		"n:new  i:images  s:start  S:shutdown  F:force  r:restart  p:snap  d:destroy  R:refresh  ?:help  q:quit")

	main := lipgloss.JoinVertical(lipgloss.Left, header, "", body, "", status, hints)

	if d.mode == dashHelp {
		return overlay(main, helpText(), d.width, d.height)
	}
	if d.mode == dashConfirmDestroy {
		msg := fmt.Sprintf("Destroy %q?  This undefines the domain AND deletes its zvol + seed ISO.\n(y to confirm, n/esc to cancel)",
			d.selected())
		return overlay(main, modalStyle.Render(msg), d.width, d.height)
	}
	return main
}

func overlay(base, top string, w, h int) string {
	pad := lipgloss.NewStyle().Padding(1, 2)
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, pad.Render(top), lipgloss.WithWhitespaceChars(" "))
}

func helpText() string {
	lines := []string{
		titleStyle.Render("vmyard dashboard — keys"),
		"",
		"  ↑/↓  or  j/k      move selection",
		"  n                 new VM (create wizard)",
		"  i                 images screen",
		"  s                 start selected VM",
		"  S                 graceful shutdown",
		"  F                 force stop (virsh destroy)",
		"  r                 restart (virsh reboot)",
		"  p                 take ZFS snapshot (auto-named)",
		"  d                 destroy (undefine + delete zvol)",
		"  R                 manual refresh",
		"  ?                 this help",
		"  q  /  ctrl-c      quit",
		"",
		dimStyle.Render("(dashboard auto-refreshes every 5 seconds)"),
		"",
		dimStyle.Render("press any key to close"),
	}
	return modalStyle.Render(strings.Join(lines, "\n"))
}

func toTableRows(vms []vmRow) []table.Row {
	out := make([]table.Row, 0, len(vms))
	for _, v := range vms {
		out = append(out, table.Row{v.Name, v.State, dashIfEmpty(v.MAC), dashIfEmpty(v.IP), dashIfEmpty(v.Image)})
	}
	return out
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// --- action commands (run from dashboard, stay in TUI) ---

func doStart(name string) tea.Cmd {
	return func() tea.Msg {
		if err := libvirtx.Start(name); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{ok: "started " + name}
	}
}

func doShutdown(name string) tea.Cmd {
	return func() tea.Msg {
		if err := libvirtx.Shutdown(name); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{ok: "shutdown requested for " + name}
	}
}

func doForceStop(name string) tea.Cmd {
	return func() tea.Msg {
		if err := libvirtx.Destroy(name); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{ok: "force-stopped " + name}
	}
}

func doRestart(name string) tea.Cmd {
	return func() tea.Msg {
		if err := libvirtx.Reboot(name); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{ok: "reboot requested for " + name}
	}
}

func doSnapshot(cfg *config.Config, name string) tea.Cmd {
	return func() tea.Msg {
		snap := "snap-" + time.Now().UTC().Format("20060102-150405")
		dataset := cfg.ZvolParent + "/" + name
		if err := zfs.Snapshot(dataset, snap); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{ok: fmt.Sprintf("ZFS snapshot %s@%s created", dataset, snap)}
	}
}

func doDestroy(cfg *config.Config, name string) tea.Cmd {
	return func() tea.Msg {
		_ = libvirtx.Destroy(name)
		if err := libvirtx.Undefine(name); err != nil {
			return actionDoneMsg{err: err}
		}
		dataset := cfg.ZvolParent + "/" + name
		if zfs.Exists(dataset) {
			if err := zfs.DestroyRecursive(dataset); err != nil {
				return actionDoneMsg{ok: "undefined " + name + " (zvol destroy failed: " + err.Error() + ")"}
			}
		}
		seed := cfg.SeedDir + "/" + name + "-seed.iso"
		_ = removeIfExists(seed)
		return actionDoneMsg{ok: "destroyed " + name}
	}
}
