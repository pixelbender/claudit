package picture

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

var (
	red  = color.RGBA{R: 255, A: 255}
	blue = color.RGBA{B: 255, A: 255}
)

// stripes is a w×h picture of rows red and blue in turn, starting red.
func stripes(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if y%2 == 0 {
				img.Set(x, y, red)
			} else {
				img.Set(x, y, blue)
			}
		}
	}
	return img
}

func pngData(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.WriteFile(path, pngData(t, img), 0o644); err != nil {
		t.Fatal(err)
	}
}

// drawn draws path in a fresh frame and waits for what that started.
func drawn(c *Cache, path string, w, h int) []string {
	c.Frame()
	lines := c.Draw(path, w, h)
	c.Wait()
	return lines
}

func plain(lines []string) string { return ansi.Strip(strings.Join(lines, "\n")) }

func TestIs(t *testing.T) {
	for path, want := range map[string]bool{"a.png": true, "B.JPG": true, "c.jpeg": true, "d.gif": true, "e.webp": true,
		"f.svg": false, "g.go": false, "png": false, "h.png.txt": false} {
		if Is(path) != want {
			t.Errorf("Is(%q) = %v", path, !want)
		}
	}
}

// A picture fills as much of the box as its shape lets it, and never more than its pixels.
func TestFit(t *testing.T) {
	tests := []struct {
		w, h, cols, rows int
		cell             image.Point
		c, r             int
	}{
		{1000, 1000, 100, 30, image.Pt(8, 16), 60, 30}, // square: 480×480 pixels of screen
		{1600, 100, 50, 20, image.Pt(8, 16), 50, 2},    // wide: the width decides
		{100, 1600, 50, 20, image.Pt(8, 16), 3, 20},    // tall: the height decides
		{10, 10, 80, 40, image.Pt(8, 16), 1, 1},        // tiny: not blown up
		{40, 40, 80, 40, image.Pt(10, 20), 4, 2},       // not blown up beyond its pixels
		{100, 50, 80, 40, image.Pt(1, 2), 80, 20},      // half blocks: a cell is 1×2 pixels
		{4, 4, 20, 9, image.Pt(1, 2), 4, 2},
		{0, 10, 80, 40, image.Pt(1, 2), 0, 0},
		{10, 10, 0, 40, image.Pt(1, 2), 0, 0},
	}
	for _, tt := range tests {
		if c, r := fit(tt.w, tt.h, tt.cols, tt.rows, tt.cell); c != tt.c || r != tt.r {
			t.Errorf("fit(%d×%d in %d×%d of %v) = %d×%d, want %d×%d", tt.w, tt.h, tt.cols, tt.rows, tt.cell, c, r, tt.c, tt.r)
		}
	}
}

// Each placeholder cell names its row, then its column, by diacritic; the id is the colour.
func TestPlaceholders(t *testing.T) {
	lines := placeholders(0x010203, 3, 2)
	if len(lines) != 2 {
		t.Fatalf("%d rows", len(lines))
	}
	marks := []rune{0x0305, 0x030d, 0x030e} // kitty's diacritics for 0, 1, 2
	for r, l := range lines {
		if !strings.Contains(l, "38;2;1;2;3m") {
			t.Errorf("row %d: no id colour in %q", r, l)
		}
		var want []rune
		for c := range 3 {
			want = append(want, 0x10eeee, marks[r], marks[c])
		}
		if got := ansi.Strip(l); got != string(want) {
			t.Errorf("row %d = %q, want %q", r, got, string(want))
		}
		if w := ansi.StringWidth(l); w != 3 {
			t.Errorf("row %d is %d cells wide", r, w)
		}
	}
}

var apc = regexp.MustCompile(`\x1b_G([^;\x1b]*)(?:;([^\x1b]*))?\x1b\\`)

