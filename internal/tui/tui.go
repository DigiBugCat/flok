package tui

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/DigiBugCat/flok/internal/actions"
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

// uiMode is the interaction overlay layered on top of the data state. In
// modeBrowse the bundle tree owns the keyboard; modeInput captures text for the
// hub address / new bundle / add path flows; modeConfirm captures a y/n answer.
type uiMode int

const (
	modeBrowse uiMode = iota
	modeInput
	modeConfirm
)

type inputKind int

const (
	inputHubAddr inputKind = iota
	inputNewBundle
	inputAddPath
)

type confirmKind int

const (
	confirmRemovePath confirmKind = iota
	confirmForceSyncPath
	confirmForceSyncBundle
	confirmForceAddPath
)

// actKind selects which operation a contextual action key triggers on the row
// under the cursor.
type actKind int

const (
	actSync actKind = iota
	actDrop
	actAdd
	actRemove
)

type bundleView struct {
	Name  string
	Paths []pathView
}

type pathView struct {
	Tilde   string
	Session string
	ID      string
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

	mode      uiMode
	input     textinput.Model
	inputKind inputKind
	inputCtx  string // bundle name for an in-progress add-path
	inputErr  string // validation/submit error shown in the input card

	// Hub-setup auth hint, only meaningful when inputKind == inputHubAddr.
	hubSetupAuth bool
	hubSetupAddr string

	confirmKind   confirmKind
	confirmBundle string
	confirmPath   pathView
	confirmAddRaw string // raw path to retry for confirmForceAddPath

	busy      bool   // an async action (or hub ping) is in flight
	spinner   spinner.Model
	status    string // last action outcome shown above the footer
	statusErr bool

	svc  actions.Service // mutating operations; injectable for tests
	load func() tea.Msg  // tree loader; injectable for tests
}

