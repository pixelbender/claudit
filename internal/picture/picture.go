// Package picture shows picture files in the editor: through kitty's graphics protocol where the
// terminal speaks it, as half blocks elsewhere, as a caption alone where there are no colours. It
// decodes in the background, so drawing never waits for a file.
package picture

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // the first frame
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/pixelbender/claudit/internal/theme"
)

// What is decoded at most: a bigger file or picture shows as its caption.
var (
	maxBytes  int64 = 20 << 20
	maxPixels int64 = 40_000_000
)

const (
	keepSide = 2048            // a decoded picture is kept at most this many pixels wide and high
	keep     = 8               // pictures kept decoded: those drawn last
	recheck  = 2 * time.Second // how often the file of a picture on screen is looked at for a change
)

var captionStyle = lipgloss.NewStyle().Foreground(theme.Dim)

// Is reports whether the file at path is a picture the editor shows as one, by its extension.
func Is(path string) bool {
	return slices.Contains([]string{".png", ".jpg", ".jpeg", ".gif", ".webp"}, strings.ToLower(filepath.Ext(path)))
}

// info is what a load found out about a file.
type info struct {
	w, h int // the picture's size in pixels; zero when unknown
	size int64
	mod  time.Time
	img  image.Image // at most keepSide each way; nil when it cannot be shown
}

// load decodes the picture at path unless the file or the picture is too big.
func load(path string) info {
	var in info
	f, err := os.Open(path)
	if err != nil {
		return in
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return in
	}
	in.size, in.mod = fi.Size(), fi.ModTime()
	if in.size > maxBytes {
		return in
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return in
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return in
	}
	in.w, in.h = cfg.Width, cfg.Height
	if int64(in.w)*int64(in.h) > maxPixels {
		return in
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return in
	}
	in.img = shrink(img, keepSide, keepSide)
	return in
}

// shrink returns img scaled down, its shape kept, to fit w×h pixels; img itself when it does.
func shrink(img image.Image, w, h int) image.Image {
	b := img.Bounds()
	s := min(float64(w)/float64(b.Dx()), float64(h)/float64(b.Dy()))
	if s >= 1 {
		return img
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(1, int(math.Round(float64(b.Dx())*s))), max(1, int(math.Round(float64(b.Dy())*s)))))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

// fit is the size in cells of a picture w×h pixels drawn in at most cols×rows cells of cell
// pixels each: as large as fits, its shape kept, never larger than its own pixels.
func fit(w, h, cols, rows int, cell image.Point) (int, int) {
	if w <= 0 || h <= 0 || cols <= 0 || rows <= 0 || cell.X <= 0 || cell.Y <= 0 {
		return 0, 0
	}
	s := min(float64(cols*cell.X)/float64(w), float64(rows*cell.Y)/float64(h), 1)
	c := int(math.Round(float64(w) * s / float64(cell.X)))
	r := int(math.Round(float64(h) * s / float64(cell.Y)))
	return min(max(c, 1), cols), min(max(r, 1), rows)
}

// pic is a picture file as decoded.
type pic struct {
	info
	ver     int       // loads done; 0 while the first one runs
	busy    bool      // a load or a look at the file runs
	checked time.Time // when the file was last looked at
	used    int       // the frame it was last drawn in
}

// key is one drawing of a picture in half blocks: its file, which load of it, and its size in
// cells.
type key struct {
	path            string
	ver, cols, rows int
}

// shown is a drawing of a picture in half blocks.
type shown struct {
	lines []string
	drawn bool // drawn since the last Flush
}

// span is a size in cells.
type span struct{ cols, rows int }

// imageKey is one load of a picture file, which is what the terminal keeps as one image.
type imageKey struct {
	path string
	ver  int
}

// kimage is a picture as the terminal keeps it: the data once, under id, and a virtual
// placement of it that follows the size of the pane. A pane that changes size changes the
// placement only.
type kimage struct {
	id     int
	img    image.Image // what is encoded and sent: the picture as kept, at most keepSide each way, whatever the pane
	seq    string      // the sequence that transmits the data; "" while it is encoded or once it is sent
	sent   bool        // the terminal has the data
	failed bool        // the encode failed: the picture cannot be shown
	dead   bool        // no longer wanted: a queued encode of it is skipped
	drawn  bool        // drawn since the last Flush
	want   span        // the placement the last Draw asked for
	has    span        // the placement the terminal has; zero before the first
}