// An image goes in chunks of at most 4096 bytes of base64, the keys on the first, m=1 on all but
// the last; together they are the PNG of the picture.
func TestTransmit(t *testing.T) {
	noise, x := image.NewRGBA(image.Rect(0, 0, 64, 64)), uint32(1)
	for i := range noise.Pix {
		x = x*1664525 + 1013904223 // PNG cannot squeeze it below a chunk
		noise.Pix[i] = byte(x >> 24)
	}
	seq := transmit(noise, 7)
	chunks := apc.FindAllStringSubmatch(seq, -1)
	if len(chunks) < 2 || strings.Join(apc.FindAllString(seq, -1), "") != seq {
		t.Fatalf("%d chunks in %d bytes", len(chunks), len(seq))
	}
	keys := map[string]bool{}
	for _, kv := range strings.Split(chunks[0][1], ",") {
		keys[kv] = true
	}
	for _, kv := range []string{"q=2", "i=7", "f=100", "m=1"} { // a=t, the default, is left out
		if !keys[kv] {
			t.Errorf("first chunk %q lacks %s", chunks[0][1], kv)
		}
	}
	for _, kv := range []string{"a=T", "a=p", "U=1", "c=3", "r=2"} { // the data only: the placement is put's
		if keys[kv] {
			t.Errorf("first chunk %q has %s", chunks[0][1], kv)
		}
	}
	var payload string
	for i, ch := range chunks {
		want := "q=2,m=1"
		switch {
		case i == len(chunks)-1:
			want = "q=2,m=0"
		case i == 0:
			want = chunks[0][1]
		}
		if ch[1] != want || len(ch[2]) > 4096 {
			t.Errorf("chunk %d: keys %q, %d bytes", i, ch[1], len(ch[2]))
		}
		payload += ch[2]
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != 64 || cfg.Height != 64 {
		t.Fatalf("payload: %v %+v", err, cfg)
	}
}

func TestRemoveAndQuery(t *testing.T) {
	if got := remove(7); got != "\x1b_Ga=d,d=I,i=7,q=2\x1b\\" {
		t.Errorf("remove = %q", got)
	}
	if got := unput(7); got != "\x1b_Ga=d,d=i,i=7,q=2\x1b\\" {
		t.Errorf("unput = %q", got)
	}
	if got := put(7, span{3, 2}); got != "\x1b_Ga=p,U=1,i=7,c=3,r=2,q=2\x1b\\" {
		t.Errorf("put = %q", got)
	}
	if got := Query(); got != "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\\x1b[16t" {
		t.Errorf("Query = %q", got)
	}
}

// Kitty, Ghostty and cmux (Ghostty's renderer, its own TERM) are asked, directly or over ssh; tmux, screen, zellij, Konsole and the others
// are not, and neither is a terminal that only keeps kitty's window id.
func TestPossible(t *testing.T) {
	tests := []struct {
		env  map[string]string
		want bool
	}{
		{map[string]string{"TERM_PROGRAM": "ghostty", "TERM": "xterm-ghostty"}, true},
		{map[string]string{"TERM_PROGRAM": "ghostty"}, true},
		{map[string]string{"TERM": "xterm-ghostty"}, true}, // over ssh
		{map[string]string{"TERM": "xterm-kitty", "KITTY_WINDOW_ID": "1"}, true},
		{map[string]string{"TERM": "xterm-kitty"}, true},
		{map[string]string{"TERM": "xterm-kitty", "TERM_PROGRAM": "kitty"}, true},
		{map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "kitty"}, true},
		{map[string]string{"TERM": "xterm-256color", "KITTY_WINDOW_ID": "1"}, false}, // the id alone
		{map[string]string{"KITTY_WINDOW_ID": "1"}, false},
		{map[string]string{"TERM_PROGRAM": "ghostty", "TERM": "xterm-256color"}, false},
		{map[string]string{"TERM_PROGRAM": "ghostty", "TERM": "xterm-256color", "CMUX_SURFACE_ID": "E7"}, true}, // cmux
		{map[string]string{"TERM_PROGRAM": "ghostty", "TERM": "xterm-256color", "CMUX_SURFACE_ID": "E7", "TMUX": "/tmp/tmux-1/default,1,0"}, false},
		{map[string]string{"TERM_PROGRAM": "vscode", "TERM": "xterm-256color", "CMUX_SURFACE_ID": "E7"}, false}, // run from cmux
		{map[string]string{"TERM_PROGRAM": "ghostty", "TMUX": "/tmp/tmux-1/default,1,0"}, false},
		{map[string]string{"TERM": "xterm-kitty", "STY": "1.pts-0"}, false},
		{map[string]string{"TERM": "xterm-kitty", "ZELLIJ": "0"}, false},
		{map[string]string{"TERM": "xterm-kitty", "KONSOLE_VERSION": "230804"}, false},
		{map[string]string{"TERM_PROGRAM": "ghostty", "KONSOLE_VERSION": "230804"}, false},
		{map[string]string{"TERM": "screen-256color", "KITTY_WINDOW_ID": "1"}, false},
		{map[string]string{"TERM": "tmux-256color", "TERM_PROGRAM": "ghostty"}, false},
		{map[string]string{"TERM_PROGRAM": "vscode", "KITTY_WINDOW_ID": "1"}, false}, // run from kitty
		{map[string]string{"TERM_PROGRAM": "vscode", "TERM": "xterm-kitty"}, false},
		{map[string]string{"TERM_PROGRAM": "WezTerm", "TERM": "xterm-256color"}, false},
		{map[string]string{"TERM_PROGRAM": "iTerm.app"}, false},
		{map[string]string{"TERM": "xterm-256color"}, false},
		{nil, false},
	}
	for _, tt := range tests {
		if got := Possible(func(k string) string { return tt.env[k] }); got != tt.want {
			t.Errorf("Possible(%v) = %v", tt.env, got)
		}
	}
}

