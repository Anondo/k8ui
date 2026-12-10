package tui

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Anondo/k8ui/internal/ui/filter"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// logLine is one log line, kept plain for the filter and saving and formatted for showing.
type logLine struct {
	tag    string // a workload's pod tag, e.g. "[ckjwt] "; "" for one pod's logs
	color  string // the tag's colour, e.g. "[info]"
	stamp  string // the server's timestamp, "" if none
	text   string // formatted for tview: ANSI colours translated, tags escaped
	plain  string // without colours
	marker bool   // a note from k8ui, e.g. a new pod: always shown, never saved
}

// logView fits its title to its width each time it's drawn.
type logView struct {
	*tview.TextView
	fit func(width int)
}

// Draw fits the title, then draws the view.
func (v *logView) Draw(screen tcell.Screen) {
	_, _, w, _ := v.GetRect()
	v.fit(w)
	v.TextView.Draw(screen)
}

// logPane shows log lines with the / filter, keeping the last logMaxLines; UI goroutine only.
type logPane struct {
	view       *tview.TextView
	layout     *tview.Flex // the view, with the filter box under it while editing
	head       string      // the title's subject, e.g. "web-0 › app", unescaped
	modes      []string    // the title's modes, e.g. "[good]following[-]"
	input      *tview.InputField
	focus      func(tview.Primitive)
	changed    func() // the title should be drawn again, e.g. the match count changed
	lines      []logLine
	dropped    int  // older lines let go to keep the buffer bounded
	received   int  // lines (not markers) since the last reset
	waiting    bool // the view shows a message, not lines
	filter     string
	matched    int // lines (not markers) the filter matches
	follow     bool
	timestamps bool
}

// newLogPane returns an empty pane; changed runs when the title should be drawn again.
func newLogPane(focus func(tview.Primitive), changed func()) *logPane {

	p := &logPane{focus: focus, changed: changed, follow: true}

	p.view = tview.NewTextView().
		SetDynamicColors(true).
		SetScrollable(true).
		SetWrap(true).
		SetMaxLines(logMaxLines)
	p.view.SetBorder(true)

	p.layout = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(&logView{TextView: p.view, fit: p.fitTitle}, 0, 1, true)

	p.input = filter.NewInput(p.setFilter)
	p.input.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEscape {
			p.input.SetText("")
		}
		p.focus(p.view)
	})
	p.input.SetBlurFunc(func() { p.layout.RemoveItem(p.input) })

	return p
}

// reset empties the pane and shows msg until lines arrive.
func (p *logPane) reset(msg string) {
	p.lines, p.dropped, p.received, p.matched = nil, 0, 0, 0
	p.message(msg)
}

// message shows msg in place of the lines, e.g. an error; lines arriving later replace it.
func (p *logPane) message(msg string) {
	p.waiting = true
	p.view.SetText(msg)
	p.changed()
}

// add appends lines, showing those the filter matches and following the end if on.
func (p *logPane) add(lines []logLine) {

	if len(lines) == 0 {
		return
	}

	if p.waiting {
		p.waiting = false
		p.view.Clear()
	}

	var b strings.Builder
	for _, l := range lines {
		if !l.marker {
			p.received++
		}
		if p.matches(l) {
			if !l.marker {
				p.matched++
			}
			b.WriteString(p.render(l))
		}
	}

	p.lines = append(p.lines, lines...)
	if over := len(p.lines) - logMaxLines; over > 0 {
		for _, l := range p.lines[:over] {
			if !l.marker {
				p.dropped++
				if p.matches(l) {
					p.matched--
				}
			}
		}
		p.lines = append([]logLine(nil), p.lines[over:]...)
	}

	_, _ = p.view.Write([]byte(b.String()))
	if p.follow {
		p.view.ScrollToEnd()
	}
	if p.filter != "" {
		p.changed()
	}
}

// note adds a k8ui note, e.g. that the stream ended.
func (p *logPane) note(tag, color, text string) {
	p.add([]logLine{{tag: tag, color: color, text: text, marker: true}})
}

// matches reports whether l is shown under the filter: notes always are.
func (p *logPane) matches(l logLine) bool {
	return l.marker || p.filter == "" || strings.Contains(strings.ToLower(l.tag+l.plain), strings.ToLower(p.filter))
}

// render formats l for the view: tag, timestamp if shown, then the text with filter matches highlighted.
func (p *logPane) render(l logLine) string {

	var b strings.Builder
	if l.tag != "" {
		b.WriteString(l.color + tview.Escape(l.tag) + "[-:-:-]")
	}
	if p.timestamps && l.stamp != "" {
		b.WriteString("[muted]" + l.stamp + "[-] ")
	}
	if p.filter != "" && !l.marker {
		b.WriteString(highlight(l.plain, p.filter))
	} else {
		b.WriteString(l.text)
	}
	b.WriteString("[-:-:-]\n")

	return b.String()
}

// highlight escapes s, showing each case-insensitive match of want in reverse video.
func highlight(s, want string) string {

	lower, w := strings.ToLower(s), strings.ToLower(want)
	if len(lower) != len(s) || w == "" {
		return tview.Escape(s) // lowercasing changed the length: positions wouldn't line up
	}

	var b strings.Builder
	for {
		i := strings.Index(lower, w)
		if i < 0 {
			b.WriteString(tview.Escape(s))
			return b.String()
		}
		b.WriteString(tview.Escape(s[:i]) + "[::r]" + tview.Escape(s[i:i+len(w)]) + "[::-]")
		s, lower = s[i+len(w):], lower[i+len(w):]
	}
}

