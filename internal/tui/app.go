package tui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/chrisbliss18/vmyard/internal/config"
)

type screen int

const (
	screenDashboard screen = iota
	screenImages
	screenCreate
)

// PendingAction represents a subprocess request from within the TUI.
// When set, the TUI quits and the caller is expected to run
// `vmyard` with these args before re-launching the TUI.
type PendingAction struct {
	Args []string
}

// --- router messages ---

type switchScreenMsg struct{ target screen }
type pendingActionMsg struct{ args []string }

func switchTo(s screen) tea.Cmd {
	return func() tea.Msg { return switchScreenMsg{target: s} }
}

func runPending(args []string) tea.Cmd {
	return func() tea.Msg { return pendingActionMsg{args: args} }
}

// App is the root bubbletea model. It routes to exactly one active sub-screen.
type App struct {
	cfg     *config.Config
	active  screen
	dash    *Dashboard
	imgs    *ImagesScreen
	create  *CreateScreen
	pending *PendingAction
	width   int
	height  int
}

func NewApp(cfg *config.Config) *App {
	return &App{
		cfg:    cfg,
		active: screenDashboard,
		dash:   NewDashboard(cfg),
		imgs:   NewImagesScreen(cfg),
		create: NewCreateScreen(cfg),
	}
}

func (a *App) Init() tea.Cmd {
	return a.dash.Init()
}

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = m.Width
		a.height = m.Height
		// Forward to every screen so all are sized when switched-to.
		var cmds []tea.Cmd
		d, c := a.dash.Update(m)
		a.dash = d
		cmds = append(cmds, c)
		i, c := a.imgs.Update(m)
		a.imgs = i
		cmds = append(cmds, c)
		cr, c := a.create.Update(m)
		a.create = cr
		cmds = append(cmds, c)
		return a, tea.Batch(cmds...)

	case switchScreenMsg:
		a.active = m.target
		switch m.target {
		case screenImages:
			return a, a.imgs.Init()
		case screenCreate:
			return a, a.create.Init()
		case screenDashboard:
			return a, a.dash.Init()
		}

	case pendingActionMsg:
		args := make([]string, len(m.args))
		copy(args, m.args)
		a.pending = &PendingAction{Args: args}
		return a, tea.Quit
	}

	// Delegate everything else to the active screen.
	switch a.active {
	case screenDashboard:
		d, cmd := a.dash.Update(msg)
		a.dash = d
		return a, cmd
	case screenImages:
		i, cmd := a.imgs.Update(msg)
		a.imgs = i
		return a, cmd
	case screenCreate:
		c, cmd := a.create.Update(msg)
		a.create = c
		return a, cmd
	}
	return a, nil
}

func (a *App) View() string {
	switch a.active {
	case screenImages:
		return a.imgs.View()
	case screenCreate:
		return a.create.View()
	default:
		return a.dash.View()
	}
}

// Run launches the TUI and returns any pending action requested by a
// sub-screen (e.g. `vmyard create ...` or `vmyard images pull ...`).
// Returns nil, nil on a clean quit.
func Run(cfg *config.Config) (*PendingAction, error) {
	app := NewApp(cfg)
	p := tea.NewProgram(app, tea.WithAltScreen())
	final, err := p.Run()
	if err != nil {
		return nil, err
	}
	if fa, ok := final.(*App); ok {
		return fa.pending, nil
	}
	return nil, nil
}
