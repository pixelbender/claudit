package ui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/pixelbender/claudit/internal/ideview"
	"github.com/pixelbender/claudit/internal/theme"
)

var drawSpinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// styleYou is the colour of the user's prompts, as Claude Code labels them; claude's replies are white.
var styleYou = lipgloss.NewStyle().Foreground(theme.Blue)

// styleBash is the colour of what a Bash call of main's says it does: the green of strings in code.
var styleBash = lipgloss.NewStyle().Foreground(theme.String)

// styleBang marks the shell mode of the prompt, a "!" first, pink as in Claude Code.
var styleBang = lipgloss.NewStyle().Foreground(theme.Pink)

// stylePaste marks a pasted text's placeholder in a prompt of the chat as a click target: underlined,
// as a link in claude's replies, in the colour of the prompt.
func stylePaste(st lipgloss.Style) lipgloss.Style { return st.Underline(true) }

// chatCache keeps the drawn lines of each chat entry, so a frame redraws only the entries that changed.
type chatCache struct {
	width   int
	entries []ChatEntry // each entry as it was when drawn
	lines   [][]string
	code    [][]drawCodeBlock
	hits    [][]pasteHit // where on its lines each entry's pasted texts are drawn
	marks   []chatMarks  // the paths in each entry's lines
	paths   *pathCheck   // finds them; nil underlines none
}

// pasteHit is where a pasted text of a prompt is drawn on line line of its entry: cells [x0, x1),
// its placeholder p, or, once opened, the first row of the text it stands for.
type pasteHit struct {
	line, x0, x1 int
	p            string
}

// chatRow is what a row of the chat draws: line line of entry entry, -1 for none.
type chatRow struct{ entry, line int }

// draw returns the lines of entry i, drawing it again only when it changed.
func (c *chatCache) draw(i int, e ChatEntry, w int) []string {
	if w != c.width {
		*c = chatCache{width: w, paths: c.paths}
	}
	for len(c.entries) <= i {
		c.entries = append(c.entries, ChatEntry{Kind: -1}) // never equal to a real entry
		c.lines = append(c.lines, nil)
		c.hits = append(c.hits, nil)
		c.code = append(c.code, nil)
		c.marks = append(c.marks, chatMarks{})
	}
	if c.entries[i] != e {
		c.entries[i] = e
		c.hits[i], c.code[i] = nil, nil
		if e.Kind == AssistantEntry && !e.Bash {
			c.lines[i], c.code[i] = drawEntryBlocks(e, w)
		} else {
			c.lines[i], c.hits[i] = drawEntryHits(e, w)
		}
		c.marks[i] = chatMarks{raw: c.lines[i]}
	}
	c.lines[i] = c.paths.mark(e, &c.marks[i], c.lines[i])
	return c.lines[i]
}

// pasteAt is the placeholder of the pasted text entry i draws at cell x of its line line, as last
// drawn; "" for none.
func (c *chatCache) pasteAt(i, line, x int) string {
	if i < 0 || i >= len(c.hits) {
		return ""
	}
	for _, h := range c.hits[i] {
		if h.line == line && x >= h.x0 && x < h.x1 {
			return h.p
		}
	}
	return ""
}

// codeOf is the blocks of code in the lines of entry i as draw drew them last, by its index among
// them.
func (c *chatCache) codeOf(i int) []drawCodeBlock {
	if i < 0 || i >= len(c.code) {
		return nil
	}
	return c.code[i]
}

// drawChatTime is the room at the right of the chat for the time of a message, "  15:04"; a chat
// narrower than drawChatTimeMin shows no times.
const (
	drawChatTime    = 7
	drawChatTimeMin = 30
)

// drawChatWidths are the cells of a width-wide chat row for the text of an entry and for its time.
func drawChatWidths(width int) (text, at int) {
	if width < drawChatTimeMin {
		return max(1, width-4), 0
	}
	return width - 4 - drawChatTime, drawChatTime
}

