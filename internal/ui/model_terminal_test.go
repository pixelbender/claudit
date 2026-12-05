package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/pixelbender/claudit/internal/protocol"
)

func TestTerminalStatusLifecycle(t *testing.T) {
	m, _ := modelTitleNew(t)
	check := func(state tea.ProgramState, progress tea.ProgressBarState) {
		t.Helper()
		v := m.View()
		if v.ProgramStatus == nil || v.ProgramStatus.State != state || v.ProgramStatus.App != "claudit" {
			t.Fatalf("program status: %+v, want %s", v.ProgramStatus, state)
		}
		if progress == tea.ProgressBarNone {
			if v.ProgressBar != nil {
				t.Fatalf("unexpected progress: %+v", v.ProgressBar)
			}
		} else if v.ProgressBar == nil || v.ProgressBar.State != progress {
			t.Fatalf("progress: %+v, want %v", v.ProgressBar, progress)
		}
	}
	check(tea.ProgramStateIdle, tea.ProgressBarNone)
	modelResumeSubmit(m, "Work on this")
	check(tea.ProgramStateWorking, tea.ProgressBarIndeterminate)
	modelEvents(m, protocol.PermissionRequest{RequestID: "p1", ToolName: "Bash", Input: map[string]any{"command": "ls"}})
	check(tea.ProgramStateBlocked, tea.ProgressBarWarning)
	if m.View().ProgramStatus.Kind != tea.ProgramStatusKindPermission {
		t.Fatal("missing permission kind")
	}
	m.Popup, m.Status.State = nil, "thinking"
	m.Update(tea.BlurMsg{})
	modelEvents(m, protocol.Result{})
	check(tea.ProgramStateDone, tea.ProgressBarDefault)
	m.Update(tea.FocusMsg{})
	check(tea.ProgramStateIdle, tea.ProgressBarNone)
	modelResumeSubmit(m, "Try again")
	modelEvents(m, protocol.Result{IsError: true})
	check(tea.ProgramStateError, tea.ProgressBarError)
	modelResumeSubmit(m, "Recover")
	check(tea.ProgramStateWorking, tea.ProgressBarIndeterminate)
	modelEvents(m, protocol.Exited{Err: errors.New("crashed")})
	check(tea.ProgramStateError, tea.ProgressBarError)
}

func TestTerminalStatusCancelAndQuestion(t *testing.T) {
	m, _ := modelTitleNew(t)
	modelResumeSubmit(m, "Work")
	m.Update(tea.BlurMsg{})
	m.interrupting = true
	modelEvents(m, protocol.Result{IsError: true, Text: "Interrupted"})
	if p := m.View().ProgramStatus; p.State != tea.ProgramStateIdle {
		t.Fatalf("cancellation reported as completion or failure: %+v", p)
	}
	m.Status.State, m.Popup = "waiting for you", &QuestionPopup{}
	if p := m.View().ProgramStatus; p.State != tea.ProgramStateBlocked || p.Kind != tea.ProgramStatusKindQuestion {
		t.Fatalf("question: %+v", p)
	}
}

func TestITermStatusRefreshAndClear(t *testing.T) {
	m, _ := modelTitleNew(t)
	m.iterm, m.Status.Busy = true, true
	read := func(cmd tea.Cmd) string {
		t.Helper()
		if cmd == nil {
			t.Fatal("missing terminal report")
		}
		return Filter(m, cmd()).(tea.RawMsg).Msg.(string)
	}
	seq := read(m.reportTerminal())
	if !strings.Contains(seq, "status=Working;") || !strings.Contains(seq, "\x1b]9;4;3;0\x07") {
		t.Fatalf("working status: %q", seq)
	}
	if m.reportTerminal() != nil {
		t.Fatal("unchanged state reported every frame")
	}
	m.Now = m.Now.Add(10 * time.Second)
	if got := read(m.reportTerminal()); got != seq {
		t.Fatalf("heartbeat: %q", got)
	}
	m.Status.Busy, m.unseen = false, titleDone
	seq = read(m.reportTerminal())
	if !strings.Contains(seq, "status=Done;") || !strings.Contains(seq, "\x1b]9;4;1;100\x07") {
		t.Fatalf("done status: %q", seq)
	}
	m.unseen = ""
	if seq = read(m.reportTerminal()); !strings.Contains(seq, "status=Idle;") || !strings.Contains(seq, "\x1b]9;4;0\x07") {
		t.Fatalf("idle status: %q", seq)
	}
	if got := ResetTerminalStatus(); got != "\x1b]7501;state=clear\x07\x1b]21337;indicator=;status=;status-color=;detail=\x07" {
		t.Fatalf("reset: %q", got)
	}
}

func TestTerminalStatusOwnPicker(t *testing.T) {
	m, _ := modelTitleNew(t)
	m.Popup = &ResumePopup{}
	if p := m.View().ProgramStatus; p == nil || p.State != tea.ProgramStateIdle {
		t.Fatalf("a user-opened picker is not a request from the agent: %+v", p)
	}
}

func TestTerminalStatusKeepsOutstandingRequest(t *testing.T) {
	m, _ := modelTitleNew(t)
	modelResumeSubmit(m, "Work")
	modelEvents(m, protocol.PermissionRequest{RequestID: "p1", ToolName: "Bash", Input: map[string]any{"command": "ls"}})
	modelEvents(m, protocol.Result{}) // main finishes while a worker still needs permission
	if p := m.View().ProgramStatus; p.State != tea.ProgramStateBlocked || p.Kind != tea.ProgramStatusKindPermission {
		t.Fatalf("outstanding permission was hidden: %+v", p)
	}
	if title := modelTitle(m); !strings.HasPrefix(title, "? ") {
		t.Fatalf("request missing from title: %q", title)
	}
	m.queue, m.Popup = []Popup{m.Popup}, &ResumePopup{}
	if p := m.View().ProgramStatus; p.State != tea.ProgramStateBlocked {
		t.Fatalf("queued request hidden: %+v", p)
	}
}

func TestITermStatusLateCommandUsesCurrentState(t *testing.T) {
	m, _ := modelTitleNew(t)
	m.iterm, m.Status.Busy = true, true
	working := m.reportTerminal()
	m.Status.Busy, m.Status.Alert = false, true
	failed := m.reportTerminal()
	for _, cmd := range []tea.Cmd{failed, working} { // commands may complete out of order
		seq := Filter(m, cmd()).(tea.RawMsg).Msg.(string)
		if !strings.Contains(seq, "status=Error;") || strings.Contains(seq, "status=Working;") {
			t.Fatalf("stale report: %q", seq)
		}
	}
}

func TestTerminalStatusResumeClearsOldFailure(t *testing.T) {
	m, _ := modelResumeNew(t)
	m.Status.Alert, m.unseen = true, titleFailed
	modelResumeSubmit(m, "/resume a1")
	modelEvents(m, protocol.Init{SessionID: "a1", Model: "m"})
	if m.Status.Alert || m.unseen != "" || m.View().ProgramStatus.State == tea.ProgramStateError {
		t.Fatalf("resumed healthy session kept old failure: %+v, unseen %q", m.Status, m.unseen)
	}
}
