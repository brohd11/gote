package app

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/brohd11/bubblestack/core"
	"github.com/brohd11/gitstack/repo"
	editor "github.com/brohd11/go-text-edit"
	"github.com/charmbracelet/x/ansi"
	"go.lsp.dev/protocol"
)

func diagnosticPopupHome(t *testing.T, text string, entries ...lspDiagnostic) (*homeScreen, *core.Shared) {
	t.Helper()
	s, sh := completionHomeFor(t, "diagnostics.txt")
	Of(sh).lsp = newLSPManager(Config{}, "test")
	t.Cleanup(Of(sh).close)
	s.editor.SetText(text)
	s.setDiagnosticsGutter(true)
	setTestDiagnostics(Of(sh), s.currentPath, entries...)
	s.refreshDiagnosticSigns()
	s.View(sh)
	return s, sh
}

// Find the rendered cell within a pane's gutter, exercising tabs, origins,
// scroll offsets, and column visibility instead of assuming marker coordinates.
func diagnosticMarkerCell(t *testing.T, s *homeScreen, sh *core.Shared, g *editorGroup, mark string) (int, int) {
	t.Helper()
	rows := strings.Split(ansi.Strip(s.View(sh)), "\n")
	p := g.editorPanel
	for y := p.y - sh.BodyY(); y < min(p.y-sh.BodyY()+p.h, len(rows)); y++ {
		for x := p.x; x < p.x+4; x++ {
			if ansi.Cut(rows[y], x, x+1) == mark {
				return x, y + sh.BodyY()
			}
		}
	}
	t.Fatalf("no %q marker in pane:\n%s", mark, strings.Join(rows, "\n"))
	return 0, 0
}