func initialModel() model {
	ti := textinput.New()
	ti.Placeholder = "you@homemac"
	ti.CharLimit = 128
	ti.Width = 40
	ti.Prompt = "› "
	sp := spinner.New()
	sp.Style = spinnerStyle
	return model{
		state:    stateLoading,
		expanded: map[string]bool{},
		input:    ti,
		spinner:  sp,
		svc:      actions.Real{},
		load:     loadCmd,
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

// actionDoneMsg reports the outcome of an async mutating action.
type actionDoneMsg struct {
	summary string
	err     error
	refresh bool // reload the tree on success so sync markers update
	// Retry context, set when err may be an ErrLocalNonEmpty / ErrHubNonEmpty so
	// the handler can offer a force confirmation.
	bundle  string
	path    pathView
	pathSet bool
	addRaw  string // raw path of a failed add, for an ErrHubNonEmpty retry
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
				ID:      e.ID,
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

// ---- Action command builders ----
//
// Each returns a tea.Cmd that runs a Service operation off the UI thread and
// reports the result as an actionDoneMsg. They close over the current svc/addr
// so the model stays a value type.

func (m model) syncBundleCmd(bundle string, force bool) tea.Cmd {
	svc, addr := m.svc, m.hubAddr
	return func() tea.Msg {
		results, err := svc.GetBundle(addr, bundle, force)
		if err != nil {
			return actionDoneMsg{err: err, bundle: bundle}
		}
		created, already := 0, 0
		for _, r := range results {
			if r.Status == actions.SyncAlready {
				already++
			} else {
				created++
			}
		}
		summary := fmt.Sprintf("synced %s: %d new, %d already here", bundle, created, already)
		if len(results) == 0 {
			summary = fmt.Sprintf("%s has no paths to sync", bundle)
		}
		return actionDoneMsg{summary: summary, refresh: true, bundle: bundle}
	}
}

func (m model) syncPathCmd(bundle string, p pathView, force bool) tea.Cmd {
	svc, addr := m.svc, m.hubAddr
	return func() tea.Msg {
		st, err := svc.SyncPath(addr, bundle, hub.PathEntry{ID: p.ID, TildePath: p.Tilde}, force)
		if err != nil {
			return actionDoneMsg{err: err, bundle: bundle, path: p, pathSet: true}
		}
		summary := fmt.Sprintf("synced %s", p.Tilde)
		if st == actions.SyncAlready {
			summary = fmt.Sprintf("%s already synced here", p.Tilde)
		}
		return actionDoneMsg{summary: summary, refresh: true, bundle: bundle}
	}
}

func (m model) dropBundleCmd(bundle string) tea.Cmd {
	svc, addr := m.svc, m.hubAddr
	return func() tea.Msg {
		stopped, _, err := svc.DropBundle(addr, bundle)
		if err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{summary: fmt.Sprintf("dropped %s (%d session%s stopped)", bundle, stopped, plural(stopped)), refresh: true}
	}
}

func (m model) dropPathCmd(bundle string, p pathView) tea.Cmd {
	svc, addr := m.svc, m.hubAddr
	return func() tea.Msg {
		if err := svc.DropPath(addr, bundle, p.Tilde); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{summary: fmt.Sprintf("stopped syncing %s", p.Tilde), refresh: true}
	}
}

func (m model) addPathCmd(bundle, rawPath string, force bool) tea.Cmd {
	svc, addr := m.svc, m.hubAddr
	return func() tea.Msg {
		entry, _, err := svc.AddPath(addr, bundle, rawPath, force)
		if err != nil {
			return actionDoneMsg{err: err, bundle: bundle, addRaw: rawPath}
		}
		return actionDoneMsg{summary: fmt.Sprintf("added %s to %s", entry.TildePath, bundle), refresh: true}
	}
}

func (m model) newBundleCmd(name string) tea.Cmd {
	svc, addr := m.svc, m.hubAddr
	return func() tea.Msg {
		if err := svc.NewBundle(addr, name); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{summary: fmt.Sprintf("created bundle %s", name), refresh: true}
	}
}

func (m model) removePathCmd(bundle string, p pathView) tea.Cmd {
	svc, addr := m.svc, m.hubAddr
	return func() tea.Msg {
		if _, err := svc.RemovePath(addr, bundle, p.Tilde); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{summary: fmt.Sprintf("removed %s from %s", p.Tilde, bundle), refresh: true}
	}
}

// runAction marks the model busy and batches the action with a spinner tick.
func (m model) runAction(cmd tea.Cmd) (model, tea.Cmd) {
	m.busy = true
	m.status = ""
	m.statusErr = false
	return m, tea.Batch(cmd, m.spinner.Tick)
}

// ---- tea.Model ----

func (m model) Init() tea.Cmd {
	return tea.Batch(m.load, textinput.Blink)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case spinner.TickMsg:
		if m.busy {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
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
		m.beginInput(inputHubAddr, "")
		return m, textinput.Blink

	case errMsg:
		m.state = stateError
		m.err = msg.err
		return m, nil

	case hubSetDoneMsg:
		m.busy = false
		m.inputErr = ""
		m.mode = modeBrowse
		m.state = stateLoading
		return m, m.load

	case hubSetFailedMsg:
		m.busy = false
		m.inputErr = msg.err.Error()
		m.hubSetupAuth = msg.isAuth
		m.hubSetupAddr = msg.addr
		m.mode = modeInput
		m.inputKind = inputHubAddr
		m.input.Focus()
		return m, textinput.Blink

	case actionDoneMsg:
		return m.handleActionDone(msg)

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m model) handleActionDone(msg actionDoneMsg) (tea.Model, tea.Cmd) {
	m.busy = false
	if msg.err != nil {
		var ne actions.ErrLocalNonEmpty
		if errors.As(msg.err, &ne) && msg.bundle != "" {
			// Offer a force-overlay confirmation rather than dead-ending.
			m.mode = modeConfirm
			m.confirmBundle = msg.bundle
			if msg.pathSet {
				m.confirmKind = confirmForceSyncPath
				m.confirmPath = msg.path
			} else {
				m.confirmKind = confirmForceSyncBundle
			}
			m.status = ne.Error()
			m.statusErr = true
			return m, nil
		}
		var hne actions.ErrHubNonEmpty
		if errors.As(msg.err, &hne) && msg.bundle != "" && msg.addRaw != "" {
			// Adding onto an existing non-empty hub folder: confirm the merge.
			m.mode = modeConfirm
			m.confirmKind = confirmForceAddPath
			m.confirmBundle = msg.bundle
			m.confirmAddRaw = msg.addRaw
			m.status = hne.Error()
			m.statusErr = true
			return m, nil
		}
		m.status = msg.err.Error()
		m.statusErr = true
		return m, nil
	}
	m.status = msg.summary
	m.statusErr = false
	if msg.refresh {
		m.state = stateLoading
		return m, m.load
	}
	return m, nil
}

func (m model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}
	switch m.mode {
	case modeInput:
		return m.handleInputKey(msg)
	case modeConfirm:
		return m.handleConfirmKey(msg)
	}
	// modeBrowse
	switch m.state {
	case stateLoading:
		if k := msg.String(); k == "q" || k == "esc" {
			return m, tea.Quit
		}
		return m, nil
	case stateError, stateLoaded:
		return m.handleBrowseKey(msg)
	default: // stateNoHub is always modeInput; this is a safety net.
		if k := msg.String(); k == "q" || k == "esc" {
			return m, tea.Quit
		}
		return m, nil
	}
}

func (m model) handleBrowseKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.busy {
		// An action is in flight; only allow quit so we don't stack operations.
		if k := msg.String(); k == "q" || k == "esc" {
			return m, tea.Quit
		}
		return m, nil
	}

	// Keys valid in both the error and loaded states.
	switch msg.String() {
	case "q", "esc":
		return m, tea.Quit
	case "r":
		if m.state != stateLoading {
			m.status = ""
			m.state = stateLoading
			return m, m.load
		}
		return m, nil
	case "H":
		m.beginInput(inputHubAddr, m.hubAddr)
		return m, textinput.Blink
	case "n":
		if m.state == stateLoaded {
			m.beginInput(inputNewBundle, "")
			return m, textinput.Blink
		}
		return m, nil
	}

	// The remaining keys act on the tree; only meaningful when loaded with rows.
	if m.state != stateLoaded || len(m.rows) == 0 {
		return m, nil
	}
	switch msg.String() {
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
	case "s":
		return m.actOnCursor(actSync)
	case "d":
		return m.actOnCursor(actDrop)
	case "a":
		return m.actOnCursor(actAdd)
	case "x":
		return m.actOnCursor(actRemove)
	}
	return m, nil
}

// actOnCursor dispatches a contextual action against the row under the cursor.
func (m model) actOnCursor(a actKind) (tea.Model, tea.Cmd) {
	r := m.rows[m.cursor]
	bundle := m.bundles[r.bundleIx]
	switch a {
	case actSync:
		if r.kind == rowPath {
			return m.runAction(m.syncPathCmd(bundle.Name, bundle.Paths[r.pathIx], false))
		}
		return m.runAction(m.syncBundleCmd(bundle.Name, false))
	case actDrop:
		if r.kind == rowPath {
			return m.runAction(m.dropPathCmd(bundle.Name, bundle.Paths[r.pathIx]))
		}
		return m.runAction(m.dropBundleCmd(bundle.Name))
	case actAdd:
		m.beginInput(inputAddPath, "")
		m.inputCtx = bundle.Name
		return m, textinput.Blink
	case actRemove:
		if r.kind != rowPath {
			m.status = "expand the bundle and select a path to remove it"
			m.statusErr = true
			return m, nil
		}
		m.mode = modeConfirm
		m.confirmKind = confirmRemovePath
		m.confirmBundle = bundle.Name
		m.confirmPath = bundle.Paths[r.pathIx]
		return m, nil
	}
	return m, nil
}

func (m model) handleInputKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.busy {
		return m, nil // submission in flight
	}
	switch msg.String() {
	case "esc":
		if m.inputKind == inputHubAddr && m.state == stateNoHub {
			return m, tea.Quit // no browser to return to yet
		}
		m.mode = modeBrowse
		m.inputErr = ""
		return m, nil
	case "enter":
		return m.submitInput()
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m model) submitInput() (tea.Model, tea.Cmd) {
	val := strings.TrimSpace(m.input.Value())
	if val == "" {
		return m, nil
	}
	switch m.inputKind {
	case inputHubAddr:
		// Stay in input mode while the ping runs; success switches to browse.
		m.inputErr = ""
		m.hubSetupAuth = false
		return m.runAction(pingHubCmd(val))
	case inputNewBundle:
		if err := hub.ValidateBundleName(val); err != nil {
			m.inputErr = err.Error()
			return m, nil
		}
		m.mode = modeBrowse
		return m.runAction(m.newBundleCmd(val))
	case inputAddPath:
		m.mode = modeBrowse
		return m.runAction(m.addPathCmd(m.inputCtx, val, false))
	}
	return m, nil
}

func (m model) handleConfirmKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", "enter":
		m.mode = modeBrowse
		switch m.confirmKind {
		case confirmRemovePath:
			return m.runAction(m.removePathCmd(m.confirmBundle, m.confirmPath))
		case confirmForceSyncPath:
			return m.runAction(m.syncPathCmd(m.confirmBundle, m.confirmPath, true))
		case confirmForceSyncBundle:
			return m.runAction(m.syncBundleCmd(m.confirmBundle, true))
		case confirmForceAddPath:
			return m.runAction(m.addPathCmd(m.confirmBundle, m.confirmAddRaw, true))
		}
	case "n", "N", "esc":
		m.mode = modeBrowse
		m.status = "cancelled"
		m.statusErr = false
		return m, nil
	}
	return m, nil
}