// drawChatCount is how many lines the conversation takes width cells wide.
func drawChatCount(cache *chatCache, entries []ChatEntry, width int) int {
	tw, _ := drawChatWidths(width)
	lines, _, _ := drawChatLines(cache, entries, tw, 0)
	return len(lines)
}

// drawChatLines are the lines of the conversation tw cells wide, and beside each the time its
// entry was said when it is the entry's first and aw leaves room for it, and the index of the
// entry it draws and the line of it (-1 for none). A blank line sets the user's prompts apart
// from what claude said before them; claude's caret stands in its place. An answer to a popup's
// question sticks to the question instead, and the blank line goes after it.
func drawChatLines(cache *chatCache, entries []ChatEntry, tw, aw int) (lines, times []string, owners []chatRow) {
	prev := ChatEntry{Kind: UserEntry}
	for i, e := range entries {
		drawn := cache.draw(i, e, tw)
		if len(drawn) == 0 {
			continue
		}
		if _, goal := chatGoal(e); goal {
			e.Kind = UserEntry // use prompt spacing without changing the stored entry
		}
		prompt := e.Kind == UserEntry && !e.Answer && prev.Kind != UserEntry && prev.Kind != CaretEntry
		if (prompt || prev.Answer) && len(lines) > 0 {
			lines, times, owners = append(lines, ""), append(times, ""), append(owners, chatRow{entry: -1})
		}
		prev = e
		for j, l := range drawn {
			at := ""
			if j == 0 && aw > 0 && !e.At.IsZero() {
				at = styleDim.Render(e.At.Format("15:04"))
			}
			lines, times, owners = append(lines, l), append(times, at), append(owners, chatRow{i, j})
		}
	}
	return lines, times, owners
}

// renderChat draws the tail of the conversation, scrolled up by scroll lines, into exactly width×height cells:
// each entry with the time it was said grey at the right of its first line. maxScroll is the largest
// scroll that still shows something new; shown is the entry and its line each row draws.
func renderChat(cache *chatCache, entries []ChatEntry, width, height, scroll int) (out string, maxScroll int, shown []chatRow) {
	tw, aw := drawChatWidths(width)
	lines, times, owners := drawChatLines(cache, entries, tw, aw)

	maxScroll = max(0, len(lines)-height)
	scroll = min(max(scroll, 0), maxScroll)
	end := len(lines) - scroll
	from := max(0, end-height)
	rows, shown := make([]string, height), make([]chatRow, height)
	top := height - (end - from) // tail-aligned: short logs sit right above the input
	for i := range rows {
		var l string
		shown[i] = chatRow{entry: -1}
		if i >= top {
			k := from + i - top
			l, shown[i] = "  "+lines[k], owners[k]
			if at := times[k]; at != "" {
				l = "  " + drawFit(lines[k], tw) + "  " + at
			}
		}
		rows[i] = drawFit(l, width)
	}
	return strings.Join(rows, "\n"), maxScroll, shown
}

// drawEntry renders one chat entry into styled lines of at most w cells: a prompt as typed (grey
// while queued), a reply as markdown, the CLI's own reply as laid out, all after a "›". No line is
// blank: every line of the chat says something.
func drawEntry(e ChatEntry, w int) []string {
	lines, _ := drawEntryHits(e, w)
	return lines
}