// job is the encode a path has: one runs at a time, and a request made meanwhile waits in next,
// where a newer one replaces it.
type job struct {
	next *kimage
}

// Cache keeps the decoded pictures and what the terminal has of them. Draw, Frame, Flush, Drain
// and the setters run on the ui's goroutine; decoding and encoding run in the background.
type Cache struct {
	mu      sync.Mutex
	wg      sync.WaitGroup
	pics    map[string]*pic
	shown   map[key]*shown
	images  map[imageKey]*kimage
	jobs    map[string]*job // the encodes that run, by path
	out     string          // the sequences queued for the terminal, in the order of the frames
	lastID  int
	frames  int
	framed  bool // a frame was drawn since the last Flush
	closed  bool // Close was called: nothing more is sent
	answer  bool // the terminal answered the query: it speaks kitty's graphics protocol
	profile colorprofile.Profile
	cell    image.Point // a cell's size in pixels; zero until the terminal tells
	now     func() time.Time
	encode  func(img image.Image, id int) string // transmit, but for a test
}

// Image ids are 24-bit colours. They start at a random place in the upper half, as the main
// screen's images, which a terminal keeps apart from the alternate screen's, use small ones.
const idFloor = 1 << 23

// New is an empty cache that draws captions until SetProfile tells the terminal's colours.
func New() *Cache {
	return &Cache{pics: map[string]*pic{}, shown: map[key]*shown{}, images: map[imageKey]*kimage{}, jobs: map[string]*job{},
		lastID: idFloor + rand.IntN(idFloor-1), profile: colorprofile.NoTTY, now: time.Now, encode: transmit}
}

// SetProfile notes the colours the terminal shows: kitty's placeholders need true colour, as the
// image id is their colour; half blocks need some colour.
func (c *Cache) SetProfile(p colorprofile.Profile) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.profile = p
}

// SetCell notes the size of a cell in pixels.
func (c *Cache) SetCell(w, h int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if w > 0 && h > 0 {
		c.cell = image.Pt(w, h)
	}
}

// Answer takes the terminal's reply to a kitty graphics command: OK to Query turns kitty's
// drawing on.
func (c *Cache) Answer(id int, payload string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if id == queryID && strings.HasPrefix(payload, "OK") {
		c.answer = true
	}
}

// Kitty reports whether pictures go through kitty's graphics protocol.
func (c *Cache) Kitty() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.kitty()
}

func (c *Cache) kitty() bool { return !c.closed && c.answer && c.profile == colorprofile.TrueColor }

// Wait blocks until the decoding and encoding under way are done.
func (c *Cache) Wait() {
	if c != nil {
		c.wg.Wait()
	}
}

func (c *Cache) run(f func()) {
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		f()
	}()
}

// Frame starts a frame: the drawings Draw does not use until the next Flush go.
func (c *Cache) Frame() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.framed = true
	c.frames++
}

// Flush queues what to send the terminal after a frame: the images it shows that it does not have
// yet, the placement of those whose size changed, and the deletion of those it no longer shows.
// It reports whether anything waits for Drain. Without a frame since the last Flush, it queues
// nothing.
func (c *Cache) Flush() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.framed || c.closed {
		return c.out != ""
	}
	c.framed = false
	var b strings.Builder
	for k, s := range c.images {
		switch {
		case !s.drawn:
			s.dead = true
			if s.sent {
				b.WriteString(remove(s.id))
			}
			delete(c.images, k)
		case s.failed:
		case !s.sent && s.seq != "":
			b.WriteString(s.seq)
			b.WriteString(put(s.id, s.want))
			s.seq, s.sent, s.has = "", true, s.want
		case s.sent && s.has != s.want:
			b.WriteString(unput(s.id))
			b.WriteString(put(s.id, s.want))
			s.has = s.want
		}
		s.drawn = false
	}
	for k, s := range c.shown {
		if !s.drawn {
			delete(c.shown, k)
		}
		s.drawn = false
	}
	c.out += b.String()
	return c.out != ""
}