// Kitty's drawing starts once the terminal says OK and shows true colour.
func TestKittyOn(t *testing.T) {
	c := New()
	c.Answer(queryID, "OK")
	if c.Kitty() {
		t.Fatal("on before the colours are known")
	}
	c.SetProfile(colorprofile.TrueColor)
	if !c.Kitty() {
		t.Fatal("off after OK in true colour")
	}
	c = New()
	c.SetProfile(colorprofile.TrueColor)
	c.Answer(queryID, "ENOTSUPPORTED:")
	c.Answer(queryID+1, "OK")
	if c.Kitty() {
		t.Fatal("on without an OK to the query")
	}
	c.Answer(queryID, "OK")
	c.SetProfile(colorprofile.ANSI256)
	if c.Kitty() {
		t.Fatal("on in 256 colours, which would change the id")
	}
	var none *Cache
	if none.Kitty() || none.Flush() || none.Close() || none.Drain() != "" || plain(none.Draw("/x/a.png", 10, 3)) == "" {
		t.Fatal("a nil cache does not draw captions alone")
	}
}

// Without kitty, a picture shows as half blocks, the upper pixel the character's colour and the
// lower one its background, over its caption; without colours, the caption alone.
func TestDrawHalfBlocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.png")
	writePNG(t, path, stripes(4, 4))
	c := New()
	c.SetProfile(colorprofile.ANSI256)
	if got := strings.TrimSpace(plain(drawn(c, path, 20, 10))); got != "a.png" {
		t.Fatalf("while decoding: %q", got)
	}
	lines := drawn(c, path, 20, 10)
	if len(lines) != 10 {
		t.Fatalf("%d lines", len(lines))
	}
	cell := "\x1b[38;2;255;0;0;48;2;0;0;255m▀"
	want := []string{"", "", "", strings.Repeat(cell, 4), strings.Repeat(cell, 4), "a.png · 4×4 · ", "", "", "", ""}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w != 20 {
			t.Errorf("line %d is %d cells wide", i, w)
		}
		if !strings.Contains(l, want[i]) || want[i] == "" && strings.TrimSpace(ansi.Strip(l)) != "" {
			t.Errorf("line %d = %q, want %q", i, l, want[i])
		}
	}
	if !strings.HasPrefix(ansi.Strip(lines[3]), strings.Repeat(" ", 8)+"▀") {
		t.Errorf("not centred: %q", ansi.Strip(lines[3]))
	}
	c.SetProfile(colorprofile.ASCII)
	if got := plain(drawn(c, path, 20, 10)); strings.Contains(got, "▀") || !strings.Contains(got, "a.png · 4×4") {
		t.Errorf("without colours: %q", got)
	}
}

// flushed is what a Flush after a frame queues.
func flushed(c *Cache) string {
	c.Flush()
	return c.Drain()
}

// kittyCache is a cache that draws with kitty, counting the encodes it starts.
func kittyCache(encodes *atomic.Int32) *Cache {
	c := New()
	c.Answer(queryID, "OK")
	c.SetProfile(colorprofile.TrueColor)
	c.SetCell(10, 20)
	if encodes != nil {
		c.encode = func(img image.Image, id int) string {
			encodes.Add(1)
			return transmit(img, id)
		}
	}
	return c
}

// idOf is the id of the image of path.
func idOf(t *testing.T, c *Cache, path string) int {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, s := range c.images {
		if k.path == path {
			return s.id
		}
	}
	t.Fatal("no image")
	return 0
}