// drawEntryHits is drawEntry and where on the lines a prompt's pasted texts are: a placeholder
// underlined to click, unless a click opened it to its text.
func drawEntryHits(e ChatEntry, w int) ([]string, []pasteHit) {
	goal, isGoal := chatGoal(e)
	if isGoal {
		e.Kind, e.Text = UserEntry, goal
	}
	switch e.Kind {
	case UserEntry:
		st, arrow := styleYou, "› "
		if isGoal {
			st = lipgloss.NewStyle().Foreground(theme.Orange)
		}
		switch {
		case e.Queued && !isGoal:
			st = styleDim
		case e.Cut:
			st, arrow = styleErr, "✗ "
		}
		lines, spans := drawPrompt(e, w-2)
		var hits []pasteHit
		for i, l := range lines {
			prefix := "  "
			if i == 0 {
				prefix = arrow
			}
			var b strings.Builder
			at := 0
			for _, sp := range spans {
				if sp.line != i {
					continue
				}
				hits = append(hits, pasteHit{line: i, x0: 2 + ansi.StringWidth(l[:sp.b0]), x1: 2 + ansi.StringWidth(l[:sp.b1]), p: sp.p})
				if !sp.open {
					b.WriteString(st.Render(prefix + l[at:sp.b0]))
					b.WriteString(stylePaste(st).Render(l[sp.b0:sp.b1]))
					prefix, at = "", sp.b1
				}
			}
			if at < len(l) {
				b.WriteString(st.Render(prefix + l[at:]))
			}
			lines[i] = b.String()
		}
		return lines, hits
	case AssistantEntry:
		if strings.TrimSpace(e.Text) == "" {
			return nil, nil // a text block that has not streamed anything yet
		}
		var lines []string
		if e.Bash {
			lines = drawStyled(drawDense(drawWrap(e.Text, w-2)), styleBash.Render)
		} else {
			lines, _ = drawReply(e.Text, w-2)
		}
		for i, l := range lines {
			gutter := "  "
			if i == 0 {
				gutter = styleReply.Render("› ")
			}
			lines[i] = gutter + l
		}
		return lines, nil
	case CommandEntry:
		if e.Bang != "" {
			return drawBang(e, w), nil
		}
		lines := drawDense(drawCommand(e.Text, w-2))
		for i, l := range lines {
			gutter := "  "
			if i == 0 {
				gutter = styleReply.Render("› ")
			}
			lines[i] = gutter + l
		}
		return lines, nil
	case CaretEntry:
		// Under where claude's next words go, in main's colour: it is the first agent.
		return []string{"  " + lipgloss.NewStyle().Foreground(drawAgentColor(0)).Render(e.Text)}, nil
	}
	return nil, nil
}

// pasteSpan is where a pasted text of a prompt is on line line of its layout: bytes [b0, b1), its
// placeholder p, open when the text stands there instead.
type pasteSpan struct {
	line, b0, b1 int
	p            string
	open         bool
}

// drawPrompt lays out the text of prompt e, as drawWrap and drawDense would, w cells wide: a pasted
// text's placeholder stays, or, opened, the text it stands for in its place; spans are where they
// are on the lines, an opened text's on its first.
func drawPrompt(e ChatEntry, w int) (lines []string, spans []pasteSpan) {
	if e.pastes == nil {
		return drawDense(drawWrap(e.Text, w)), nil
	}
	var b strings.Builder
	var marks []pasteSpan // in b, the line not known yet
	last := 0
	for _, loc := range placeholderRe.FindAllStringIndex(e.Text, -1) {
		p := e.Text[loc[0]:loc[1]]
		text, ok := e.pastes.texts[p]
		if !ok {
			continue
		}
		b.WriteString(drawClean(e.Text[last:loc[0]]))
		open := strings.Contains(e.open, p)
		shown := p
		if open {
			shown = drawClean(text)
		}
		marks = append(marks, pasteSpan{b0: b.Len(), b1: b.Len() + len(shown), p: p, open: open})
		b.WriteString(shown)
		last = loc[1]
	}
	b.WriteString(drawClean(e.Text[last:]))
	s := b.String()
	lead := len(s) - len(strings.TrimLeft(s, "\n"))
	s = strings.Trim(s, "\n")
	w = max(1, w)
	seen := make([]bool, len(marks)) // those found on a line already
	at := 0                          // where in s the next line's text is
	for _, l := range strings.Split(ansi.Wrap(s, w, ""), "\n") {
		l = ansi.Truncate(l, w, "") // a wide rune cannot be split when w is 1
		// The wrap only takes out spaces and line breaks: each rune of the line is the next of s
		// that is it.
		from := make([]int, 0, len(l)) // where in s each byte of l is
		for j := 0; j < len(l); {
			_, n := utf8.DecodeRuneInString(l[j:])
			for at < len(s) && !strings.HasPrefix(s[at:], l[j:j+n]) {
				_, k := utf8.DecodeRuneInString(s[at:])
				at += k
			}
			for range n {
				from = append(from, at)
				at = min(at+1, len(s))
			}
			j += n
		}
		if strings.TrimSpace(l) == "" {
			continue // no line is blank
		}
		for k, mk := range marks {
			if mk.open && seen[k] { // an opened text takes a click on its first row only
				continue
			}
			b0 := slices.IndexFunc(from, func(o int) bool { return o >= mk.b0-lead && o < mk.b1-lead })
			if b0 < 0 {
				continue
			}
			b1 := b0
			for b1 < len(from) && from[b1] < mk.b1-lead {
				b1++
			}
			spans = append(spans, pasteSpan{line: len(lines), b0: b0, b1: b1, p: mk.p, open: mk.open})
			seen[k] = true
		}
		lines = append(lines, l)
	}
	return lines, spans
}

