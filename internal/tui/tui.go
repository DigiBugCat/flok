package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/DigiBugCat/flok/internal/config"
	"github.com/DigiBugCat/flok/internal/hub"
	"github.com/DigiBugCat/flok/internal/mutagen"
	"github.com/DigiBugCat/flok/internal/paths"
)

// Run launches the interactive TUI. It blocks until the user quits.
func Run() error {
	p := tea.NewProgram(initialModel(), tea.WithAltScreen())
	_, err := p.Run()
	return err
}

type loadState int

const (
	stateLoading loadState = iota
	stateLoaded
	stateError
	stateNoHub
)

type bundleView struct {
	Name  string
	Paths []pathView
}

type pathView struct {
	Tilde   string
	Session string
	Synced  bool
}

type rowKind int

const (
	rowBundle rowKind = iota
	rowPath
	rowEmpty // "(no paths)" hint under an expanded empty bundle
)

type row struct {
	kind     rowKind
	bundleIx int
	pathIx   int
}

type model struct {
	state    loadState
	err      error
	hubAddr  string
	hubName  string
	bundles  []bundleView
	expanded map[string]bool
	rows     []row
	cursor   int
	width    int
	height   int

	hubInput        textinput.Model
	hubSubmitting   bool   // true while pinging the candidate hub
	hubSetupErr     string // last failure message from hub setup
	hubSetupAuth    bool   // last failure was an auth/key error
	hubSetupAddr    string // address that triggered the last failure
}

func initialModel() model {
	ti := textinput.New()
	ti.Placeholder = "you@homemac"
	ti.CharLimit = 128
	ti.Width = 32
	ti.Prompt = "› "
	ti.Focus()
	return model{
		state:    stateLoading,
		expanded: map[string]bool{},
		hubInput: ti,
	}
}

// ---- Messages ----

type loadedMsg struct {
	hub     string
	hubName string
	bundles []bundleView
}

type errMsg struct{ err error }

type noHubMsg struct{}

type hubSetDoneMsg struct{}

type hubSetFailedMsg struct {
	err    error
	isAuth bool
	addr   string
}

// ---- Commands ----

func loadCmd() tea.Msg {
	cfg, err := config.Load()
	if err != nil {
		return errMsg{err}
	}
	if cfg.Hub == "" {
		return noHubMsg{}
	}

	sessions, err := mutagen.List()
	if err != nil {
		return errMsg{fmt.Errorf("mutagen: %w", err)}
	}
	syncedSessions := map[string]bool{}
	for _, s := range sessions {
		syncedSessions[s.Name] = true
	}

	h := hub.New(cfg.Hub)
	names, err := h.ListBundles()
	if err != nil {
		return errMsg{fmt.Errorf("hub: %w", err)}
	}
	sort.Strings(names)

	out := make([]bundleView, 0, len(names))
	for _, n := range names {
		entries, err := h.ListPaths(n)
		if err != nil {
			return errMsg{fmt.Errorf("hub: list paths %s: %w", n, err)}
		}
		bv := bundleView{Name: n}
		for _, e := range entries {
			session := paths.SessionName(n, e.TildePath)
			bv.Paths = append(bv.Paths, pathView{
				Tilde:   e.TildePath,
				Session: session,
				Synced:  syncedSessions[session],
			})
		}
		out = append(out, bv)
	}
	return loadedMsg{hub: cfg.Hub, hubName: cfg.HubName, bundles: out}
}

// pingHubCmd verifies SSH connectivity to addr and saves it as the hub on
// success. Stays in-process — no terminal hand-off, so the TUI keeps owning
// the screen. Key-based auth must already work; if it doesn't, the failure
// message tells the user how to fix it.
func pingHubCmd(addr string) tea.Cmd {
	return func() tea.Msg {
		h := hub.New(addr)
		if err := h.Ping(); err != nil {
			return hubSetFailedMsg{err: err, isAuth: looksLikeAuthError(err), addr: addr}
		}
		cfg, err := config.Load()
		if err != nil {
			return hubSetFailedMsg{err: err, addr: addr}
		}
		cfg.Hub = addr
		cfg.HubName, _ = h.Hostname() // best-effort
		if err := config.Save(cfg); err != nil {
			return hubSetFailedMsg{err: err, addr: addr}
		}
		return hubSetDoneMsg{}
	}
}