// With kitty, the picture's data is sent once after the frame that draws it, with a placement;
// a new size replaces the placement and sends no data; a picture no longer drawn is deleted, and
// so is every one at the exit.
func TestDrawKitty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k.png")
	writePNG(t, path, stripes(40, 40))
	var encodes atomic.Int32
	c := kittyCache(&encodes)
	drawn(c, path, 30, 11) // decodes
	if flushed(c) != "" {
		t.Fatal("something sent before the picture was drawn")
	}
	lines := drawn(c, path, 30, 11) // encodes: blank meanwhile
	if got := plain(lines); strings.ContainsRune(got, 0x10eeee) || !strings.Contains(got, "k.png · 40×40") {
		t.Fatalf("before the image is sent: %q", got)
	}
	id := idOf(t, c, path)
	sent := flushed(c)
	idKey := "i=" + strconv.Itoa(id)
	if chunks := apc.FindAllStringSubmatch(sent, -1); len(chunks) < 2 || !strings.HasPrefix(chunks[0][1], "f=100,") ||
		!strings.Contains(chunks[0][1], idKey) || chunks[len(chunks)-1][1] != "a=p,U=1,"+idKey+",c=4,r=2,q=2" {
		t.Fatalf("sent %.80q ... %q", sent, sent[max(0, len(sent)-60):])
	}
	if flushed(c) != "" || c.Flush() {
		t.Fatal("a Flush without a frame sent something")
	}
	lines = drawn(c, path, 30, 11)
	r, g, b := byte(id>>16), byte(id>>8), byte(id)
	if got := plain(lines); strings.Count(got, "\U0010eeee") != 8 || !strings.Contains(lines[4], fmt.Sprintf("38;2;%d;%d;%dm", r, g, b)) {
		t.Fatalf("placeholders: %q", lines)
	}
	if flushed(c) != "" {
		t.Fatal("sent again")
	}
	drawn(c, path, 30, 7) // 2 rows of picture still fit: the same drawing
	if flushed(c) != "" {
		t.Fatal("sent again for the same size")
	}
	drawn(c, path, 30, 2) // one row: a new placement of the same image
	if got := flushed(c); got != unput(id)+put(id, span{2, 1}) {
		t.Fatalf("resized: %.120q", got)
	}
	drawn(c, path, 30, 2)
	if got := flushed(c); got != "" {
		t.Fatalf("sent again after the resize: %q", got)
	}
	if encodes.Load() != 1 {
		t.Fatalf("%d encodes", encodes.Load())
	}
	if !c.Close() || c.Drain() != remove(id) {
		t.Fatal("exit does not delete the image")
	}
	c.Frame()
	c.Draw(path, 30, 2)
	if c.Flush() || c.Close() {
		t.Fatal("something sent after the exit")
	}
	if c.Kitty() {
		t.Fatal("kitty drawing after the exit")
	}

	c = kittyCache(nil)
	drawn(c, path, 30, 2)
	drawn(c, path, 30, 2)
	flushed(c)
	id = idOf(t, c, path)
	c.Frame() // not drawn any more
	if got := flushed(c); got != remove(id) {
		t.Fatalf("gone from the screen: %q", got)
	}
}

// Sizes the pane takes in a drag change the placement and nothing else: one encode, one
// transmission of the data, a placement for each size.
func TestResizeOnlyPlaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.png")
	writePNG(t, path, stripes(400, 400))
	var encodes atomic.Int32
	c := kittyCache(&encodes)
	drawn(c, path, 60, 30)
	drawn(c, path, 60, 30)
	id := idOf(t, c, path)
	var all strings.Builder
	all.WriteString(flushed(c))
	for w := 60; w > 20; w -= 3 {
		drawn(c, path, w, 30-(60-w)/3)
		all.WriteString(flushed(c))
	}
	got := all.String()
	if encodes.Load() != 1 || strings.Count(got, "f=100,") != 1 {
		t.Fatalf("%d encodes, %d transmissions", encodes.Load(), strings.Count(got, "f=100,"))
	}
	if n := strings.Count(got, "a=p,"); n < 3 || n != strings.Count(got, unput(id))+1 {
		t.Fatalf("%d placements, %d deletions of placements", n, strings.Count(got, unput(id)))
	}
	if strings.Contains(got, "d=I") {
		t.Fatal("the data was freed")
	}
}

