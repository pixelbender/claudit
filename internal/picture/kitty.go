package picture

import (
	"bytes"
	"fmt"
	"image"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

// queryID is the image id of Query: the reply carries it.
const queryID = 31

// maxCells is how many rows or columns kitty's placeholders can number.
const maxCells = 297

// Query asks the terminal whether it speaks kitty's graphics protocol (the reply goes to Answer)
// and how big a cell is in pixels (to SetCell). A terminal that does not ignores it.
func Query() string {
	return ansi.KittyGraphics([]byte("AAAA"), "i="+strconv.Itoa(queryID), "s=1", "v=1", "a=q", "t=d", "f=24") + AskCell
}

// AskCell asks the terminal for the size of a cell in pixels, which a change of font size changes.
var AskCell = ansi.WindowOp(ansi.RequestCellSizeWinOp)

// Possible reports whether the terminal that env describes may draw kitty's Unicode placeholders,
// so that it is worth asking: kitty, Ghostty and cmux, which embeds Ghostty, do; tmux, screen and
// zellij do not pass the protocol on; WezTerm speaks the protocol but draws the placeholders as
// characters; Konsole draws them as characters too. KITTY_WINDOW_ID alone says nothing: another
// terminal started from kitty keeps it.
func Possible(getenv func(string) string) bool {
	term, prog := getenv("TERM"), getenv("TERM_PROGRAM")
	switch {
	case getenv("TMUX") != "" || getenv("STY") != "" || getenv("ZELLIJ") != "" || getenv("KONSOLE_VERSION") != "" ||
		strings.HasPrefix(term, "screen") || strings.HasPrefix(term, "tmux"):
		return false
	case prog == "ghostty": // cmux draws with Ghostty's renderer and keeps TERM as xterm-256color
		return term == "xterm-ghostty" || term == "" || getenv("CMUX_SURFACE_ID") != ""
	case prog == "kitty":
		return true
	case prog != "": // another terminal run from one of them keeps their variables
		return false
	}
	return term == "xterm-ghostty" || term == "xterm-kitty"
}

// transmit is the sequences that give the terminal img as image id and keep its data, with no
// placement; the terminal answers nothing. The placement is put's.
func transmit(img image.Image, id int) string {
	var b bytes.Buffer
	o := &kitty.Options{Action: kitty.Transmit, Quiet: 2, ID: id, Format: kitty.PNG, Transmission: kitty.Direct, Chunk: true}
	if err := kitty.EncodeGraphics(&b, img, o); err != nil {
		return ""
	}
	return b.String()
}

// put is the sequence that places image id virtually in sz, for placeholders to show.
func put(id int, sz span) string {
	return ansi.KittyGraphics(nil, "a=p", "U=1", "i="+strconv.Itoa(id), "c="+strconv.Itoa(sz.cols), "r="+strconv.Itoa(sz.rows), "q=2")
}

// unput is the sequence that deletes the placements of image id and keeps its data: the lower
// case of d=i; remove's upper case frees the data too.
func unput(id int) string {
	return ansi.KittyGraphics(nil, "a=d", "d=i", "i="+strconv.Itoa(id), "q=2")
}

// remove is the sequence that deletes image id and frees its data.
func remove(id int) string {
	return ansi.KittyGraphics(nil, "a=d", "d=I", "i="+strconv.Itoa(id), "q=2")
}

// placeholders are the rows of kitty's Unicode placeholders that show image id in cols×rows
// cells: each names its row and column with diacritics, and the id is their colour.
func placeholders(id, cols, rows int) []string {
	lines := make([]string, rows)
	for r := range rows {
		var b strings.Builder
		fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm", byte(id>>16), byte(id>>8), byte(id))
		for c := range cols {
			b.WriteRune(kitty.Placeholder)
			b.WriteRune(kitty.Diacritic(r))
			b.WriteRune(kitty.Diacritic(c))
		}
		b.WriteString("\x1b[m")
		lines[r] = b.String()
	}
	return lines
}