// beginInput switches into text-input mode for the given kind, seeding and
// focusing the shared input field.
func (m *model) beginInput(kind inputKind, prefill string) {
	m.mode = modeInput
	m.inputKind = kind
	m.inputErr = ""
	m.hubSetupAuth = false
	m.inputCtx = ""
	switch kind {
	case inputHubAddr:
		m.input.Placeholder = "you@homemac"
	case inputNewBundle:
		m.input.Placeholder = "bundle-name"
	case inputAddPath:
		m.input.Placeholder = "~/path/to/dir"
	}
	m.input.SetValue(prefill)
	m.input.CursorEnd()
	m.input.Focus()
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
	// Collapsing (notably "C" / collapse-all) shrinks the row set; keep the
	// cursor in range so the next key that indexes m.rows can't panic.
	if m.cursor >= len(m.rows) {
		m.cursor = max(0, len(m.rows)-1)
	}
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

	mutedStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280")).Italic(true)
	errStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#F87171")).Bold(true)
	successStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#34D399")).Bold(true)
	helpStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280"))
	keyStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#A78BFA")).Bold(true)
	spinnerStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#A78BFA"))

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
	if s := m.statusView(); s != "" {
		b.WriteString(s)
		b.WriteString("\n\n")
	}
	b.WriteString(m.footerView())
	out := b.String()

	// Render hardening. Two terminal-renderer hazards produce the duplicated /
	// "ghost" footer lines some terminals show: (1) a line wider than the
	// terminal wraps to extra physical rows that Bubble Tea's line accounting
	// misses, and (2) frames of varying height leave stale lines behind. Bound
	// every line to the width so nothing wraps, then pad to the full height so
	// each frame repaints the same region.
	if m.width > 0 {
		out = lipgloss.NewStyle().MaxWidth(m.width).Render(out)
	}
	if pad := m.height - lipgloss.Height(out); pad > 0 {
		out += strings.Repeat("\n", pad)
	}
	return out
}