// One encode of a path runs at a time; a request made meanwhile waits, and a newer one takes its
// place.
func TestEncodeOnePerPath(t *testing.T) {
	var mu sync.Mutex
	var running, most int
	var done []int
	started, release := make(chan int, 4), make(chan struct{})
	c := New()
	c.encode = func(_ image.Image, id int) string {
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		started <- id
		<-release
		mu.Lock()
		running--
		done = append(done, id)
		mu.Unlock()
		return "seq"
	}
	imgs := []*kimage{{id: 1}, {id: 2}, {id: 3}}
	c.mu.Lock()
	c.encodeLater("/a.png", imgs[0])
	c.mu.Unlock()
	<-started // the first one runs
	c.mu.Lock()
	c.encodeLater("/a.png", imgs[1])
	c.encodeLater("/a.png", imgs[2]) // takes the place of 2
	c.mu.Unlock()
	release <- struct{}{}
	if id := <-started; id != 3 {
		t.Fatalf("encode %d ran after 1, want 3", id)
	}
	release <- struct{}{}
	c.Wait()
	if most != 1 || len(done) != 2 || done[0] != 1 || done[1] != 3 || imgs[1].seq != "" || imgs[2].seq != "seq" {
		t.Fatalf("at most %d at once, done %v, seqs %q %q", most, done, imgs[1].seq, imgs[2].seq)
	}
	if len(c.jobs) != 0 {
		t.Fatalf("%d jobs left", len(c.jobs))
	}
}

// A picture that is no longer drawn is not encoded when its turn comes.
func TestEncodeSkipsDropped(t *testing.T) {
	var ran []int
	started, release := make(chan struct{}), make(chan struct{})
	c := New()
	c.encode = func(_ image.Image, id int) string {
		ran = append(ran, id)
		if id == 1 {
			close(started)
			<-release
		}
		return "seq"
	}
	a, b := &kimage{id: 1}, &kimage{id: 2}
	c.mu.Lock()
	c.encodeLater("/a.png", a)
	c.mu.Unlock()
	<-started
	c.mu.Lock()
	c.encodeLater("/a.png", b)
	b.dead = true // what Flush does to an image no longer drawn
	c.mu.Unlock()
	close(release)
	c.Wait()
	if len(ran) != 1 || b.seq != "" || b.failed {
		t.Fatalf("encoded %v, seq %q, failed %v", ran, b.seq, b.failed)
	}
}

// An encode that fails shows the caption, saying so, and sends nothing; a changed file is tried
// anew.
func TestEncodeFailed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.png")
	writePNG(t, path, stripes(40, 40))
	now := time.Now()
	c := kittyCache(nil)
	c.now = func() time.Time { return now }
	fail := true
	c.encode = func(img image.Image, id int) string {
		if fail {
			return ""
		}
		return transmit(img, id)
	}
	drawn(c, path, 80, 11)
	drawn(c, path, 80, 11)
	got := strings.TrimSpace(plain(drawn(c, path, 80, 11)))
	if !strings.HasPrefix(got, "f.png · 40×40 · ") || !strings.HasSuffix(got, " · cannot be shown") || strings.ContainsRune(got, 0x10eeee) {
		t.Fatalf("after a failed encode: %q", got)
	}
	if got := flushed(c); got != "" {
		t.Fatalf("sent %q", got)
	}
	fail = false
	writePNG(t, path, stripes(30, 30))
	now = now.Add(recheck)
	drawn(c, path, 80, 11) // sees the new file
	drawn(c, path, 80, 11) // encodes it
	drawn(c, path, 80, 11)
	if got := plain(drawn(c, path, 80, 11)); strings.Contains(got, "cannot") || !strings.ContainsRune(got, 0x10eeee) {
		t.Fatalf("the new file: %q", got)
	}
}

// What Flush queues comes out in the order of the frames: the data, then the placement of a new
// size. Close drops what is queued, which is deleted anyway.
func TestDrainInOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "o.png")
	writePNG(t, path, stripes(40, 40))
	c := kittyCache(nil)
	drawn(c, path, 30, 11)
	drawn(c, path, 30, 11)
	id := idOf(t, c, path)
	if !c.Flush() {
		t.Fatal("nothing queued")
	}
	drawn(c, path, 30, 2)
	c.Flush()
	got := c.Drain()
	i, j := strings.Index(got, "f=100,"), strings.Index(got, unput(id))
	if i < 0 || j < i || !strings.HasSuffix(got, put(id, span{2, 1})) || c.Drain() != "" {
		t.Fatalf("order %d %d in %.60q", i, j, got)
	}
	drawn(c, path, 30, 11)
	c.Flush()
	c.Close()
	if got := c.Drain(); got != remove(id) {
		t.Fatalf("exit after queued placements: %.60q", got)
	}
}

