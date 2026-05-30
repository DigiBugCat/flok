package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DigiBugCat/flok/internal/actions"
	"github.com/DigiBugCat/flok/internal/hub"
)

// ---- fake Service ----

type syncPathCall struct {
	addr, bundle string
	entry        hub.PathEntry
	force        bool
}

type fakeService struct {
	syncPath   []syncPathCall
	getBundle  []struct{ bundle string; force bool }
	dropBundle []string
	dropPath   []struct{ bundle, tilde string }
	addPath    []struct {
		bundle, raw string
		force       bool
	}
	removePath []struct{ bundle, tilde string }
	newBundle  []string

	nonEmpty    bool // SyncPath/GetBundle return ErrLocalNonEmpty unless force
	hubNonEmpty bool // AddPath returns ErrHubNonEmpty unless force
}

func (f *fakeService) NewBundle(addr, name string) error {
	f.newBundle = append(f.newBundle, name)
	return nil
}
func (f *fakeService) AddPath(addr, bundle, raw string, force bool) (hub.PathEntry, string, error) {
	f.addPath = append(f.addPath, struct {
		bundle, raw string
		force       bool
	}{bundle, raw, force})
	if f.hubNonEmpty && !force {
		return hub.PathEntry{}, "", actions.ErrHubNonEmpty{Path: raw}
	}
	return hub.PathEntry{TildePath: raw}, "flok-x", nil
}
func (f *fakeService) RemovePath(addr, bundle, tilde string) (string, error) {
	f.removePath = append(f.removePath, struct{ bundle, tilde string }{bundle, tilde})
	return "", nil
}
func (f *fakeService) GetBundle(addr, bundle string, force bool) ([]actions.SyncResult, error) {
	f.getBundle = append(f.getBundle, struct{ bundle string; force bool }{bundle, force})
	if f.nonEmpty && !force {
		return nil, actions.ErrLocalNonEmpty{Local: "/local"}
	}
	return []actions.SyncResult{{Tilde: "~/x", Status: actions.SyncCreated}}, nil
}
func (f *fakeService) SyncPath(addr, bundle string, e hub.PathEntry, force bool) (actions.SyncStatus, error) {
	f.syncPath = append(f.syncPath, syncPathCall{addr, bundle, e, force})
	if f.nonEmpty && !force {
		return actions.SyncCreated, actions.ErrLocalNonEmpty{Local: e.TildePath}
	}
	return actions.SyncCreated, nil
}
func (f *fakeService) DropBundle(addr, bundle string) (int, []string, error) {
	f.dropBundle = append(f.dropBundle, bundle)
	return 1, nil, nil
}
func (f *fakeService) DropPath(addr, bundle, tilde string) error {
	f.dropPath = append(f.dropPath, struct{ bundle, tilde string }{bundle, tilde})
	return nil
}

// ---- helpers ----