// drawReply renders a reply of claude's into lines of at most w cells: markdown, no line blank;
// with where its "! command"s went.
func drawReply(text string, w int) ([]string, []drawBangHit) {
	lines, hits := drawMarkdownBangs(text, w)
	dense, at := make([]string, 0, len(lines)), make([]int, len(lines)) // at: where each line went
	for i, l := range lines {
		at[i] = len(dense)
		if strings.TrimSpace(ansi.Strip(l)) != "" {
			dense = append(dense, l)
		}
	}
	for i := range hits {
		hits[i].y = at[hits[i].y]
	}
	return dense, hits
}

// drawBangAt is the "! command" of claude's that entry e, drawn w cells wide, shows at cell x of
// its line y; "" for none. A Bash call's line and a prompt have none.
func drawBangAt(e ChatEntry, w, y, x int) string {
	if e.Kind != AssistantEntry || e.Bash || strings.TrimSpace(e.Text) == "" {
		return ""
	}
	_, hits := drawReply(e.Text, w-2)
	for _, h := range hits {
		if h.y == y && x-2 >= h.x0 && x-2 < h.x1 { // past the "› "
			return h.text
		}
	}
	return ""
}

// drawReplyCode renders a reply of claude's into lines of at most w cells with no line blank, and
// where its blocks of code went among them.
func drawReplyCode(text string, w int) ([]string, []drawCodeBlock) {
	lines, _, code := drawMarkdownAs(text, w, true)
	dense, at := make([]string, 0, len(lines)), make([]int, len(lines)+1) // at: where each line went
	for i, l := range lines {
		at[i] = len(dense)
		if strings.TrimSpace(ansi.Strip(l)) != "" {
			dense = append(dense, l)
		}
	}
	at[len(lines)] = len(dense)
	for i := range code { // a block's rows are never blank: the bar is on each
		code[i].from, code[i].to = at[code[i].from], at[code[i].to]
	}
	return dense, code
}

// drawEntryBlocks is drawEntry with where the blocks of code went among the lines, drawn with
// them; a reply of claude's has them, not a Bash call's line or a prompt.
func drawEntryBlocks(e ChatEntry, w int) ([]string, []drawCodeBlock) {
	if e.Kind != AssistantEntry || e.Bash || strings.TrimSpace(e.Text) == "" {
		return drawEntry(e, w), nil
	}
	lines, code := drawReplyCode(e.Text, w-2)
	return drawReplyGutter(lines), code
}

// drawReplyGutter puts lines of what claude says after its "›", the rest under it.
func drawReplyGutter(lines []string) []string {
	for i, l := range lines {
		gutter := "  "
		if i == 0 {
			gutter = styleReply.Render("› ")
		}
		lines[i] = gutter + l
	}
	return lines
}