func clickDiagnostic(t *testing.T, s *homeScreen, sh *core.Shared, mark string) *diagnosticPopupUI {
	t.Helper()
	x, y := diagnosticMarkerCell(t, s, sh, s.editorGroup, mark)
	s.Update(sh, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if s.diagnosticPopup == nil {
		t.Fatal("marker click did not open diagnostics")
	}
	return s.diagnosticPopup
}

func TestDiagnosticClickPreservesSelectionAndShowsLineMessages(t *testing.T) {
	warning := lspDiagnostic{Line: 1, Severity: protocol.DiagnosticSeverityWarning, Message: "warning message"}
	first := lspDiagnostic{Line: 1, Character: 3, Severity: protocol.DiagnosticSeverityError, Message: "first error\nmore details", Source: "checker", Code: "E42"}
	tie := first
	tie.Message = "second error"
	s, sh := diagnosticPopupHome(t, "one\ntwo\nthree", warning, first, tie,
		lspDiagnostic{Line: 2, Message: "other line"})
	s.editor.SelectRange(editor.Range{Start: editor.Position{}, End: editor.Position{Column: 3}})
	before := s.editor.CursorPosition()
	p := clickDiagnostic(t, s, sh, "E")
	if !slices.Equal(p.diagnostics, []lspDiagnostic{first, tie, warning}) {
		t.Fatalf("wrong diagnostics or order: %+v", p.diagnostics)
	}
	body := ansi.Strip(strings.Join(p.rows, "\n"))
	for _, want := range []string{"error · 2:4 · checker E42", "first error\nmore details", "second error", "warning message"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "other line") || p.line != 1 || p.path != s.currentPath {
		t.Fatal("popup did not use the clicked file and line")
	}
	s.Update(sh, tea.MouseMotionMsg{X: p.x + 5, Y: p.y + 1, Button: tea.MouseLeft})
	s.Update(sh, tea.MouseReleaseMsg{X: p.x, Y: p.y, Button: tea.MouseLeft})
	if s.diagnosticPopup != p || s.editor.CursorPosition() != before {
		t.Fatal("gesture tail dismissed popup or moved caret")
	}
	s.Update(sh, keyMsg("X"))
	if s.diagnosticPopup != nil || s.editor.Text() != "X\ntwo\nthree" {
		t.Fatal("marker inspection lost selection or typing failed to pass through")
	}
}

func TestDiagnosticPopupScrollAndDismissal(t *testing.T) {
	s, sh := diagnosticPopupHome(t, strings.Repeat("text\n", 80), lspDiagnostic{
		Severity: protocol.DiagnosticSeverityWarning, Message: strings.Repeat("message detail\n", 80),
	})
	p := clickDiagnostic(t, s, sh, "W")
	caret := s.editor.CursorPosition()
	top, _, _ := s.editor.ScrollSpan()
	s.Update(sh, keyMsg("down"))
	if p.top != 1 {
		t.Fatal("down did not scroll popup")
	}
	s.Update(sh, keyMsg("pgdown"))
	if p.top != p.height {
		t.Fatal("page down did not scroll popup")
	}
	s.Update(sh, keyMsg("pgup"))
	s.Update(sh, keyMsg("up"))
	if p.top != 0 {
		t.Fatal("up and page up did not return to start")
	}
	x, y, _, _ := s.placeDiagnosticPopup(sh)
	s.Update(sh, tea.MouseWheelMsg{X: x + 2, Y: y + 2, Button: tea.MouseWheelDown})
	if p.top != 3 {
		t.Fatal("inside wheel did not scroll popup")
	}
	s.Update(sh, tea.MouseClickMsg{X: x + 2, Y: y + 2, Button: tea.MouseLeft})
	s.Update(sh, tea.MouseReleaseMsg{X: x + 2, Y: y + 2, Button: tea.MouseLeft})
	if after, _, _ := s.editor.ScrollSpan(); after != top || s.editor.CursorPosition() != caret || s.diagnosticPopup != p {
		t.Fatal("popup input leaked to editor")
	}
	for range 100 {
		s.Update(sh, keyMsg("pgdown"))
	}
	if p.top+p.height != len(p.rows) {
		t.Fatal("cannot reach final message row")
	}
	s.Update(sh, keyMsg("esc"))
	if s.diagnosticPopup != nil || !s.editorPanel.Focused() || s.editor.CursorPosition() != caret {
		t.Fatal("escape did not only close popup")
	}
	p = clickDiagnostic(t, s, sh, "W")
	s.Update(sh, tea.MouseWheelMsg{X: p.x, Y: p.y, Button: tea.MouseWheelDown})
	if after, _, _ := s.editor.ScrollSpan(); s.diagnosticPopup != nil || after <= top {
		t.Fatal("outside wheel did not dismiss and reach editor")
	}
	s.editor.Reveal(caret)
	clickDiagnostic(t, s, sh, "W")
	s.Update(sh, tea.PasteMsg{Content: "paste"})
	if s.diagnosticPopup != nil || !strings.HasPrefix(s.editor.Text(), "pastetext") {
		t.Fatal("paste did not dismiss and reach editor")
	}
	clickDiagnostic(t, s, sh, "W")
	s.Update(sh, tea.MouseClickMsg{X: s.editorPanel.x + 10, Y: s.editorPanel.y, Button: tea.MouseLeft})
	if s.diagnosticPopup != nil || s.editor.CursorPosition() == caret {
		t.Fatal("outside click did not dismiss and reach editor")
	}
}

func TestDiagnosticPopupRefreshAndInvalidation(t *testing.T) {
	for _, change := range []string{"diagnostics", "cleared", "edit", "document", "focus", "layout", "resize", "hover", "gutter", "blur", "quit"} {
		t.Run(change, func(t *testing.T) {
			d := lspDiagnostic{Severity: protocol.DiagnosticSeverityError, Message: "message"}
			s, sh := diagnosticPopupHome(t, "text", d)
			p := clickDiagnostic(t, s, sh, "E")
			// Updates elsewhere must not dismiss an unchanged clicked line.
			setTestDiagnostics(Of(sh), s.currentPath, d, lspDiagnostic{Line: 1, Message: "elsewhere"})
			s.Receive(sh, struct{}{})
			if s.diagnosticPopup != p {
				t.Fatal("unrelated diagnostic update closed popup")
			}
			switch change {
			case "diagnostics":
				d.Message = "replacement"
				setTestDiagnostics(Of(sh), s.currentPath, d)
				s.Receive(sh, struct{}{})
			case "cleared":
				setTestDiagnostics(Of(sh), s.currentPath)
				s.Receive(sh, struct{}{})
			case "edit":
				s.editor.SetText("changed")
			case "document":
				s.newUnsavedBuffer(sh)
			case "focus":
				s.editorPanel.Blur()
			case "layout":
				s.togglePanes(sh, func() {})
			case "resize":
				s.SetSize(sh, 70, 20)
			case "hover":
				s.applyHover(&lspRequestResult{path: s.currentPath, hover: "hover"})
			case "gutter":
				s.setDiagnosticsGutter(false)
			case "blur":
				s.Receive(sh, tea.BlurMsg{})
			case "quit":
				s.QuitGate(sh)
			}
			s.View(sh)
			if s.diagnosticPopup != nil {
				t.Fatal("stale diagnostic popup survived")
			}
		})
	}
}

func TestDiagnosticClicksKeepGitAndModifiedClicksWorking(t *testing.T) {
	for name, mod := range map[string]tea.KeyMod{"shift": tea.ModShift, "alt": tea.ModAlt, "ctrl": tea.ModCtrl} {
		t.Run(name, func(t *testing.T) {
			s, sh := diagnosticPopupHome(t, "one\ntwo", lspDiagnostic{Line: 1, Severity: protocol.DiagnosticSeverityError, Message: "message"})
			x, y := diagnosticMarkerCell(t, s, sh, s.editorGroup, "E")
			s.Update(sh, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft, Mod: mod})
			if s.diagnosticPopup != nil {
				t.Fatal("modified click opened diagnostics")
			}
		})
	}
	s, sh := diagnosticPopupHome(t, "one\ntwo", lspDiagnostic{Line: 0, Severity: protocol.DiagnosticSeverityError, Message: "message"})
	x, y := diagnosticMarkerCell(t, s, sh, s.editorGroup, "E")
	s.Update(sh, tea.MouseClickMsg{X: x, Y: y + 1, Button: tea.MouseLeft})
	if s.diagnosticPopup != nil {
		t.Fatal("blank diagnostic cell opened popup")
	}
	s.editor.Reveal(editor.Position{})
	clickDiagnostic(t, s, sh, "E")
	s.applyBaseline(baselineMsg{path: s.currentPath, base: "old\ntwo", state: repo.BaselineOK})
	s.Update(sh, keyMsg("alt+D"))
	if s.diagnosticPopup != nil || s.gitDiff == nil {
		t.Fatal("git shortcut did not replace diagnostics")
	}
	clickDiagnostic(t, s, sh, "E")
	if s.gitDiff != nil {
		t.Fatal("diagnostic click did not close git popup")
	}
}