func looksLikeAuthError(err error) bool {
	msg := err.Error()
	for _, marker := range []string{"Permission denied", "publickey", "password", "authentication failed"} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// ---- tea.Model ----

func (m model) Init() tea.Cmd {
	return tea.Batch(loadCmd, textinput.Blink)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case loadedMsg:
		m.state = stateLoaded
		m.hubAddr = msg.hub
		m.hubName = msg.hubName
		m.bundles = msg.bundles
		m.rebuildRows()
		if m.cursor >= len(m.rows) {
			m.cursor = max(0, len(m.rows)-1)
		}
		return m, nil

	case noHubMsg:
		m.state = stateNoHub
		m.hubInput.Focus()
		return m, textinput.Blink

	case errMsg:
		m.state = stateError
		m.err = msg.err
		return m, nil

	case hubSetDoneMsg:
		m.hubSubmitting = false
		m.hubSetupErr = ""
		m.state = stateLoading
		return m, loadCmd

	case hubSetFailedMsg:
		m.hubSubmitting = false
		m.hubSetupErr = msg.err.Error()
		m.hubSetupAuth = msg.isAuth
		m.hubSetupAddr = msg.addr
		m.hubInput.Focus()
		return m, textinput.Blink

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.state == stateNoHub {
		return m.handleNoHubKey(msg)
	}
	switch msg.String() {
	case "q", "esc", "ctrl+c":
		return m, tea.Quit
	case "r":
		if m.state != stateLoading {
			m.state = stateLoading
			return m, loadCmd
		}
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.rows)-1 {
			m.cursor++
		}
	case "g":
		m.cursor = 0
	case "G":
		m.cursor = max(0, len(m.rows)-1)
	case "enter", " ", "right", "l":
		m.expandCursor(true)
	case "left", "h":
		m.expandCursor(false)
	case "tab":
		m.toggleCursor()
	case "E":
		for _, b := range m.bundles {
			m.expanded[b.Name] = true
		}
		m.rebuildRows()
	case "C":
		m.expanded = map[string]bool{}
		m.rebuildRows()
	}
	return m, nil
}

func (m model) handleNoHubKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc":
		return m, tea.Quit
	case "enter":
		addr := strings.TrimSpace(m.hubInput.Value())
		if addr == "" || m.hubSubmitting {
			return m, nil
		}
		m.hubSubmitting = true
		m.hubSetupErr = ""
		m.hubSetupAuth = false
		return m, pingHubCmd(addr)
	}
	var cmd tea.Cmd
	m.hubInput, cmd = m.hubInput.Update(msg)
	return m, cmd
}

// expandCursor expands (open=true) or collapses (open=false) the bundle at the cursor.
// If the cursor is on a path row, the operation acts on the parent bundle.
func (m *model) expandCursor(open bool) {
	if len(m.rows) == 0 {
		return
	}
	r := m.rows[m.cursor]
	if r.kind != rowBundle && r.kind != rowEmpty && r.kind != rowPath {
		return
	}
	bundle := m.bundles[r.bundleIx]
	// Collapsing while on a child row should move the cursor to the bundle header.
	if !open && r.kind != rowBundle {
		m.cursor = m.findBundleRow(r.bundleIx)
	}
	m.expanded[bundle.Name] = open
	m.rebuildRows()
}

func (m *model) toggleCursor() {
	if len(m.rows) == 0 {
		return
	}
	r := m.rows[m.cursor]
	bundle := m.bundles[r.bundleIx]
	m.expanded[bundle.Name] = !m.expanded[bundle.Name]
	if !m.expanded[bundle.Name] && r.kind != rowBundle {
		m.cursor = m.findBundleRow(r.bundleIx)
	}
	m.rebuildRows()
}

func (m model) findBundleRow(bundleIx int) int {
	for i, r := range m.rows {
		if r.kind == rowBundle && r.bundleIx == bundleIx {
			return i
		}
	}
	return 0
}