// drawBang renders a ! command as typed after a "!", then what it printed under a "⎿", as Claude
// Code shows them; "running…" until it ends.
func drawBang(e ChatEntry, w int) []string {
	lines := drawDense(drawWrap(e.Bang, w-2))
	for i, l := range lines {
		prefix := "  "
		if i == 0 {
			prefix = "! "
		}
		lines[i] = styleYou.Render(prefix + l)
	}
	out := drawDense(drawWrap(e.Text, w-4))
	st := styleFg
	if e.Text == "" {
		out, st = []string{"running…"}, styleDim
	}
	for i, l := range out {
		gutter := "    "
		if i == 0 {
			gutter = "  ⎿ "
		}
		lines = append(lines, styleDim.Render(gutter)+st.Render(l))
	}
	return lines
}

func chatGoal(e ChatEntry) (string, bool) {
	if e.Kind != CommandEntry || e.Bang != "" || !strings.Contains(e.Text, "Goal set:") {
		return "", false
	}
	text, ok := strings.CutPrefix(strings.TrimSpace(drawClean(e.Text)), "Goal set:")
	return tidy(text), ok
}

// drawDense drops the blank lines.
func drawDense(lines []string) []string {
	return slices.DeleteFunc(lines, func(l string) bool { return strings.TrimSpace(ansi.Strip(l)) == "" })
}

func drawStyled(lines []string, render func(...string) string) []string {
	for i, l := range lines {
		lines[i] = render(l)
	}
	return lines
}

// renderInput draws the prompt field, one line of exactly width cells. cursorX is the cursor column within it.
// A dimmed field does not have the keys.
func renderInput(in *Input, width int, placeholder string, dim bool) (out string, cursorX int) {
	lines, x, _ := renderInputRows(in, width, placeholder, dim, 1)
	return lines[0], x
}

// renderInputRows draws the prompt field in up to rows lines of exactly width cells: the text
// wrapped at the edge and at its newlines, scrolled to keep the cursor in sight. cursorX and
// cursorY are where the cursor is among them. One row scrolls the text sideways instead.
func renderInputRows(in *Input, width int, placeholder string, dim bool, rows int) (lines []string, cursorX, cursorY int) {
	if width <= 0 {
		return []string{""}, 0, 0
	}
	prompt, text := styleYou.Render("› "), styleFg
	if dim {
		prompt, text = styleDim.Render("› "), styleDim
	}
	runes, cursor := inputShown(in)
	if bangInput(in.Text) { // the shell mode: its "!" stands in for the "›"
		prompt = styleBang.Render("! ")
		if dim {
			prompt = styleDim.Render("! ")
		}
		placeholder = "a shell command, run in the project"
	}
	if len(runes) == 0 {
		return []string{drawFit(prompt+styleDim.Render(placeholder), width)}, min(2, width-1), 0
	}
	if rows > 1 {
		laid, row, col := layoutInput(runes, cursor, width-2)
		from := min(max(0, row-rows+1), max(0, len(laid)-rows))
		for i := from; i < min(len(laid), from+rows); i++ {
			gutter := "  "
			if i == 0 {
				gutter = prompt
			}
			lines = append(lines, drawFit(gutter+text.Render(string(laid[i].text)), width))
		}
		return lines, min(2+col, width-1), row - from
	}
	disp, cur := drawInputRunes(runes, cursor)
	start := drawScroll(disp, cur, width-2)
	shown := ansi.Truncate(string(disp[start:]), max(0, width-2), "")
	x := 2 + ansi.StringWidth(string(disp[start:cur]))
	return []string{drawFit(prompt+text.Render(shown), width)}, min(x, width-1), 0
}

// inputShown is the prompt's text as the field shows it, and the cursor in it: in the shell mode
// without its "!", which the gutter shows.
func inputShown(in *Input) ([]rune, int) {
	if bangInput(in.Text) {
		return in.Text[1:], max(0, in.Cursor-1)
	}
	return in.Text, in.Cursor
}

// inputRow is a line of the wrapped prompt: the runes runes[from:to] lead to, as drawn.
type inputRow struct {
	from, to int
	text     []rune
}