// redraw shows the buffer again, e.g. after the filter or timestamps changed.
func (p *logPane) redraw() {

	if p.waiting {
		return
	}

	var b strings.Builder
	p.matched = 0
	for _, l := range p.lines {
		if p.matches(l) {
			if !l.marker {
				p.matched++
			}
			b.WriteString(p.render(l))
		}
	}

	p.view.SetText(b.String())
	if p.follow {
		p.view.ScrollToEnd()
	}
	p.changed()
}

// setFilter shows only the lines containing text, ignoring case ("" shows all).
func (p *logPane) setFilter(text string) {
	if text != p.filter {
		p.filter = text
		p.redraw()
	}
}

// openFilter shows the filter box under the logs and focuses it.
func (p *logPane) openFilter() {
	if p.layout.GetItemCount() == 1 {
		p.layout.AddItem(p.input, 1, 0, false)
	}
	p.input.SetText(p.filter)
	p.focus(p.input)
}

// clearFilter removes an active filter, reporting whether there was one.
func (p *logPane) clearFilter() bool {
	if p.filter == "" {
		return false
	}
	p.input.SetText("") // calls setFilter
	return true
}

// setTimestamps shows or hides each line's timestamp.
func (p *logPane) setTimestamps(on bool) {
	p.timestamps = on
	p.redraw()
}

// filterTitle is the title part saying what the filter shows, e.g. "/timeout (12 of 3400)", or "/timeout 12/3400" short; "" when off.
func (p *logPane) filterTitle(short bool) string {
	if p.filter == "" {
		return ""
	}
	if short {
		return fmt.Sprintf("[accent]/%s[-] %d/%d", tview.Escape(p.filter), p.matched, p.received-p.dropped)
	}
	return fmt.Sprintf("[accent]/%s[-] (%d of %d)", tview.Escape(p.filter), p.matched, p.received-p.dropped)
}

// setTitle titles the logs "Logs: head · modes · filter", fitted to the view's width.
func (p *logPane) setTitle(head string, modes []string) {
	p.head, p.modes = head, modes
	_, _, w, _ := p.view.GetRect()
	p.fitTitle(w)
}

// fitTitle fits the title to width: it drops "Logs:", then shortens the filter count, then the head (in the middle).
func (p *logPane) fitTitle(width int) {

	build := func(prefix, head string, short bool) string {
		parts := append([]string{tview.Escape(head)}, p.modes...)
		if f := p.filterTitle(short); f != "" {
			parts = append(parts, f)
		}
		return " " + prefix + strings.Join(parts, " · ") + " "
	}

	room := width - 2 // the corners
	title := build("Logs: ", p.head, false)
	if width > 0 && tview.TaggedStringWidth(title) > room {
		title = build("", p.head, false)
		if tview.TaggedStringWidth(title) > room {
			title = build("", p.head, true)
		}
		if over := tview.TaggedStringWidth(title) - room; over > 0 {
			title = build("", cutMiddle(p.head, max(len([]rune(p.head))-over, 3)), true)
		}
	}

	p.view.SetTitle(title)
}

// shown returns the lines as shown, without colours or notes, for saving.
func (p *logPane) shown() []string {
	var out []string
	for _, l := range p.lines {
		if l.marker || !p.matches(l) {
			continue
		}
		line := l.tag
		if p.timestamps && l.stamp != "" {
			line += l.stamp + " "
		}
		out = append(out, line+l.plain)
	}
	return out
}

// newLogLine splits a raw line into its timestamp (when the server was asked for them) and text.
func newLogLine(raw string, stamped bool) logLine {

	raw = strings.TrimRight(raw, "\r\n")

	var stamp string
	if stamped {
		if s, rest, ok := strings.Cut(raw, " "); ok {
			if _, err := time.Parse(time.RFC3339Nano, s); err == nil {
				stamp, raw = s, rest
			}
		}
	}

	return logLine{stamp: stamp, text: formatLogText(raw), plain: ansiPattern.ReplaceAllString(raw, "")}
}

// pumpLog reads lines from r, handing them to flush in batches (at most every logFlushInterval) until the stream ends or ctx is done; flush runs on the caller's goroutine.
func pumpLog(ctx context.Context, r io.Reader, stamped bool, flush func([]logLine)) {

	lines := make(chan string, 1024)

	// Reader: ends when the stream ends or ctx cancellation aborts the read.
	go func() {
		defer close(lines)
		br := bufio.NewReaderSize(r, 64*1024)
		for {
			s, err := br.ReadString('\n')
			if s != "" {
				select {
				case lines <- s:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	ticker := time.NewTicker(logFlushInterval)
	defer ticker.Stop()

	var batch []logLine
	send := func() {
		if len(batch) > 0 {
			flush(batch)
			batch = nil
		}
	}

	for {
		select {
		case s, ok := <-lines:
			if !ok {
				send()
				return
			}
			batch = append(batch, newLogLine(s, stamped))
			if len(batch) >= logFlushLines {
				send()
			}
		case <-ticker.C:
			send()
		case <-ctx.Done():
			return
		}
	}
}