func (m *model) rebuildRows() {
	rows := make([]row, 0, len(m.bundles)*2)
	for bi, b := range m.bundles {
		rows = append(rows, row{kind: rowBundle, bundleIx: bi})
		if !m.expanded[b.Name] {
			continue
		}
		if len(b.Paths) == 0 {
			rows = append(rows, row{kind: rowEmpty, bundleIx: bi})
			continue
		}
		for pi := range b.Paths {
			rows = append(rows, row{kind: rowPath, bundleIx: bi, pathIx: pi})
		}
	}
	m.rows = rows
}

// ---- Styles ----

var (
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#FAFAFA")).
			Background(lipgloss.Color("#7D56F4")).
			Padding(0, 1)

	hubLabelStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#9CA3AF"))
	hubStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#A78BFA")).Bold(true)

	bundleNameStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#7DD3FC")).Bold(true)
	bundleNameSelStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#1F2937")).Background(lipgloss.Color("#7DD3FC")).Bold(true)
	countStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280"))
	caretStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("#A78BFA"))

	pathStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#E5E7EB"))
	pathSelStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#1F2937")).Background(lipgloss.Color("#E5E7EB"))

	syncedGlyph   = lipgloss.NewStyle().Foreground(lipgloss.Color("#34D399")).Bold(true).Render("●")
	unsyncedGlyph = lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280")).Render("○")
	syncedLabel   = lipgloss.NewStyle().Foreground(lipgloss.Color("#34D399")).Render("synced")
	unsyncedLabel = lipgloss.NewStyle().Foreground(lipgloss.Color("#9CA3AF")).Render("not here")

	mutedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280")).Italic(true)
	errStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#F87171")).Bold(true)
	helpStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280"))
	keyStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#A78BFA")).Bold(true)

	cardStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#7D56F4")).
			Padding(1, 2)
)

// ---- View ----

func (m model) View() string {
	var b strings.Builder
	b.WriteString(m.headerView())
	b.WriteString("\n\n")
	b.WriteString(m.bodyView())
	b.WriteString("\n\n")
	b.WriteString(m.footerView())
	return b.String()
}

func (m model) headerView() string {
	title := titleStyle.Render("flok")
	right := ""
	switch m.state {
	case stateLoading:
		right = hubLabelStyle.Render("loading…")
	case stateNoHub:
		right = errStyle.Render("no hub configured")
	case stateError:
		right = errStyle.Render("error")
	case stateLoaded:
		right = hubLabelStyle.Render("hub ") + hubStyle.Render(hub.DisplayName(m.hubAddr, m.hubName))
	}
	return lipgloss.JoinHorizontal(lipgloss.Center, title, "  ", right)
}

func (m model) bodyView() string {
	switch m.state {
	case stateLoading:
		return mutedStyle.Render("loading bundles from hub…")
	case stateNoHub:
		lines := []string{
			"Configure a hub to get started.",
			"",
			helpStyle.Render("SSH-reachable host that will hold canonical bundle copies."),
			"",
			m.hubInput.View(),
		}
		if m.hubSubmitting {
			lines = append(lines, "", mutedStyle.Render("connecting to "+m.hubInput.Value()+"…"))
		} else if m.hubSetupErr != "" {
			lines = append(lines, "", errStyle.Render("✗ ")+m.hubSetupErr)
			if m.hubSetupAuth && m.hubSetupAddr != "" {
				lines = append(lines,
					"",
					helpStyle.Render("Set up key auth from a terminal, then retry:"),
					"  "+keyStyle.Render("ssh-copy-id "+m.hubSetupAddr),
				)
			}
		}
		return cardStyle.Render(strings.Join(lines, "\n"))
	case stateError:
		return cardStyle.
			BorderForeground(lipgloss.Color("#F87171")).
			Render(errStyle.Render("✗ ") + m.err.Error())
	}

	if len(m.bundles) == 0 {
		msg := mutedStyle.Render("No bundles on the hub yet.") + "\n\n" +
			helpStyle.Render("Create one: ") + keyStyle.Render("flok new <name>")
		return cardStyle.Render(msg)
	}

	start, end := m.visibleWindow()
	var sb strings.Builder
	if start > 0 {
		sb.WriteString(mutedStyle.Render(fmt.Sprintf("  ↑ %d more", start)))
		sb.WriteString("\n")
	}
	for i := start; i < end; i++ {
		sel := i == m.cursor
		sb.WriteString(m.renderRow(m.rows[i], sel))
		if i < end-1 {
			sb.WriteString("\n")
		}
	}
	if end < len(m.rows) {
		sb.WriteString("\n")
		sb.WriteString(mutedStyle.Render(fmt.Sprintf("  ↓ %d more", len(m.rows)-end)))
	}
	return sb.String()
}

