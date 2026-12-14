package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/pixelbender/claudit/internal/ide"
)

// modelPathSettle draws m and looks for the paths its chat names, as the program would.
func modelPathSettle(m *Model) {
	m.View()
	for cmd := m.paths.ask(); cmd != nil; cmd = m.paths.ask() {
		m.Update(cmd())
		m.View()
	}
}

// modelPathClick clicks where text starts on the screen once the paths are found, and plays
// what the press and the release start.
func modelPathClick(t *testing.T, m *Model, text string) {
	t.Helper()
	modelPathSettle(m)
	x, y := modelMouseAt(t, m, text)
	_, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	modelResumeRun(m, cmd)
	_, cmd = m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	modelResumeRun(m, cmd)
}

// modelPathRow is the explorer's row of path; false when it shows none.
func modelPathRow(st *ide.State, path string) (ide.TreeRow, bool) {
	i := slices.IndexFunc(st.Tree, func(r ide.TreeRow) bool { return r.Path == path })
	if i < 0 {
		return ide.TreeRow{}, false
	}
	return st.Tree[i], true
}

// A click on a file of the project opens it in the file view, as a click in the explorer does,
// its row revealed in the explorer, the line it names or not.
func TestModelPathOpens(t *testing.T) {
	m, _ := modelMouseNew(t)
	root := m.Sim.State().Root
	file := chatPathMake(t, root, "internal/ui/chat.go")
	other := chatPathMake(t, root, "docs/notes.md")
	m.local("See internal/ui/chat.go:590 and docs/notes.md.")
	modelPathSettle(m)
	x, y := modelMouseAt(t, m, "internal/ui/chat.go:590")
	m.Update(tea.MouseClickMsg{X: x - 1, Y: y, Button: tea.MouseLeft}) // the blank before it
	m.Update(tea.MouseReleaseMsg{X: x - 1, Y: y, Button: tea.MouseLeft})
	if v := m.Sim.State().Viewed; v != "" {
		t.Fatalf("a click beside the path opened %q", v)
	}
	modelPathClick(t, m, "internal/ui/chat.go:590")
	st := m.Sim.State()
	if st.Viewed != file || st.FindTab(file) == nil || st.FindTab(file).Buf.Text() != "x" {
		t.Fatalf("viewed %q, want %q", st.Viewed, file)
	}
	if _, ok := modelPathRow(st, file); !ok {
		t.Errorf("the file is not revealed in the explorer: %+v", st.Tree)
	}
	if dir, _ := modelPathRow(st, filepath.Dir(file)); !dir.Expanded {
		t.Errorf("its folder is folded: %+v", dir)
	}
	modelPathClick(t, m, "docs/notes.md")
	if st.Viewed != other {
		t.Errorf("viewed %q, want %q", st.Viewed, other)
	}
	if modelResumeSaid(m, "Error") {
		t.Errorf("an open failed: %+v", m.Chat)
	}
}

// A folder is no link: a click on its name opens nothing and unfolds nothing.
func TestModelPathFolder(t *testing.T) {
	m, _ := modelMouseNew(t)
	root := m.Sim.State().Root
	chatPathMake(t, root, "out/deep/a.png")
	m.local("Made out/deep/ for you.")
	modelPathClick(t, m, "out/deep/")
	st := m.Sim.State()
	if row, _ := modelPathRow(st, filepath.Join(root, "out")); row.Expanded || st.Viewed != "" || modelResumeSaid(m, "Error") {
		t.Errorf("a click on a folder: row %+v, viewed %q, chat %+v", row, st.Viewed, m.Chat)
	}
}

// On a screen too low for the IDE, where a file would open out of sight, no path is underlined or
// looked at; where the screen grows high enough, they are.
func TestModelPathNoIDE(t *testing.T) {
	m, _ := modelMouseNew(t)
	file := chatPathMake(t, m.Sim.State().Root, "docs/notes.md")
	m.local("Read docs/notes.md")
	links := func() int {
		n := 0
		for _, mk := range m.chatLines.marks {
			n += len(mk.links)
		}
		return n
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: drawIDEH - 4})
	m.View()
	if links() != 0 || m.paths.ask() != nil {
		t.Errorf("on a low screen: %d links, or a path is looked for", links())
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	modelPathClick(t, m, "docs/notes.md")
	if v := m.Sim.State().Viewed; v != file || links() != 1 {
		t.Errorf("on a high screen: viewed %q, %d links", v, links())
	}
}

// A file swapped for a link that leads out of the project since it was drawn is not opened.
func TestModelPathSwapped(t *testing.T) {
	m, _ := modelMouseNew(t)
	root := m.Sim.State().Root
	file := chatPathMake(t, root, "out/b.txt")
	secret := chatPathMake(t, filepath.Dir(root), "sib/secret.txt")
	m.local("Made out/b.txt")
	modelPathSettle(m)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, file); err != nil {
		t.Skip("no links here:", err)
	}
	modelPathClick(t, m, "out/b.txt")
	st := m.Sim.State()
	if !modelResumeSaid(m, "Error: open out/b.txt: ") || st.Viewed != "" || st.FindTab(secret) != nil || st.FindTab(file) != nil {
		t.Errorf("viewed %q, chat %+v", st.Viewed, m.Chat)
	}
}

