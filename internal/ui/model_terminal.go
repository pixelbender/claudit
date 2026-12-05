package ui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/pixelbender/claudit/internal/theme"
)

// programStatus describes actual work; opening a local picker does not block the agent.
func (m *Model) programStatus() *tea.ProgramStatus {
	p := &tea.ProgramStatus{App: "claudit", State: tea.ProgramStateIdle, Message: "Idle"}
	switch {
	case m.Status.State == "exited":
		p.Message = "Exited"
		if m.exitReport != "" {
			p.State, p.Message = tea.ProgramStateError, "Error"
		}
	case m.waitingKind() != "":
		p.State, p.Message = tea.ProgramStateBlocked, "Waiting for input"
		p.Kind = m.waitingKind()
		switch p.Kind {
		case tea.ProgramStatusKindPermission:
			p.Message = "Waiting for permission"
		case tea.ProgramStatusKindQuestion:
			p.Message = "Waiting for answer"
		}
	case m.Status.Busy || m.Status.Agents > 0 || m.bangRun != nil || m.Status.State == "starting":
		p.State, p.Message = tea.ProgramStateWorking, "Working"
	case m.Status.Alert || m.unseen == titleFailed:
		p.State, p.Message = tea.ProgramStateError, "Error"
	case m.unseen == titleDone:
		p.State, p.Message = tea.ProgramStateDone, "Done"
	}
	return p
}

func (m *Model) waitingKind() tea.ProgramStatusKind {
	kind := func(p Popup) tea.ProgramStatusKind {
		switch p.(type) {
		case *PermissionPopup:
			return tea.ProgramStatusKindPermission
		case *QuestionPopup:
			return tea.ProgramStatusKindQuestion
		}
		return ""
	}
	if k := kind(m.Popup); k != "" {
		return k
	}
	for _, p := range m.queue {
		if k := kind(p); k != "" {
			return k
		}
	}
	return ""
}

func terminalProgress(state tea.ProgramState) *tea.ProgressBar {
	switch state {
	case tea.ProgramStateWorking:
		return tea.NewProgressBar(tea.ProgressBarIndeterminate, 0)
	case tea.ProgramStateBlocked:
		return tea.NewProgressBar(tea.ProgressBarWarning, 0)
	case tea.ProgramStateDone:
		return tea.NewProgressBar(tea.ProgressBarDefault, 100)
	case tea.ProgramStateError:
		return tea.NewProgressBar(tea.ProgressBarError, 100)
	}
	return nil
}

// iTermStatus uses fixed labels, so prompts and session names never enter the status protocol.
func iTermStatus(p *tea.ProgramStatus) string {
	color := theme.Dim
	switch p.State {
	case tea.ProgramStateWorking:
		color = theme.Blue
	case tea.ProgramStateBlocked:
		color = theme.Warn
	case tea.ProgramStateDone:
		color = theme.OK
	case tea.ProgramStateError:
		color = theme.Err
	}
	r, g, b, _ := color.RGBA()
	return fmt.Sprintf("\x1b]21337;indicator=#%02x%02x%02x;status=%s;status-color=;detail=\x07", r/257, g/257, b/257, p.Message)
}

// reportTerminal refreshes iTerm's progress before its 15-second expiry. Rex reports are
// emitted by Bubble Tea from View.ProgramStatus and need no heartbeat.
func (m *Model) reportTerminal() tea.Cmd {
	if !m.iterm {
		return nil
	}
	p := m.programStatus()
	seq := iTermStatus(p)
	active := p.State == tea.ProgramStateWorking || p.State == tea.ProgramStateBlocked
	if seq == m.terminalLast && (!active || m.Now.Sub(m.terminalAt) < 10*time.Second) {
		return nil
	}
	m.terminalLast, m.terminalAt = seq, m.Now
	return func() tea.Msg { return terminalReportMsg{} }
}

// Filter resolves this marker to the current state on the event loop, immediately before
// Bubble Tea writes it. Commands may finish out of order; captured escape strings can go stale.
type terminalReportMsg struct{}

func (m *Model) terminalReport() string {
	p := m.programStatus()
	seq := iTermStatus(p)
	if bar := terminalProgress(p.State); bar != nil {
		seq += fmt.Sprintf("\x1b]9;4;%d;%d\x07", bar.State, bar.Value)
	} else {
		seq += ansi.ResetProgressBar
	}
	return seq
}

// ResetTerminalStatus clears native state when the TUI gives the terminal back to the shell.
func ResetTerminalStatus() string {
	return ansi.ClearProgramStatus + "\x1b]21337;indicator=;status=;status-color=;detail=\x07"
}