// layoutInput wraps runes into rows of at most avail cells: a newline ends a row, a rune that
// would pass the edge starts the next. It returns the rows and the cursor's row and column; a
// cursor right after a full row stands at the start of the next, as a terminal's does.
func layoutInput(runes []rune, cursor, avail int) (rows []inputRow, curRow, curCol int) {
	avail = max(1, avail)
	row, w := inputRow{}, 0
	mark := func() { curRow, curCol = len(rows), w }
	for i, r := range runes {
		if r == '\n' {
			if i == cursor {
				mark()
			}
			row.to = i
			rows, row, w = append(rows, row), inputRow{from: i + 1}, 0
			continue
		}
		if ideview.Undrawn(r) {
			if i == cursor {
				mark()
			}
			continue
		}
		if unicode.IsControl(r) {
			r = ' '
		}
		// Measured with the row, as it is drawn: a mark that joins the letter before it takes
		// no cell of its own.
		rw := max(0, ansi.StringWidth(string(row.text)+string(r))-w)
		if w+rw > avail && len(row.text) > 0 {
			row.to = i
			rows, row, w = append(rows, row), inputRow{from: i}, 0
		}
		if i == cursor {
			mark()
		}
		row.text = append(row.text, r)
		w += rw
	}
	row.to = len(runes)
	rows = append(rows, row)
	if cursor >= len(runes) {
		curRow, curCol = len(rows)-1, w
		if w >= avail {
			rows = append(rows, inputRow{from: len(runes), to: len(runes)})
			curRow, curCol = len(rows)-1, 0
		}
	}
	return rows, curRow, curCol
}

// inputIndexAt is the index in runes of column col of row, or of its last place: before the
// first rune of the next row when this one wraps into it.
func inputIndexAt(runes []rune, row inputRow, wraps bool, col int) int {
	var drawn []rune
	w := 0
	for i := row.from; i < row.to; i++ {
		r := runes[i]
		if ideview.Undrawn(r) {
			continue
		}
		if unicode.IsControl(r) {
			r = ' '
		}
		// A rune that takes no cell joins the one before it: the place is past it.
		nw := ansi.StringWidth(string(append(drawn, r)))
		if nw > w && w >= col {
			return i
		}
		drawn, w = append(drawn, r), nw
	}
	if wraps && row.to > row.from {
		return row.to - 1
	}
	return row.to
}

// drawInputRunes is what a field shows of its runes, and where its cursor falls among them: '↵'
// for newlines, ' ' for other controls, no ideview.Undrawn runes.
func drawInputRunes(text []rune, cursor int) ([]rune, int) {
	out, cur := make([]rune, 0, len(text)), 0
	for i, r := range text {
		switch {
		case ideview.Undrawn(r):
			continue
		case r == '\n':
			r = '↵'
		case unicode.IsControl(r):
			r = ' '
		}
		if i < cursor {
			cur++
		}
		out = append(out, r)
	}
	return out, cur
}

// drawScroll returns the first rune to show so that the text before cur and the caret cell fit in avail cells.
func drawScroll(r []rune, cur, avail int) int {
	caret := 1
	if cur < len(r) {
		caret = max(1, ansi.StringWidth(string(r[cur])))
	}
	// Walk back rune by rune, then correct for grapheme clusters, which StringWidth measures as a whole.
	start, w := cur, 0
	for start > 0 {
		w += ansi.StringWidth(string(r[start-1]))
		if w+caret > avail {
			break
		}
		start--
	}
	for start < cur && ansi.StringWidth(string(r[start:cur]))+caret > avail {
		start++
	}
	return start
}

