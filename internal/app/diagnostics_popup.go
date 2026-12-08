package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/brohd11/bubblestack/components"
	"github.com/brohd11/bubblestack/core"
	editor "github.com/brohd11/go-text-edit"
	"github.com/charmbracelet/x/ansi"
)

// diagnosticPopupUI snapshots the diagnostics behind a clicked sign. Its anchor
// is independent of the caret, so inspecting another line preserves selection.
type diagnosticPopupUI struct {
	editor      *editor.Screen
	manager     *lspManager
	path        string
	seq         int
	caret       editor.Position
	line, x, y  int
	diagnostics []lspDiagnostic
	revision    uint64
	popup       *components.FloatingPopup
	rows        []string
	width       int
	height      int
	top         int
}

func (s *homeScreen) signClick(sh *core.Shared, hit editor.SignClick) (core.Action, bool) {
	switch hit.Column {
	case gitSignColumn:
		return s.openGitDiff(sh, hit.Line, hit.X, hit.Y), true
	case diagnosticSignColumn:
		return s.openDiagnosticPopup(sh, hit), true
	default:
		return core.Action{}, false
	}
}

func diagnosticsOnLine(m *lspManager, path string, line int) []lspDiagnostic {
	var entries []lspDiagnostic
	for _, d := range m.Diagnostics(path) {
		if int(d.Line) == line {
			entries = append(entries, d)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if normalizedSeverity(a.Severity) != normalizedSeverity(b.Severity) {
			return normalizedSeverity(a.Severity) < normalizedSeverity(b.Severity)
		}
		return a.Character < b.Character
	})
	return entries
}

func (s *homeScreen) closeDiagnosticPopup() { s.diagnosticPopup = nil }

func (s *homeScreen) dismissInvalidDiagnosticPopup() {
	p := s.diagnosticPopup
	if p == nil {
		return
	}
	if p.editor != s.editor || p.path != s.currentPath || p.seq != s.editor.EditSeq() ||
		p.caret != s.editor.CursorPosition() || !s.editorPanel.Focused() || s.fullPreview != nil ||
		!s.diagnosticsGutter || s.gitDiff != nil || s.completion.popup != nil ||
		s.hover.popup != nil || s.signature.popup != nil || p.manager != Of(s.sh).lsp {
		s.closeDiagnosticPopup()
		return
	}
	if revision := p.manager.DiagnosticsRevision(); revision != p.revision {
		if !slices.Equal(p.diagnostics, diagnosticsOnLine(p.manager, p.path, p.line)) {
			s.closeDiagnosticPopup()
			return
		}
		p.revision = revision
	}
}

func (s *homeScreen) openDiagnosticPopup(sh *core.Shared, hit editor.SignClick) core.Action {
	s.closeDiagnosticPopup()
	s.closeGitDiff()
	s.closeCompletion()
	s.closeHover()
	s.closeSignature()
	m := Of(sh).lsp
	var revision uint64
	if m != nil {
		revision = m.DiagnosticsRevision()
	}
	entries := diagnosticsOnLine(m, s.currentPath, hit.Line)
	if len(entries) == 0 {
		return core.SetStatus("No diagnostics on this line")
	}
	// The panel has a title, footer, and two border rows. Fit within the active
	// editor in split layouts as well as within the overall frame.
	width := min(80, s.w-panelChrome, s.editorPanel.w-panelChrome)
	height := min(18, s.h-4, s.editorPanel.h-4)
	if width < 4 || height < 1 {
		return core.SetStatus("Window too small for diagnostics")
	}
	p := &diagnosticPopupUI{
		editor: s.editor, manager: m, path: s.currentPath, seq: s.editor.EditSeq(),
		caret: s.editor.CursorPosition(), line: hit.Line, x: hit.X, y: hit.Y,
		diagnostics: entries, revision: revision, width: width,
	}
	for i, d := range entries {
		if i > 0 {
			p.rows = append(p.rows, "")
		}
		meta := fmt.Sprintf("%s · %d:%d", severityName(d.Severity), d.Line+1, d.Character+1)
		if d.Source != "" {
			meta += " · " + d.Source
		}
		if d.Code != "" {
			meta += " " + d.Code
		}
		_, color := diagnosticMark(d.Severity)
		for _, row := range strings.Split(ansi.Hardwrap(diffDisplayText(meta), width, true), "\n") {
			p.rows = append(p.rows, lipgloss.NewStyle().Foreground(color).Render(row))
		}
		// Split before sanitizing controls, preserving server-provided line breaks
		// while never interpreting terminal escapes in diagnostic text.
		for _, line := range strings.Split(strings.ReplaceAll(d.Message, "\r\n", "\n"), "\n") {
			p.rows = append(p.rows, strings.Split(ansi.Hardwrap(diffDisplayText(line), width, true), "\n")...)
		}
	}
	p.height = min(height, len(p.rows))
	// Leave the clicked marker exposed whenever a side has room for a panel.
	anchorY := hit.Y - s.editorPanel.y
	if room := max(anchorY, s.editorPanel.h-anchorY-1); room >= 5 {
		p.height = min(p.height, room-4)
	}
	p.popup = &components.FloatingPopup{Content: p.view}
	s.diagnosticPopup = p
	s.placeDiagnosticPopup(sh)
	return core.Action{}
}

