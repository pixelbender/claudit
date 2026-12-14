package ui

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi/kitty"

	"github.com/pixelbender/claudit/internal/picture"
	"github.com/pixelbender/claudit/internal/protocol"
)

// raws collects what the messages of cmd print raw, through batches.
func raws(cmd tea.Cmd) []string {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case tea.RawMsg:
		return []string{msg.Msg.(string)}
	case tea.BatchMsg:
		var out []string
		for _, c := range msg {
			out = append(out, raws(c)...)
		}
		return out
	}
	return nil
}

// Only a terminal that may draw pictures is asked; its OK in true colour turns them on, and a
// new size then asks for the cell's size again.
func TestPicturesAsked(t *testing.T) {
	if cmd := askPictures(func(string) string { return "" }); cmd != nil {
		t.Fatal("an unknown terminal asked")
	}
	ghostty := func(k string) string { return map[string]string{"TERM_PROGRAM": "ghostty"}[k] }
	if got := raws(askPictures(ghostty)); len(got) != 1 || got[0] != picture.Query() {
		t.Fatalf("ghostty: %q", got)
	}

	m := New(func(protocol.Outbound) {}, t.TempDir(), false)
	asked := func() bool {
		_, cmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
		for _, s := range raws(cmd) {
			if s == picture.AskCell {
				return true
			}
		}
		return false
	}
	if asked() {
		t.Fatal("the cell size asked of a terminal without pictures")
	}
	m.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	m.Update(uv.KittyGraphicsEvent{Options: kitty.Options{ID: 31}, Payload: []byte("OK")}) // the query's id
	if !m.pictures.Kitty() || !asked() {
		t.Fatalf("kitty %v after OK", m.pictures.Kitty())
	}
}

// kittyModel is a model whose pictures draw with kitty, with one shown at path that the terminal
// has been sent.
func kittyModel(t *testing.T) (m *Model, path string, draw func(w, h int)) {
	t.Helper()
	m = New(func(protocol.Outbound) {}, t.TempDir(), false)
	m.pictures.SetProfile(colorprofile.TrueColor)
	m.pictures.Answer(31, "OK")
	m.pictures.SetCell(10, 20)
	path = filepath.Join(t.TempDir(), "p.png")
	img := image.NewRGBA(image.Rect(0, 0, 40, 40))
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	draw = func(w, h int) {
		m.pictures.Frame()
		m.pictures.Draw(path, w, h)
		m.pictures.Wait()
	}
	draw(30, 11) // decodes
	draw(30, 11) // encodes
	return m, path, draw
}

// msgsOf runs the commands of cmd, through batches, and returns what they give.
func msgsOf(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range b {
			out = append(out, msgsOf(c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

// Commands finish in any order, so a picture's sequences are not carried by them: each Update
// returns a marker, Filter resolves a marker to everything queued so far, in the order of the
// Updates, and one that finds nothing left is dropped.
func TestPictureSequencesKeepOrder(t *testing.T) {
	m, _, draw := kittyModel(t)
	_, first := m.Update(tea.FocusMsg{}) // sends the picture
	draw(30, 2)
	_, second := m.Update(tea.FocusMsg{}) // a new size

	var markers []tea.Msg
	for _, cmd := range []tea.Cmd{first, second} {
		for _, msg := range msgsOf(cmd) {
			if _, ok := msg.(picturesMsg); !ok {
				t.Fatalf("an Update returned %T, not the marker", msg)
			}
			markers = append(markers, msg)
		}
	}
	if len(markers) != 2 {
		t.Fatalf("%d markers", len(markers))
	}
	// The second marker is resolved first, as when its command finished first.
	raw, ok := Filter(m, markers[1]).(tea.RawMsg)
	if !ok {
		t.Fatalf("marker resolved to %T", Filter(m, markers[1]))
	}
	got := raw.Msg.(string)
	data, resize := strings.Index(got, "f=100,"), strings.Index(got, "a=d,d=i,")
	if data < 0 || resize < data || strings.Count(got, "a=p,") != 2 {
		t.Fatalf("the data must go before the new placement: %.200q", got)
	}
	if msg := Filter(m, markers[0]); msg != nil {
		t.Fatalf("the first marker found %v after the second took all", msg)
	}
}

// A quit deletes the pictures before it ends the program, which leaves the alternate screen
// after that: the deletion of ids there would hit the main screen's images.
func TestQuitDeletesPicturesFirst(t *testing.T) {
	if _, ok := New(func(protocol.Outbound) {}, t.TempDir(), false).quit()().(tea.QuitMsg); !ok {
		t.Fatal("a quit without pictures is not tea.Quit")
	}
	m, _, _ := kittyModel(t)
	m.pictures.Flush() // the picture is sent
	m.pictures.Drain()
	_, cmd := m.slashCommand("/exit", "exit")
	seq := reflect.ValueOf(cmd())
	if seq.Kind() != reflect.Slice || seq.Len() != 2 {
		t.Fatalf("a quit is %v", seq)
	}
	first, second := seq.Index(0).Interface().(tea.Cmd)(), seq.Index(1).Interface().(tea.Cmd)()
	if _, ok := first.(picturesMsg); !ok {
		t.Fatalf("the first step is %T", first)
	}
	if _, ok := second.(tea.QuitMsg); !ok {
		t.Fatalf("the second step is %T", second)
	}
	raw, ok := Filter(m, first).(tea.RawMsg)
	if !ok || !strings.Contains(raw.Msg.(string), "a=d,d=I,") {
		t.Fatalf("the marker resolved to %v", Filter(m, first))
	}
}