func TestDiagnosticPopupWrappingAndBounds(t *testing.T) {
	message := strings.Repeat("界\tdetail ", 40) + "\nlast\x1b[31m"
	s, sh := diagnosticPopupHome(t, "text", lspDiagnostic{Message: message})
	for _, size := range [][2]int{{80, 24}, {35, 12}, {12, 7}, {9, 7}} {
		s.SetSize(sh, size[0], size[1])
		s.View(sh)
		s.openDiagnosticPopup(sh, editor.SignClick{Line: 0, X: size[0] - 1, Y: sh.BodyY() + size[1] - 1})
		p := s.diagnosticPopup
		if p == nil {
			t.Fatalf("no popup at %v", size)
		}
		box := p.popup.View()
		assertOpaquePanel(t, box)
		x, y, w, h := s.placeDiagnosticPopup(sh)
		if lipgloss.Width(box) != w || lipgloss.Height(box) != h || x < 0 || y < sh.BodyY() || x+w > size[0] || y+h > sh.BodyY()+size[1] {
			t.Fatalf("popup geometry does not fit %v: (%d,%d) %dx%d, rendered %dx%d", size, x, y, w, h, lipgloss.Width(box), lipgloss.Height(box))
		}
		body := ansi.Strip(strings.Join(p.rows, ""))
		if !strings.Contains(body, diffDisplayText(strings.ReplaceAll(message, "\n", ""))) {
			t.Fatalf("wrapping lost message text or interpreted terminal controls: %q", body)
		}
	}
	s.SetSize(sh, 7, 5)
	act := s.openDiagnosticPopup(sh, editor.SignClick{})
	if s.diagnosticPopup != nil || act.Msg == nil {
		t.Fatal("small window should report status")
	}
	setTestDiagnostics(Of(sh), s.currentPath)
	act = s.openDiagnosticPopup(sh, editor.SignClick{})
	if s.diagnosticPopup != nil || act.Msg == nil {
		t.Fatal("vanished diagnostic should report status")
	}
}

func TestDiagnosticClickInInactiveSplitUsesItsDocument(t *testing.T) {
	s, sh := newHome(t)
	Of(sh).lsp = newLSPManager(Config{}, "test")
	t.Cleanup(Of(sh).close)
	a, _ := seedDoc(t, s, sh, "left.txt", "left\n"+strings.Repeat("long text ", 300)+"\nend")
	b, _ := seedDoc(t, s, sh, "right.txt", "right")
	s.openDoc(sh, a)
	s.setDiagnosticsGutter(true)
	s.openDoc(sh, b)
	s.moveTab(sh, 1)
	s.rebuildGroups(sh)
	left, right := s.groups()[0], s.groups()[1]
	if !left.editor.WrapMode() {
		left.editor.ToggleWrap()
	}
	setTestDiagnostics(Of(sh), a, lspDiagnostic{Line: 1, Severity: protocol.DiagnosticSeverityError, Message: "left diagnostic"})
	setTestDiagnostics(Of(sh), b, lspDiagnostic{Severity: protocol.DiagnosticSeverityWarning, Message: "right diagnostic"})
	s.withGroup(left, func() tea.Cmd { s.configureSignColumns(); return nil })
	s.withGroup(right, func() tea.Cmd { s.configureSignColumns(); return nil })
	left.editor.Reveal(editor.Position{Line: 2})
	left.editor.Reveal(editor.Position{Line: 1})
	s.View(sh)
	before := left.editor.CursorPosition()
	x, y := diagnosticMarkerCell(t, s, sh, left, "E")
	s.Update(sh, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	p := s.diagnosticPopup
	if s.editorGroup != left || p == nil || p.path != a || p.diagnostics[0].Message != "left diagnostic" || left.editor.CursorPosition() != before {
		t.Fatal("inactive split click used the wrong document or moved caret")
	}
	px, py, w, h := s.placeDiagnosticPopup(sh)
	if px < left.editorPanel.x || px+w > left.editorPanel.x+left.editorPanel.w || py < left.editorPanel.y || py+h > left.editorPanel.y+left.editorPanel.h {
		t.Fatal("popup escaped the clicked editor bounds")
	}
	s.activateGroup(right)
	if s.diagnosticPopup != nil {
		t.Fatal("group switch retained popup")
	}
	if filepath.Base(s.currentPath) != "right.txt" {
		t.Fatal("fixture failed to switch groups")
	}
}