// visibleWindow returns the [start, end) row indices to render, keeping the
// cursor in view and leaving room for the header and footer chrome.
func (m model) visibleWindow() (int, int) {
	// chrome: 1 title + 1 blank + 1 separator + 1 hints + 1 blank ≈ 5 lines,
	// plus a one-line "↑/↓ N more" indicator on either side.
	const chrome = 7
	avail := m.height - chrome
	if avail <= 0 || m.height == 0 {
		// Height not known yet; render everything and let the terminal scroll.
		return 0, len(m.rows)
	}
	if len(m.rows) <= avail {
		return 0, len(m.rows)
	}
	start := m.cursor - avail/2
	if start < 0 {
		start = 0
	}
	end := start + avail
	if end > len(m.rows) {
		end = len(m.rows)
		start = end - avail
	}
	return start, end
}

func (m model) renderRow(r row, selected bool) string {
	switch r.kind {
	case rowBundle:
		bv := m.bundles[r.bundleIx]
		open := m.expanded[bv.Name]
		caret := "▸"
		if open {
			caret = "▾"
		}
		name := bv.Name
		count := fmt.Sprintf(" %d path%s", len(bv.Paths), plural(len(bv.Paths)))
		// Count of paths synced here
		synced := 0
		for _, p := range bv.Paths {
			if p.Synced {
				synced++
			}
		}
		summary := ""
		if len(bv.Paths) > 0 {
			summary = fmt.Sprintf("  %s %d/%d here", syncedGlyph, synced, len(bv.Paths))
		}
		caretRendered := caretStyle.Render(caret)
		var nameRendered string
		if selected {
			nameRendered = bundleNameSelStyle.Render(" " + name + " ")
		} else {
			nameRendered = bundleNameStyle.Render(name)
		}
		return caretRendered + " " + nameRendered + countStyle.Render(count) + summary

	case rowPath:
		bv := m.bundles[r.bundleIx]
		p := bv.Paths[r.pathIx]
		glyph := unsyncedGlyph
		label := unsyncedLabel
		if p.Synced {
			glyph = syncedGlyph
			label = syncedLabel
		}
		indent := "   "
		var pathRendered string
		if selected {
			pathRendered = pathSelStyle.Render(" " + p.Tilde + " ")
		} else {
			pathRendered = pathStyle.Render(p.Tilde)
		}
		return indent + glyph + " " + pathRendered + "  " + label

	case rowEmpty:
		return "   " + mutedStyle.Render("(no paths in this bundle)")
	}
	return ""
}

func (m model) footerView() string {
	var hints []struct{ key, desc string }
	switch m.state {
	case stateNoHub:
		hints = []struct{ key, desc string }{
			{"⏎", "connect"},
			{"esc", "quit"},
		}
	default:
		hints = []struct{ key, desc string }{
			{"↑↓", "move"},
			{"⏎", "expand"},
			{"tab", "toggle"},
			{"E/C", "expand/collapse all"},
			{"r", "refresh"},
			{"q", "quit"},
		}
	}
	parts := make([]string, 0, len(hints))
	for _, h := range hints {
		parts = append(parts, keyStyle.Render(h.key)+" "+helpStyle.Render(h.desc))
	}
	return helpStyle.Render(strings.Repeat("─", min(60, max(20, m.width)))) + "\n" +
		strings.Join(parts, helpStyle.Render(" · "))
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