// renderStatus draws the status line with the key hints that fit, one line of exactly width cells:
// the model, the mode, the limits, the context, then what claude does, which changes size often,
// last, so that the rest stays put.
func renderStatus(st Status, hints []string, width int) string {
	dot := styleLime.Render("●")
	switch {
	case st.State == "exited":
		dot = styleErr.Render("●")
	case st.State == "starting":
		dot = styleAccent.Render(drawSpinner[st.Frame%len(drawSpinner)])
	case st.Busy:
		dot = styleAccent.Render("●")
	}
	// The steady part, each with the turn it goes in when the screen is too narrow for it and
	// drawStatusMoving cells of the rest: what claude does says more. The mode never goes.
	type part struct {
		s    string
		drop int
	}
	var parts []part
	if st.Model != "" {
		model := styleFg.Render(drawOneLine(st.Model))
		if st.Effort != "" {
			model += styleDim.Render(" " + drawOneLine(st.Effort))
		}
		parts = append(parts, part{model, 1})
	}
	if mode := drawMode(st.Mode); mode != "" {
		parts = append(parts, part{mode, 0})
	}
	if st.Usage != "" {
		parts = append(parts, part{drawUsage(st.Usage), 3})
	}
	if st.Context > 0 {
		parts = append(parts, part{drawContext(st.Context), 2})
	}
	if st.Replay {
		parts = append(parts, part{styleFg.Render("replay"), 4})
	}
	if st.Tasks > 0 {
		label := "tasks"
		if st.Tasks == 1 {
			label = "task"
		}
		parts = append(parts, part{lipgloss.NewStyle().Foreground(theme.Blue).Render(fmt.Sprintf("%d %s", st.Tasks, label)), 0})
	}
	var steady, moving []string
	for turn := 1; ; turn++ {
		steady = steady[:0]
		for _, p := range parts {
			steady = append(steady, p.s)
		}
		if turn > 4 || 2+ansi.StringWidth(strings.Join(steady, " · "))+3+drawStatusMoving <= width-4 {
			break
		}
		parts = slices.DeleteFunc(parts, func(p part) bool { return p.drop == turn })
	}
	spin := styleAccent.Render(drawSpinner[st.Frame%len(drawSpinner)]) + " "
	state := drawOneLine(st.State)
	if state == "idle" && (st.Tasks > 0 || st.Wakeup != "") {
		state = "waiting"
		if st.Wakeup != "" {
			state += " " + st.Wakeup
		}
	}
	switch {
	case st.Busy:
		s := spin + drawShimmer(state, st.Frame, theme.Fg)
		if st.Elapsed != "" {
			s += styleDim.Render(" " + st.Elapsed)
		}
		moving = append(moving, s)
	case state != "" && st.Alert:
		moving = append(moving, styleErr.Render(state))
	case state != "":
		moving = append(moving, styleFg.Render(state))
	}
	sep := styleDim.Render(" · ")
	join := func() string { return dot + " " + strings.Join(slices.Concat(steady, moving), sep) }

	// The hints that fit beside the steady part and drawStatusMoving cells of the rest: they do not
	// come and go as the rest changes size. The rest is cut to the room they leave. A copy just
	// made has its note there instead, light blue, fading.
	hintStyle := styleDim
	if st.Noted > 0 {
		hints, hintStyle = []string{cmp.Or(st.Note, drawNoted)}, lipgloss.NewStyle().Foreground(theme.Mix(theme.Bg, copiedColor, st.Noted))
	}
	inner := width - 4
	budget := ansi.StringWidth(dot + " " + strings.Join(steady, sep))
	if len(moving) > 0 {
		budget += 3 + drawStatusMoving
	}
	for len(hints) > 0 && budget+2+ansi.StringWidth(strings.Join(hints, " · ")) > inner {
		hints = hints[1:]
	}
	room := inner
	if len(hints) > 0 {
		room -= 2 + ansi.StringWidth(strings.Join(hints, " · "))
	}
	// What claude does stays, cut only as a last resort.
	line := join()
	for len(moving) > 1 && ansi.StringWidth(line) > room {
		moving = moving[:len(moving)-1]
		line = join()
	}
	if ansi.StringWidth(line) > room {
		line = ansi.Truncate(line, max(0, room), "…")
	}
	if len(hints) > 0 {
		h := strings.Join(hints, " · ")
		line += strings.Repeat(" ", max(0, inner-ansi.StringWidth(line)-ansi.StringWidth(h))) + hintStyle.Render(h)
	}
	return drawFit("  "+line, width)
}