// Drain returns the sequences Flush and Close queued and forgets them. Writing them in the order
// of the calls keeps a deletion from overtaking the image it deletes.
func (c *Cache) Drain() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.out
	c.out = ""
	return out
}

// Close queues the deletion of every image the terminal has, for the exit, and drops what was
// queued before; nothing is drawn or sent after it. It reports whether anything waits for Drain.
func (c *Cache) Close() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	var b strings.Builder
	for k, s := range c.images {
		s.dead = true
		if s.sent {
			b.WriteString(remove(s.id))
		}
		delete(c.images, k)
	}
	c.out = b.String()
	return c.out != ""
}

// nextID is the next image id, in the upper half of the 24 bits.
func (c *Cache) nextID() int {
	c.lastID++
	if c.lastID >= 1<<24 {
		c.lastID = idFloor
	}
	return c.lastID
}

// encodeLater has the image encoded unless an encode of the path runs, which makes it wait for it,
// in place of one that waited.
func (c *Cache) encodeLater(path string, s *kimage) {
	if j := c.jobs[path]; j != nil {
		if j.next != nil {
			j.next.dead = true
		}
		j.next = s
		return
	}
	j := &job{}
	c.jobs[path] = j
	c.encoding(path, j, s)
}

// encoding runs the encode of s, then the one that waits. It runs under c.mu.
func (c *Cache) encoding(path string, j *job, s *kimage) {
	encode := c.encode
	c.run(func() {
		c.mu.Lock()
		dead := s.dead
		c.mu.Unlock()
		var seq string
		if !dead {
			seq = encode(s.img, s.id)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		switch {
		case dead:
		case seq == "":
			s.failed = true
		default:
			s.seq = seq
		}
		if next := j.next; next != nil {
			j.next = nil
			c.encoding(path, j, next)
			return
		}
		delete(c.jobs, path)
	})
}

// get returns the picture at path, starting its load when it is new and a look at its file when
// that is due. It runs under c.mu.
func (c *Cache) get(path string) *pic {
	p := c.pics[path]
	now := c.now()
	switch {
	case p == nil:
		p = &pic{busy: true, checked: now}
		c.pics[path] = p
		c.evict()
		c.run(func() {
			in := load(path)
			c.mu.Lock()
			defer c.mu.Unlock()
			p.info, p.ver, p.busy = in, p.ver+1, false
		})
	case !p.busy && now.Sub(p.checked) >= recheck:
		p.busy, p.checked = true, now
		size, mod := p.size, p.mod
		c.run(func() { // a picture an agent wrote anew shows anew; the old one stays until then
			fi, err := os.Stat(path)
			changed := err != nil || fi.Size() != size || !fi.ModTime().Equal(mod)
			var in info
			if changed {
				in = load(path)
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			if changed {
				p.info, p.ver = in, p.ver+1
			}
			p.busy = false
		})
	}
	p.used = c.frames
	return p
}

// evict drops the pictures drawn longest ago beyond keep.
func (c *Cache) evict() {
	for len(c.pics) > keep {
		var old string
		for path, p := range c.pics {
			if !p.busy && (old == "" || p.used < c.pics[old].used) {
				old = path
			}
		}
		if old == "" {
			return
		}
		delete(c.pics, old)
	}
}

// defaultCell is the cell size assumed until the terminal tells its own.
var defaultCell = image.Pt(8, 16)

// Draw returns h lines w cells wide that show the picture at path: centred, as large as fits,
// with a caption under it, "name · W×H · size". While it decodes the caption shows alone, and so
// it does, saying so, for a picture that cannot be shown.
func (c *Cache) Draw(path string, w, h int) []string {
	name := filepath.Base(path)
	if c == nil {
		return place(nil, 0, caption(name, info{}, false), w, h)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.get(path)
	switch {
	case p.ver == 0:
		return place(nil, 0, caption(name, info{}, false), w, h)
	case p.img == nil:
		return place(nil, 0, caption(name, p.info, true), w, h)
	}
	cap := caption(name, p.info, false)
	if h < 2 || w < 1 {
		return place(nil, 0, cap, w, h)
	}
	switch {
	case c.kitty():
		cell := c.cell
		if cell == (image.Point{}) {
			cell = defaultCell
		}
		cols, rows := fit(p.w, p.h, min(w, maxCells), min(h-1, maxCells), cell)
		k := imageKey{path: path, ver: p.ver}
		s := c.images[k]
		if s == nil {
			s = &kimage{id: c.nextID(), img: p.img}
			c.images[k] = s
			c.encodeLater(path, s)
		}
		s.drawn, s.want = true, span{cols, rows}
		switch {
		case s.failed:
			return place(nil, 0, caption(name, p.info, true), w, h)
		case !s.sent && s.seq == "":
			return place(make([]string, rows), cols, cap, w, h) // blank until the image is there
		}
		return place(placeholders(s.id, cols, rows), cols, cap, w, h)
	case c.profile >= colorprofile.ANSI:
		cols, rows := fit(p.w, p.h, w, h-1, image.Pt(1, 2))
		k := key{path: path, ver: p.ver, cols: cols, rows: rows}
		s := c.shown[k]
		if s == nil {
			s = &shown{lines: halfBlocks(p.img, cols, rows, theme.Bg)}
			c.shown[k] = s
		}
		s.drawn = true
		return place(s.lines, cols, cap, w, h)
	}
	return place(nil, 0, cap, w, h)
}

// caption is "name · W×H · size", with what is known of them; failed adds "cannot be shown".
func caption(name string, in info, failed bool) string {
	parts := []string{name}
	if in.w > 0 && in.h > 0 {
		parts = append(parts, fmt.Sprintf("%d×%d", in.w, in.h))
	}
	if !in.mod.IsZero() {
		parts = append(parts, size(in.size))
	}
	if failed {
		parts = append(parts, "cannot be shown")
	}
	return strings.Join(parts, " · ")
}

// size is n bytes for people: "512 B", "48 KB", "3.2 MB".
func size(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%d KB", (n+1<<9)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// place centres body (bw cells wide) and the caption under it in w×h cells; the caption alone
// when they do not fit.
func place(body []string, bw int, cap string, w, h int) []string {
	if len(body)+1 > h {
		body = nil
	}
	out := make([]string, 0, h)
	blank := strings.Repeat(" ", max(w, 0))
	for range (h - len(body) - 1) / 2 {
		out = append(out, blank)
	}
	left := strings.Repeat(" ", max(0, (w-bw)/2))
	right := strings.Repeat(" ", max(0, w-bw-(w-bw)/2))
	for _, l := range body {
		if l == "" {
			l = strings.Repeat(" ", bw)
		}
		out = append(out, left+l+right)
	}
	cap = ansi.Truncate(cap, max(w, 0), "…")
	cw := ansi.StringWidth(cap)
	out = append(out, strings.Repeat(" ", (w-cw)/2)+captionStyle.Render(cap)+strings.Repeat(" ", w-cw-(w-cw)/2))
	for len(out) < h {
		out = append(out, blank)
	}
	return out[:max(h, 0)]
}

// halfBlocks draws img in cols×rows cells of "▀", two pixels a cell: the upper one is the
// character's colour, the lower one its background. Transparency shows bg.
func halfBlocks(img image.Image, cols, rows int, bg color.Color) []string {
	px := image.NewRGBA(image.Rect(0, 0, cols, rows*2))
	draw.Draw(px, px.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)
	xdraw.ApproxBiLinear.Scale(px, px.Bounds(), img, img.Bounds(), draw.Over, nil)
	lines := make([]string, rows)
	for y := range rows {
		var b strings.Builder
		for x := range cols {
			t, u := px.RGBAAt(x, 2*y), px.RGBAAt(x, 2*y+1)
			fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm▀", t.R, t.G, t.B, u.R, u.G, u.B)
		}
		b.WriteString("\x1b[m")
		lines[y] = b.String()
	}
	return lines
}