func runeKey(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

var (
	keyEnter = tea.KeyMsg{Type: tea.KeyEnter}
	keyEsc   = tea.KeyMsg{Type: tea.KeyEsc}
	keyDown  = tea.KeyMsg{Type: tea.KeyDown}
)

func upd(m model, msg tea.Msg) (model, tea.Cmd) {
	nm, cmd := m.Update(msg)
	return nm.(model), cmd
}

// drain executes a (possibly batched) command and returns every leaf message.
func drain(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range batch {
			out = append(out, drain(c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func actionResult(cmd tea.Cmd) (actionDoneMsg, bool) {
	for _, msg := range drain(cmd) {
		if a, ok := msg.(actionDoneMsg); ok {
			return a, true
		}
	}
	return actionDoneMsg{}, false
}

func sampleLoaded() loadedMsg {
	return loadedMsg{
		hub:     "hub",
		hubName: "",
		bundles: []bundleView{{
			Name:  "proj",
			Paths: []pathView{{Tilde: "~/dev/proj", Session: "flok-proj-abc", ID: "abc"}},
		}},
	}
}

// loadedModel returns a model in stateLoaded with one bundle/one path, backed
// by the given fake service and a no-network reload that re-emits sampleLoaded.
func loadedModel(svc actions.Service) model {
	m := initialModel()
	m.svc = svc
	m.load = func() tea.Msg { return sampleLoaded() }
	m, _ = upd(m, sampleLoaded())
	return m
}

// onPathRow expands the only bundle and moves the cursor onto its path row.
func onPathRow(m model) model {
	m, _ = upd(m, keyEnter) // expand bundle at cursor
	m, _ = upd(m, keyDown)  // move to path row
	return m
}

// ---- tests ----

func TestRebuildRowsCollapsedAndExpanded(t *testing.T) {
	m := loadedModel(&fakeService{})
	if len(m.rows) != 1 || m.rows[0].kind != rowBundle {
		t.Fatalf("collapsed: want 1 bundle row, got %+v", m.rows)
	}
	m = onPathRow(m)
	if len(m.rows) != 2 || m.rows[1].kind != rowPath {
		t.Fatalf("expanded: want bundle+path rows, got %+v", m.rows)
	}
	if m.cursor != 1 {
		t.Fatalf("cursor: want 1 (path), got %d", m.cursor)
	}
}

func TestSyncKeyOnPathRow(t *testing.T) {
	f := &fakeService{}
	m := onPathRow(loadedModel(f))
	m, cmd := upd(m, runeKey("s"))
	if !m.busy {
		t.Fatalf("expected busy after sync key")
	}
	if _, ok := actionResult(cmd); !ok {
		t.Fatalf("expected an actionDoneMsg from sync cmd")
	}
	if len(f.syncPath) != 1 {
		t.Fatalf("want 1 SyncPath call, got %d", len(f.syncPath))
	}
	c := f.syncPath[0]
	if c.bundle != "proj" || c.entry.TildePath != "~/dev/proj" || c.entry.ID != "abc" || c.force {
		t.Fatalf("SyncPath called with wrong args: %+v", c)
	}
}

func TestSyncKeyOnBundleRow(t *testing.T) {
	f := &fakeService{}
	m := loadedModel(f) // cursor on bundle row
	m, cmd := upd(m, runeKey("s"))
	actionResult(cmd)
	if len(f.getBundle) != 1 || f.getBundle[0].bundle != "proj" || f.getBundle[0].force {
		t.Fatalf("want GetBundle(proj, force=false), got %+v", f.getBundle)
	}
	if len(f.syncPath) != 0 {
		t.Fatalf("bundle row should not call SyncPath directly")
	}
}

func TestDropKeys(t *testing.T) {
	f := &fakeService{}
	// bundle row
	m := loadedModel(f)
	_, cmd := upd(m, runeKey("d"))
	actionResult(cmd)
	if len(f.dropBundle) != 1 {
		t.Fatalf("want 1 DropBundle, got %d", len(f.dropBundle))
	}
	// path row
	f2 := &fakeService{}
	m2 := onPathRow(loadedModel(f2))
	_, cmd2 := upd(m2, runeKey("d"))
	actionResult(cmd2)
	if len(f2.dropPath) != 1 || f2.dropPath[0].tilde != "~/dev/proj" {
		t.Fatalf("want DropPath(~/dev/proj), got %+v", f2.dropPath)
	}
}

func TestNewBundleFlow(t *testing.T) {
	f := &fakeService{}
	m := loadedModel(f)
	m, _ = upd(m, runeKey("n"))
	if m.mode != modeInput || m.inputKind != inputNewBundle {
		t.Fatalf("n should enter new-bundle input mode, got mode=%d kind=%d", m.mode, m.inputKind)
	}
	m, _ = upd(m, runeKey("widgets"))
	m, cmd := upd(m, keyEnter)
	if !m.busy {
		t.Fatalf("expected busy after submitting new bundle")
	}
	actionResult(cmd)
	if len(f.newBundle) != 1 || f.newBundle[0] != "widgets" {
		t.Fatalf("want NewBundle(widgets), got %+v", f.newBundle)
	}
}

func TestNewBundleRejectsInvalidName(t *testing.T) {
	f := &fakeService{}
	m := loadedModel(f)
	m, _ = upd(m, runeKey("n"))
	m, _ = upd(m, runeKey("bad name")) // space is invalid
	m, cmd := upd(m, keyEnter)
	if m.mode != modeInput {
		t.Fatalf("invalid name should keep input mode open")
	}
	if m.inputErr == "" {
		t.Fatalf("expected a validation error message")
	}
	if cmd != nil {
		if _, ok := actionResult(cmd); ok {
			t.Fatalf("invalid name should not dispatch an action")
		}
	}
	if len(f.newBundle) != 0 {
		t.Fatalf("invalid name should not call NewBundle")
	}
}

func TestAddPathUsesCursorBundle(t *testing.T) {
	f := &fakeService{}
	m := loadedModel(f)
	m, _ = upd(m, runeKey("a"))
	if m.mode != modeInput || m.inputKind != inputAddPath || m.inputCtx != "proj" {
		t.Fatalf("a should open add-path for the cursor bundle, got kind=%d ctx=%q", m.inputKind, m.inputCtx)
	}
	m, _ = upd(m, runeKey("~/dev/new"))
	_, cmd := upd(m, keyEnter)
	actionResult(cmd)
	if len(f.addPath) != 1 || f.addPath[0].bundle != "proj" || f.addPath[0].raw != "~/dev/new" {
		t.Fatalf("want AddPath(proj, ~/dev/new), got %+v", f.addPath)
	}
}

func TestRemovePathConfirm(t *testing.T) {
	f := &fakeService{}
	m := onPathRow(loadedModel(f))
	m, _ = upd(m, runeKey("x"))
	if m.mode != modeConfirm || m.confirmKind != confirmRemovePath {
		t.Fatalf("x on a path should ask for confirmation, got mode=%d kind=%d", m.mode, m.confirmKind)
	}
	// Cancel first: no call.
	mc, _ := upd(m, runeKey("n"))
	if mc.mode != modeBrowse || len(f.removePath) != 0 {
		t.Fatalf("n should cancel without removing, calls=%+v", f.removePath)
	}
	// Confirm: removes.
	my, cmd := upd(m, runeKey("y"))
	if my.mode != modeBrowse {
		t.Fatalf("y should return to browse")
	}
	actionResult(cmd)
	if len(f.removePath) != 1 || f.removePath[0].tilde != "~/dev/proj" {
		t.Fatalf("want RemovePath(~/dev/proj), got %+v", f.removePath)
	}
}

func TestRemoveKeyOnBundleRowIsNoop(t *testing.T) {
	f := &fakeService{}
	m := loadedModel(f) // bundle row
	m, _ = upd(m, runeKey("x"))
	if m.mode != modeBrowse {
		t.Fatalf("x on a bundle row should not open a confirm, got mode=%d", m.mode)
	}
	if !m.statusErr {
		t.Fatalf("expected a hint status when x is pressed on a bundle row")
	}
}

func TestAddPathHubNonEmptyConfirmFlow(t *testing.T) {
	f := &fakeService{hubNonEmpty: true}
	m := loadedModel(f)
	m, _ = upd(m, runeKey("a")) // open add-path for bundle "proj"
	m, _ = upd(m, runeKey("~/dev/new"))
	m, cmd := upd(m, keyEnter)
	res, ok := actionResult(cmd)
	if !ok || res.err == nil {
		t.Fatalf("expected a failing actionDoneMsg (hub non-empty), got %+v ok=%v", res, ok)
	}
	// Feeding it back should offer a merge confirm, not dead-end.
	m, _ = upd(m, res)
	if m.mode != modeConfirm || m.confirmKind != confirmForceAddPath {
		t.Fatalf("hub-non-empty add should offer a merge confirm, got mode=%d kind=%d", m.mode, m.confirmKind)
	}
	// Confirm: retry must pass force=true.
	_, cmd2 := upd(m, runeKey("y"))
	actionResult(cmd2)
	if len(f.addPath) != 2 {
		t.Fatalf("want 2 AddPath calls (try + force), got %d", len(f.addPath))
	}
	if f.addPath[0].force || !f.addPath[1].force {
		t.Fatalf("first add should be force=false, retry force=true, got %+v", f.addPath)
	}
	if f.addPath[1].bundle != "proj" || f.addPath[1].raw != "~/dev/new" {
		t.Fatalf("retry should reuse bundle+raw, got %+v", f.addPath[1])
	}
}

func TestForceSyncRetryFlow(t *testing.T) {
	f := &fakeService{nonEmpty: true}
	m := onPathRow(loadedModel(f))
	// First sync attempt fails with ErrLocalNonEmpty.
	m, cmd := upd(m, runeKey("s"))
	res, ok := actionResult(cmd)
	if !ok || res.err == nil {
		t.Fatalf("expected a failing actionDoneMsg, got %+v ok=%v", res, ok)
	}
	// Feed the result back; the model should offer a force-overlay confirm.
	m, _ = upd(m, res)
	if m.mode != modeConfirm || m.confirmKind != confirmForceSyncPath {
		t.Fatalf("non-empty failure should offer force-sync confirm, got mode=%d kind=%d", m.mode, m.confirmKind)
	}
	// Confirm: the retry must pass force=true.
	_, cmd2 := upd(m, runeKey("y"))
	actionResult(cmd2)
	if len(f.syncPath) != 2 {
		t.Fatalf("want 2 SyncPath calls (try + force), got %d", len(f.syncPath))
	}
	if !f.syncPath[1].force {
		t.Fatalf("retry should set force=true, got %+v", f.syncPath[1])
	}
}

func TestHubReconfigureFromLoaded(t *testing.T) {
	m := loadedModel(&fakeService{})
	m.hubAddr = "old@host"
	m, _ = upd(m, runeKey("H"))
	if m.mode != modeInput || m.inputKind != inputHubAddr {
		t.Fatalf("H should open hub input, got mode=%d kind=%d", m.mode, m.inputKind)
	}
	if m.input.Value() != "old@host" {
		t.Fatalf("hub input should prefill the current addr, got %q", m.input.Value())
	}
}

func TestEscCancelsInputToBrowse(t *testing.T) {
	m := loadedModel(&fakeService{})
	m, _ = upd(m, runeKey("n")) // into input
	m, cmd := upd(m, keyEsc)
	if m.mode != modeBrowse {
		t.Fatalf("esc should return to browse, got mode=%d", m.mode)
	}
	if cmd != nil {
		for _, msg := range drain(cmd) {
			if _, ok := msg.(tea.QuitMsg); ok {
				t.Fatalf("esc from loaded input should not quit")
			}
		}
	}
}

func TestEscQuitsFromNoHub(t *testing.T) {
	m := initialModel()
	m, _ = upd(m, noHubMsg{})
	if m.state != stateNoHub || m.mode != modeInput {
		t.Fatalf("noHub should enter hub input, got state=%d mode=%d", m.state, m.mode)
	}
	_, cmd := upd(m, keyEsc)
	got := drain(cmd)
	if len(got) != 1 {
		t.Fatalf("esc from no-hub should emit exactly one msg, got %d", len(got))
	}
	if _, ok := got[0].(tea.QuitMsg); !ok {
		t.Fatalf("esc from no-hub should quit, got %T", got[0])
	}
}

func TestActionRefreshTriggersReload(t *testing.T) {
	m := loadedModel(&fakeService{})
	m, cmd := upd(m, actionDoneMsg{summary: "done", refresh: true})
	if m.state != stateLoading {
		t.Fatalf("refresh should move to loading, got state=%d", m.state)
	}
	if m.status != "done" || m.statusErr {
		t.Fatalf("status should reflect the summary, got %q err=%v", m.status, m.statusErr)
	}
	msgs := drain(cmd)
	if len(msgs) != 1 {
		t.Fatalf("reload should emit one msg, got %d", len(msgs))
	}
	if _, ok := msgs[0].(loadedMsg); !ok {
		t.Fatalf("reload cmd should produce loadedMsg, got %T", msgs[0])
	}
}

// Regression: collapse-all ("C") while the cursor sat on a path row used to
// leave m.cursor past the end of the shrunken row set, panicking on the next
// tree key. rebuildRows must clamp the cursor.
func TestCollapseAllClampsCursorNoPanic(t *testing.T) {
	f := &fakeService{}
	m := onPathRow(loadedModel(f)) // expanded; cursor on the path row (index 1)
	if m.cursor != 1 || len(m.rows) != 2 {
		t.Fatalf("setup: want cursor=1 rows=2, got cursor=%d rows=%d", m.cursor, len(m.rows))
	}
	m, _ = upd(m, runeKey("C")) // collapse all -> rows shrink to 1
	if m.cursor >= len(m.rows) {
		t.Fatalf("cursor not clamped after collapse-all: cursor=%d rows=%d", m.cursor, len(m.rows))
	}
	// The next tree key must not panic; on the (now) bundle row, s syncs the bundle.
	_, cmd := upd(m, runeKey("s"))
	actionResult(cmd)
	if len(f.getBundle) != 1 {
		t.Fatalf("after clamp, s on bundle row should call GetBundle once, got %d", len(f.getBundle))
	}
	// enter (expandCursor) and tab (toggleCursor) must also be safe.
	m2, _ := upd(m, keyEnter)
	_, _ = upd(m2, tea.KeyMsg{Type: tea.KeyTab})
}

func TestBusyIgnoresActionKeys(t *testing.T) {
	f := &fakeService{}
	m := onPathRow(loadedModel(f))
	m.busy = true
	m, _ = upd(m, runeKey("s"))
	if len(f.syncPath) != 0 {
		t.Fatalf("keys should be ignored while busy, got %d sync calls", len(f.syncPath))
	}
}