// Ids are 24-bit colours, never 0, from a random place in the upper half, and wrap to it.
func TestIDs(t *testing.T) {
	seen := map[int]bool{}
	for range 20 {
		c := New()
		id := c.nextID()
		if id < idFloor || id >= 1<<24 {
			t.Fatalf("first id %#x", id)
		}
		seen[id] = true
	}
	if len(seen) < 2 {
		t.Fatal("the first id is always the same")
	}
	c := New()
	c.lastID = 1<<24 - 2
	if a, b := c.nextID(), c.nextID(); a != 1<<24-1 || b != idFloor {
		t.Fatalf("%#x then %#x at the end", a, b)
	}
}

// Files over 20 MB and pictures over 40 Mpx are not decoded; neither is what is not a picture.
func TestDecodeCaps(t *testing.T) {
	if maxBytes != 20<<20 || maxPixels != 40_000_000 {
		t.Fatalf("caps %d bytes, %d pixels", maxBytes, maxPixels)
	}
	defer func(b, p int64) { maxBytes, maxPixels = b, p }(maxBytes, maxPixels)
	dir := t.TempDir()
	small, wide, broken := filepath.Join(dir, "small.png"), filepath.Join(dir, "wide.png"), filepath.Join(dir, "broken.png")
	writePNG(t, small, stripes(5, 3))
	writePNG(t, wide, stripes(4, 4))
	if err := os.WriteFile(broken, []byte("not a picture"), 0o644); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(small)
	if err != nil {
		t.Fatal(err)
	}
	maxPixels = 15
	c := New()
	c.SetProfile(colorprofile.TrueColor)
	shown := func(path string) string {
		drawn(c, path, 60, 6)
		return strings.TrimSpace(plain(drawn(c, path, 60, 6)))
	}
	if got := shown(small); !strings.HasPrefix(got, "▀") || strings.Contains(got, "cannot") {
		t.Errorf("15 pixels: %q", got)
	}
	if got := shown(wide); !strings.HasPrefix(got, "wide.png · 4×4 · ") || !strings.HasSuffix(got, " · cannot be shown") {
		t.Errorf("16 pixels: %q", got)
	}
	if got := shown(broken); got != "broken.png · 13 B · cannot be shown" {
		t.Errorf("not a picture: %q", got)
	}
	if got := shown(filepath.Join(dir, "gone.png")); got != "gone.png · cannot be shown" {
		t.Errorf("missing: %q", got)
	}

	maxPixels, maxBytes = 1<<20, fi.Size()-1
	c = New()
	c.SetProfile(colorprofile.TrueColor)
	if got := shown(small); got != "small.png · "+size(fi.Size())+" · cannot be shown" {
		t.Errorf("a byte too big: %q", got)
	}
	maxBytes = fi.Size()
	c = New()
	c.SetProfile(colorprofile.TrueColor)
	if got := shown(small); strings.Contains(got, "cannot") {
		t.Errorf("just fits: %q", got)
	}
}

// A picture written anew shows anew, once its file is looked at again.
func TestRecheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.png")
	writePNG(t, path, stripes(4, 4))
	now := time.Now()
	c := New()
	c.now = func() time.Time { return now }
	c.SetProfile(colorprofile.TrueColor)
	drawn(c, path, 40, 10)
	writePNG(t, path, stripes(6, 2))
	if got := plain(drawn(c, path, 40, 10)); !strings.Contains(got, "4×4") {
		t.Fatalf("looked again too soon: %q", got)
	}
	now = now.Add(recheck)
	drawn(c, path, 40, 10)
	if got := plain(drawn(c, path, 40, 10)); !strings.Contains(got, "6×2") {
		t.Fatalf("not shown anew: %q", got)
	}
}

func TestSize(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 512: "512 B", 1023: "1023 B", 48 << 10: "48 KB", 3355443: "3.2 MB"} {
		if got := size(n); got != want {
			t.Errorf("size(%d) = %q, want %q", n, got, want)
		}
	}
}

// The pictures drawn longest ago go beyond keep.
func TestEvict(t *testing.T) {
	dir := t.TempDir()
	c := New()
	for i := range keep + 2 {
		path := filepath.Join(dir, string(rune('a'+i))+".png")
		writePNG(t, path, stripes(2, 2))
		drawn(c, path, 10, 4)
	}
	if len(c.pics) != keep || c.pics[filepath.Join(dir, "a.png")] != nil || c.pics[filepath.Join(dir, "j.png")] == nil {
		t.Fatalf("%d kept", len(c.pics))
	}
}