func (p *diagnosticPopupUI) view() string {
	clip := func(text string) string { return ansi.Truncate(text, p.width, "…") }
	lines := []string{core.AccentStyle().Render(clip(fmt.Sprintf("%s:%d · Diagnostics", diffDisplayText(filepath.Base(p.path)), p.line+1)))}
	lines = append(lines, p.rows[p.top:p.top+p.height]...)
	footer := fmt.Sprintf("↑↓/PgUp/PgDn scroll · Esc close · %d–%d/%d", p.top+1, p.top+p.height, len(p.rows))
	lines = append(lines, core.MutedStyle().Render(clip(footer)))
	return components.PopupPanel(strings.Join(lines, "\n"), p.width)
}

func (s *homeScreen) placeDiagnosticPopup(sh *core.Shared) (x, y, w, h int) {
	p := s.diagnosticPopup
	w, h = p.width+panelChrome, p.height+4
	x, y = s.caretPopup(p.x, p.y-sh.BodyY(), false)(s.w, s.h, w, h)
	x, y = max(0, min(x, s.w-w)), max(0, min(y, s.h-h))
	p.popup.Placement = func(int, int, int, int) (int, int) { return x, y }
	return x, y + sh.BodyY(), w, h
}

func (s *homeScreen) diagnosticPopupInput(sh *core.Shared, msg tea.Msg) (core.Action, bool) {
	s.dismissInvalidDiagnosticPopup()
	p := s.diagnosticPopup
	if p == nil {
		return core.Action{}, false
	}
	scroll := func(delta int) (core.Action, bool) {
		p.top = max(0, min(p.top+delta, len(p.rows)-p.height))
		return core.Action{}, true
	}
	contains := func(x, y int) bool {
		px, py, w, h := s.placeDiagnosticPopup(sh)
		return x >= px && x < px+w && y >= py && y < py+h
	}
	switch m := msg.(type) {
	case tea.KeyPressMsg:
		switch m.String() {
		case "esc":
			s.closeDiagnosticPopup()
			return core.Action{}, true
		case "up":
			return scroll(-1)
		case "down":
			return scroll(1)
		case "pgup":
			return scroll(-max(1, p.height-1))
		case "pgdown":
			return scroll(max(1, p.height-1))
		}
		s.closeDiagnosticPopup()
	case tea.MouseWheelMsg:
		if contains(m.X, m.Y) {
			switch m.Button {
			case tea.MouseWheelUp:
				return scroll(-3)
			case tea.MouseWheelDown:
				return scroll(3)
			}
			return core.Action{}, true
		}
		s.closeDiagnosticPopup()
	case tea.MouseClickMsg:
		if contains(m.X, m.Y) {
			return core.Action{}, true
		}
		s.closeDiagnosticPopup()
	case tea.PasteMsg, tea.BlurMsg:
		s.closeDiagnosticPopup()
	}
	return core.Action{}, false
}

func (s *homeScreen) viewDiagnosticPopup(sh *core.Shared, body string) string {
	s.dismissInvalidDiagnosticPopup()
	if s.diagnosticPopup == nil {
		return body
	}
	s.placeDiagnosticPopup(sh)
	return s.diagnosticPopup.popup.ViewOver(body, s.w, s.h)
}