// drawStatusMoving is the room the status line keeps for what changes size often.
const drawStatusMoving = 30

// drawUsage draws the use of each rate-limit window in Status.Usage ("5h 9% 4h12m · 7d 58% fable
// 3% 2d8h"): the windows and the resets grey, each use coloured by drawFull; a window at its limit
// ("5h limit until 13:30") red, and extra usage paying past it yellow.
func drawUsage(usage string) string {
	parts := strings.Split(usage, " · ")
	for i, p := range parts {
		name, rest, _ := strings.Cut(p, " ")
		use, _, _ := strings.Cut(rest, " ")
		switch _, err := strconv.Atoi(strings.TrimSuffix(use, "%")); {
		case strings.HasSuffix(use, "%") && err == nil:
			var b strings.Builder
			for words := strings.Fields(p); len(words) > 0; { // "7d 58% fable 3% 2d8h": name and use in pairs, then the reset
				if len(words) == 1 {
					b.WriteString(styleDim.Render(" " + words[0]))
					break
				}
				pct, _ := strconv.Atoi(strings.TrimSuffix(words[1], "%"))
				name := words[0] + " "
				if b.Len() > 0 {
					name = " " + name
				}
				b.WriteString(styleDim.Render(name) + drawFull(pct).Render(words[1]))
				words = words[2:]
			}
			parts[i] = b.String()
		case strings.HasPrefix(rest, "limit "):
			parts[i] = styleDim.Render(name+" ") + styleErr.Render(rest)
		case p == drawExtraUsage:
			parts[i] = styleModeAuto.Render(p)
		default:
			parts[i] = styleFg.Render(p)
		}
	}
	return strings.Join(parts, styleDim.Render(" · "))
}

// drawExtraUsage ends Status.Usage while extra usage pays past a window's limit.
const drawExtraUsage = "extra usage"

// drawContext is how full main's context is, in few cells: "ctx" grey, the percentage coloured
// by drawFull.
func drawContext(f float64) string {
	pct := int(math.Round(min(max(f, 0), 1) * 100))
	return styleDim.Render("ctx ") + drawFull(pct).Render(fmt.Sprintf("%d%%", pct))
}

// drawFull is the colour of a share used up: as the auto mode from 80%, in Claude's own orange
// from 90%.
func drawFull(pct int) lipgloss.Style {
	switch {
	case pct >= 90:
		return styleAccent
	case pct >= 80:
		return styleModeAuto
	}
	return styleFg
}

// The colours of the permission modes in Claude Code's dark theme.
var (
	styleModePlan   = lipgloss.NewStyle().Foreground(theme.Teal)   // Claude Code's planMode
	styleModeAccept = lipgloss.NewStyle().Foreground(theme.Violet) // autoAccept
	styleModeAuto   = lipgloss.NewStyle().Foreground(theme.Yellow) // warning
	styleModeBypass = lipgloss.NewStyle().Foreground(theme.Red)    // error
)

// drawMode labels a permission mode as Claude Code does; the default mode shows nothing.
func drawMode(mode string) string {
	switch mode {
	case "":
		return ""
	case "default", "manual": // claude asks before what may change something
		return styleFg.Render("⏵ manual mode")
	case "plan":
		return styleModePlan.Render("⏸ plan mode")
	case "acceptEdits":
		return styleModeAccept.Render("⏵⏵ accept edits")
	case "auto":
		return styleModeAuto.Render("⏵⏵ auto mode")
	case "bypassPermissions":
		return styleModeBypass.Render("⏵⏵ bypass permissions")
	case "dontAsk":
		return styleModeBypass.Render("⏵⏵ don't ask")
	}
	return styleAccent.Render("⏵⏵ " + drawOneLine(mode))
}