func (m model) headerView() string {
	title := titleStyle.Render("flok")
	var right string
	if m.busy {
		right = m.spinner.View() + " " + hubLabelStyle.Render("working…")
	} else {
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
	}
	return lipgloss.JoinHorizontal(lipgloss.Center, title, "  ", right)
}

func (m model) bodyView() string {
	if m.mode == modeInput {
		return m.inputCardView()
	}
	if m.mode == modeConfirm {
		return m.confirmCardView()
	}

	switch m.state {
	case stateLoading:
		return mutedStyle.Render("loading bundles from hub…")
	case stateError:
		return cardStyle.
			BorderForeground(lipgloss.Color("#F87171")).
			Render(errStyle.Render("✗ ") + m.err.Error())
	}

	if len(m.bundles) == 0 {
		msg := mutedStyle.Render("No bundles on the hub yet.") + "\n\n" +
			helpStyle.Render("Press ") + keyStyle.Render("n") + helpStyle.Render(" to create one.")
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

func (m model) inputCardView() string {
	var title, help string
	switch m.inputKind {
	case inputHubAddr:
		title = "Configure a hub"
		help = "SSH-reachable host that will hold canonical bundle copies."
	case inputNewBundle:
		title = "New bundle"
		help = "Name: letters, digits, _ . - (max 64 chars)."
	case inputAddPath:
		title = "Add path to " + m.inputCtx
		help = "Local directory to sync (tilde-form ~/… or absolute)."
	}
	lines := []string{
		title,
		"",
		helpStyle.Render(help),
		"",
		m.input.View(),
	}
	if m.busy {
		lines = append(lines, "", mutedStyle.Render("connecting to "+m.input.Value()+"…"))
	} else if m.inputErr != "" {
		lines = append(lines, "", errStyle.Render("✗ ")+m.inputErr)
		if m.inputKind == inputHubAddr && m.hubSetupAuth && m.hubSetupAddr != "" {
			lines = append(lines,
				"",
				helpStyle.Render("Set up key auth from a terminal, then retry:"),
				"  "+keyStyle.Render("ssh-copy-id "+m.hubSetupAddr),
			)
		}
	}
	return cardStyle.Render(strings.Join(lines, "\n"))
}

func (m model) confirmCardView() string {
	var q, detail string
	switch m.confirmKind {
	case confirmRemovePath:
		q = fmt.Sprintf("Remove %s from %s?", m.confirmPath.Tilde, m.confirmBundle)
		detail = "Stops sync everywhere and deletes the hub record. Local files stay on disk."
	case confirmForceSyncPath:
		q = fmt.Sprintf("Sync %s anyway? (local folder is not empty)", m.confirmPath.Tilde)
		detail = "Starts a two-way sync; this machine's contents win conflicts."
	case confirmForceSyncBundle:
		q = fmt.Sprintf("Sync %s anyway? (some local folders are not empty)", m.confirmBundle)
		detail = "Starts a two-way sync; this machine's contents win conflicts."
	case confirmForceAddPath:
		q = fmt.Sprintf("Hub already has %s with files — merge?", m.confirmAddRaw)
		detail = "Starts a two-way sync into the existing folder; this machine wins conflicts."
	}
	lines := []string{
		q,
		helpStyle.Render(detail),
		"",
		keyStyle.Render("y") + helpStyle.Render(" yes") + "   " + keyStyle.Render("n") + helpStyle.Render(" no"),
	}
	return cardStyle.
		BorderForeground(lipgloss.Color("#F87171")).
		Render(strings.Join(lines, "\n"))
}

func (m model) statusView() string {
	if m.status == "" {
		return ""
	}
	if m.statusErr {
		return errStyle.Render("✗ ") + m.status
	}
	return successStyle.Render("✓ ") + m.status
}

// visibleWindow returns the [start, end) row indices to render, keeping the
// cursor in view and leaving room for the header, status line, and footer.
func (m model) visibleWindow() (int, int) {
	// header(1)+blank(1)+blank(1)+footer(separator+2 hint lines = 3) plus the two
	// "↑/↓ N more" indicators ≈ 8; the status line adds two more when present.
	chrome := 8
	if m.status != "" {
		chrome += 2
	}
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

type hint struct{ key, desc string }

func renderHints(hs []hint) string {
	parts := make([]string, 0, len(hs))
	for _, h := range hs {
		parts = append(parts, keyStyle.Render(h.key)+" "+helpStyle.Render(h.desc))
	}
	return strings.Join(parts, helpStyle.Render(" · "))
}

func (m model) footerView() string {
	sep := helpStyle.Render(strings.Repeat("─", min(60, max(20, m.width))))
	switch {
	case m.mode == modeInput:
		return sep + "\n" + renderHints([]hint{{"⏎", "submit"}, {"esc", "cancel"}})
	case m.mode == modeConfirm:
		return sep + "\n" + renderHints([]hint{{"y", "yes"}, {"n", "no"}})
	case m.state == stateError:
		return sep + "\n" + renderHints([]hint{{"H", "set hub"}, {"r", "retry"}, {"q", "quit"}})
	case m.state == stateLoaded && len(m.bundles) == 0:
		// Nothing to navigate or act on yet — only advertise keys that work.
		return sep + "\n" + renderHints([]hint{{"n", "new"}, {"H", "hub"}, {"r", "refresh"}, {"q", "quit"}})
	case m.state == stateLoaded:
		nav := renderHints([]hint{{"↑↓", "move"}, {"⏎", "expand"}, {"tab", "toggle"}, {"E/C", "exp/col all"}, {"r", "refresh"}, {"q", "quit"}})
		act := renderHints([]hint{{"s", "sync"}, {"d", "drop"}, {"a", "add"}, {"x", "rm"}, {"n", "new"}, {"H", "hub"}})
		return sep + "\n" + nav + "\n" + act
	default:
		return sep + "\n" + renderHints([]hint{{"q", "quit"}})
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
