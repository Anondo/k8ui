package tui

import (
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// titleFrame holds a bordered view and refits its title to the view's width at each draw, so a stale reason's cause stays visible.
type titleFrame struct {
	*tview.Flex
	box    *tview.Box
	title  string
	reason string                   // why the last reload failed; empty when the content is current
	width  int                      // title width at the last draw; 0 until drawn
	footer func(draw func()) string // when set, draws the view with draw and returns text for the bottom border's right end ("" for none)
}

// newTitleFrame returns an empty frame for box; add box's view to it as its only full-width item.
func newTitleFrame(box *tview.Box) *titleFrame {
	return &titleFrame{Flex: tview.NewFlex().SetDirection(tview.FlexRow), box: box}
}

// setTitle shows title, followed by the refresh-failed reason when reason isn't empty.
func (f *titleFrame) setTitle(title, reason string) {
	f.title, f.reason = title, reason
	f.box.SetTitle(fitTitle(title, reason, f.width))
}

// Draw refits the title to the current width before drawing.
func (f *titleFrame) Draw(screen tcell.Screen) {
	_, _, w, _ := f.GetRect()
	f.width = max(1, w-2)
	f.box.SetTitle(fitTitle(f.title, f.reason, f.width))
	if f.footer == nil {
		f.Flex.Draw(screen)
		return
	}
	f.drawFooter(screen, f.footer(func() { f.Flex.Draw(screen) }))
}

// drawFooter writes text into the box's bottom border, right-aligned and in the border's colour, if it fits.
func (f *titleFrame) drawFooter(screen tcell.Screen, text string) {
	x, y, w, h := f.box.GetRect()
	if text == "" {
		return
	}
	text = " " + text + " "
	width := tview.TaggedStringWidth(text)
	if h < 2 || width > w-4 {
		return
	}
	tview.Print(screen, text, x+w-2-width, y+h-1, width, tview.AlignLeft, f.box.GetBorderColor())
}

// fitTitle appends the red refresh-failed reason to title within width cells (0: no limit): the reason loses its middle, then its start,
// and only when it's down to minStaleReason does the title lose its end.
func fitTitle(title, reason string, width int) string {

	if reason == "" {
		return title
	}

	head := strings.TrimRight(title, " ") + " "
	full := head + refreshFailed(shortenMiddle(reason, staleReasonWidth))
	if width <= 0 || tview.TaggedStringWidth(full) <= width {
		return full
	}

	room := width - tview.TaggedStringWidth(head+refreshFailed(""))
	if room >= minStaleReason {
		return head + refreshFailed(shortenStart(reason, room))
	}

	marker := refreshFailed(shortenStart(reason, minStaleReason))
	return cutTagged(strings.TrimRight(head, " "), width-tview.TaggedStringWidth(marker)-1) + " " + marker
}

// refreshFailed is the red title marker for content kept after a failed reload, with its trailing space.
func refreshFailed(reason string) string {
	return "[bad]" + tview.Escape("(refresh failed: "+reason+")") + "[-] "
}

// shortenMiddle cuts s to at most max runes by replacing its middle with "…", keeping the start and the longer end.
func shortenMiddle(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	head := max / 3
	return string(r[:head]) + "…" + string(r[len(r)-(max-head-1):])
}

// shortenStart cuts s to at most max runes by replacing its start with "…", keeping the end where the cause is.
func shortenStart(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return "…" + string(r[len(r)-(max-1):])
}

// cutTagged cuts a tagged title to at most width cells, ending it with "…" when cut.
func cutTagged(s string, width int) string {
	if tview.TaggedStringWidth(s) <= width {
		return s
	}
	r := []rune(s)
	for k := len(r) - 1; k > 0; k-- {
		if c := string(r[:k]) + "[-]…"; tview.TaggedStringWidth(c) <= width {
			return c
		}
	}
	return ""
}

// deletedMarker is the title marker for an object that no longer exists, showing its last copy.
const deletedMarker = "[bad](deleted: showing the last copy)[-]"

// staleMarker says what a title shows after a failed reload: the deleted marker when the object is gone, else the reason to fit.
func staleMarker(err error) (marker, reason string) {
	if apierrors.IsNotFound(err) {
		return deletedMarker, ""
	}
	return "", err.Error()
}

// staleReasonWidth caps the reason shown in a stale title, however wide the screen.
const staleReasonWidth = 72

// minStaleReason is how much of the reason's end a narrow title keeps, cutting the title itself instead.
const minStaleReason = 28 // "…connect: connection refused"