// A drag over a path selects it and opens nothing; a click on a word not on disk opens nothing.
func TestModelPathDrag(t *testing.T) {
	m, _ := modelMouseNew(t)
	chatPathMake(t, m.Sim.State().Root, "docs/notes.md")
	m.local("Read docs/notes.md and docs/gone.md")
	modelPathSettle(m)
	x, y := modelMouseAt(t, m, "docs/notes.md")
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: x + 5, Y: y, Button: tea.MouseLeft})
	m.View()
	_, cmd := m.Update(tea.MouseReleaseMsg{X: x + 5, Y: y, Button: tea.MouseLeft})
	if v := m.Sim.State().Viewed; v != "" {
		t.Errorf("a drag opened %q", v)
	}
	if cmd == nil {
		t.Error("a drag over a path copies nothing")
	}
	modelPathClick(t, m, "docs/gone.md")
	if v := m.Sim.State().Viewed; v != "" || modelResumeSaid(m, "Error") {
		t.Errorf("a path not there opened %q: %+v", v, m.Chat)
	}
}

// A file gone since it was drawn says so in the chat, and is not added to the explorer.
func TestModelPathGone(t *testing.T) {
	m, _ := modelMouseNew(t)
	gone := chatPathMake(t, m.Sim.State().Root, "out/b.txt")
	m.local("Made out/b.txt")
	modelPathSettle(m)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	modelPathClick(t, m, "out/b.txt")
	st := m.Sim.State()
	if !modelResumeSaid(m, "Error: open out/b.txt: ") || st.Viewed != "" {
		t.Errorf("viewed %q, chat %+v", st.Viewed, m.Chat)
	}
	if _, ok := modelPathRow(st, gone); ok {
		t.Error("a file gone shows in the explorer")
	}
}

// A file that is there but cannot be read says so in the chat, and is not shown.
func TestModelPathUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a file is readable here whatever its mode")
	}
	m, _ := modelMouseNew(t)
	file := chatPathMake(t, m.Sim.State().Root, "out/c.txt")
	m.local("Made out/c.txt")
	modelPathSettle(m)
	if err := os.Chmod(file, 0); err != nil {
		t.Fatal(err)
	}
	modelPathClick(t, m, "out/c.txt")
	if st := m.Sim.State(); !modelResumeSaid(m, "Error: open out/c.txt: ") || st.Viewed != "" {
		t.Errorf("viewed %q, chat %+v", st.Viewed, m.Chat)
	}
}

// A path on a Bash call's line is no link: a click on it shows where the call ran, as before.
func TestModelPathBashLine(t *testing.T) {
	m, _ := modelMouseNew(t)
	chatPathMake(t, m.Sim.State().Root, "out/log.txt")
	m.Chat = append(m.Chat, ChatEntry{Kind: AssistantEntry, Bash: true, Call: "b1", Text: "Read out/log.txt"})
	modelPathClick(t, m, "out/log.txt")
	if v := m.Sim.State().Viewed; v != "" {
		t.Errorf("a click on a Bash line opened %q", v)
	}
}

// A path outside the project is no link: a click on it opens nothing.
func TestModelPathOutside(t *testing.T) {
	m, _ := modelMouseNew(t)
	chatPathMake(t, filepath.Dir(m.Sim.State().Root), "sib/x.md")
	m.local("See ../sib/x.md there")
	modelPathClick(t, m, "../sib/x.md")
	if v := m.Sim.State().Viewed; v != "" {
		t.Errorf("a path outside the project opened %q", v)
	}
}

// A path in a ! command claude suggests or in a block of code is a part of it: a click on it puts
// the command in the prompt, or copies the block, and opens nothing.
func TestModelPathInCommand(t *testing.T) {
	m, _ := modelMouseNew(t)
	root := m.Sim.State().Root
	chatPathMake(t, root, "docs/a.md")
	chatPathMake(t, root, "docs/b.md")
	m.Chat = []ChatEntry{{Kind: AssistantEntry, Text: "Run `! cat docs/a.md` or read\n```\nless docs/b.md\n```"}}
	modelPathClick(t, m, "docs/a.md")
	if got, v := string(m.Input.Text), m.Sim.State().Viewed; got != "!cat docs/a.md" || v != "" {
		t.Fatalf("a click on a path in a command: prompt %q, viewed %q", got, v)
	}
	m.Input = Input{}
	modelPathSettle(m)
	x, y := modelMouseAt(t, m, "docs/b.md")
	if cmd := modelCodeRelease(m, x, y); cmd == nil || m.sel.text != "less docs/b.md" || m.Sim.State().Viewed != "" {
		t.Errorf("a click on a path in a block: copied %q, viewed %q", m.sel.text, m.Sim.State().Viewed)
	}
	m.PanelFocus = true // a click that takes the keys back from a pane copies nothing, nor opens
	modelPathClick(t, m, "docs/b.md")
	if v := m.Sim.State().Viewed; v != "" || m.PanelFocus {
		t.Errorf("a click on a path in a block from a pane: viewed %q, focus %v", v, m.PanelFocus)
	}
}
