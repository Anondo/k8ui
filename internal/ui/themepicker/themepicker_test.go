package themepicker

import (
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/Anondo/k8ui/internal/ui/theme"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// picker runs a navigator on a simulated screen with the picker open, returning what gets picked.
func picker(t *testing.T) (tcell.SimulationScreen, *tview.Application, <-chan theme.Theme) {
	t.Helper()

	screen := tcell.NewSimulationScreen("UTF-8")
	app := tview.NewApplication().SetScreen(screen)
	screen.SetSize(120, 30)
	n := nav.New(app, tview.NewBox(), 0)
	t.Cleanup(n.Close)
	app.SetRoot(n.Root(), true)
	n.Push(&nav.Screen{Name: "main", View: tview.NewBox()})

	picked := make(chan theme.Theme, 1)
	Show(n, func(th theme.Theme) { picked <- th })

	go func() { _ = app.Run() }()
	t.Cleanup(app.Stop)
	return screen, app, picked
}

// screenText returns what's on screen once the app has drawn.
func screenText(app *tview.Application, screen tcell.SimulationScreen) string {
	app.QueueUpdateDraw(func() {})
	out := make(chan string, 1)
	app.QueueUpdate(func() {
		cells, w, _ := screen.GetContents()
		var b strings.Builder
		for i, c := range cells {
			if len(c.Runes) > 0 {
				b.WriteString(string(c.Runes))
			} else {
				b.WriteByte(' ')
			}
			if (i+1)%w == 0 {
				b.WriteByte('\n')
			}
		}
		out <- b.String()
	})
	return <-out
}

// styleOf returns the style of the first cell of text on screen.
func styleOf(t *testing.T, app *tview.Application, screen tcell.SimulationScreen, text string) tcell.Style {
	t.Helper()
	for y, line := range strings.Split(screenText(app, screen), "\n") {
		if i := strings.Index(line, text); i >= 0 {
			_, style, _ := screen.Get(len([]rune(line[:i])), y)
			return style
		}
	}
	t.Fatalf("%q isn't on screen", text)
	return tcell.StyleDefault
}

func TestPickerPreviewsAndPicks(t *testing.T) {

	screen, app, picked := picker(t)

	text := screenText(app, screen)
	for _, want := range []string{" Theme ", "default (current)", "solarized-light ", "batman", "doctor-doom", "Pods (shop)", "CrashLoop", "Esc cancel"} {
		if !strings.Contains(text, want) {
			t.Fatalf("picker lacks %q:\n%s", want, text)
		}
	}

	// Moving to batman previews it: its yellow focused border and red crash loop.
	screen.InjectKey(tcell.KeyDown, 0, tcell.ModNone)
	batman, _ := theme.Get("batman")
	deadline := time.Now().Add(2 * time.Second)
	for {
		fg, bg, _ := styleOf(t, app, screen, "CrashLoop").Decompose()
		if fg == batman.Bad && bg == batman.Background {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the preview didn't switch to batman: CrashLoop is %v on %v", fg, bg)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if fg, _, _ := styleOf(t, app, screen, "Pods (shop)").Decompose(); fg != batman.Title {
		t.Errorf("preview title colour = %v, want batman's %v", fg, batman.Title)
	}

	// Enter picks it; the caller rebuilds the UI.
	screen.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	select {
	case th := <-picked:
		if th.Name != "batman" {
			t.Errorf("picked %q, want batman", th.Name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Enter didn't pick the theme")
	}
	if !strings.Contains(screenText(app, screen), " Theme ") {
		t.Error("the picker closed itself; it should stay until the UI is rebuilt, so the panel below isn't refocused and reloaded")
	}
}

func TestPickerCurrentThemeIsNotPickedAgain(t *testing.T) {

	screen, app, picked := picker(t)

	screen.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	deadline := time.Now().Add(2 * time.Second)
	for strings.Contains(screenText(app, screen), " Theme ") {
		if time.Now().After(deadline) {
			t.Fatal("Enter on the current theme didn't close the picker")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case th := <-picked:
		t.Errorf("picked %q again; the current theme needs no rebuild", th.Name)
	default:
	}
}

func TestPreviewDrawsEachBorderStyle(t *testing.T) {

	for _, name := range []string{"default", "nord", "doctor-doom"} {
		th, _ := theme.Get(name)
		screen := tcell.NewSimulationScreen("UTF-8")
		if err := screen.Init(); err != nil {
			t.Fatal(err)
		}
		screen.SetSize(previewWidth, previewRows)

		p := &preview{Box: tview.NewBox(), theme: th}
		p.SetRect(0, 0, previewWidth, previewRows)
		p.Draw(screen)

		if r, _, _ := screen.Get(0, 0); r != string(th.Frame(true).TL) {
			t.Errorf("%s: corner %q, want %q", name, r, string(th.Frame(true).TL))
		}
		screen.Fini()
	}

	// Too small to draw a sample: just the background.
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	p := &preview{Box: tview.NewBox(), theme: theme.Default}
	p.SetRect(0, 0, 8, 3)
	p.Draw(screen)
	if r, _, _ := screen.Get(0, 0); r != " " {
		t.Errorf("a tiny preview drew %q", r)
	}
}

// A dialog squeezed by a small screen gives the preview fewer rows: nothing may be drawn below them.
func TestShortPreviewStaysInItsFrame(t *testing.T) {

	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	screen.SetSize(previewWidth, previewRows+2)

	th, _ := theme.Get("nord")
	for h := 4; h < previewRows; h++ {
		screen.Clear()
		p := &preview{Box: tview.NewBox(), theme: th}
		p.SetRect(0, 0, previewWidth, h)
		p.Draw(screen)

		if r, _, _ := screen.Get(0, h-1); r != string(th.Frame(true).BL) {
			t.Errorf("height %d: bottom-left corner is %q, want the frame's", h, r)
		}
		for y := h; y < previewRows+2; y++ {
			for x := 0; x < previewWidth; x++ {
				if r, _, _ := screen.Get(x, y); r != " " && r != "" {
					t.Fatalf("height %d: drew %q at row %d, below the preview", h, r, y)
				}
			}
		}
		for x := 1; x < previewWidth-1; x++ {
			if r, _, _ := screen.Get(x, h-1); r != string(th.Frame(true).H) {
				t.Fatalf("height %d: the bottom border has %q at column %d", h, r, x)
			}
		}
	}
}

// The longest theme name, marked as current, must show whole.
func TestPickerShowsLongCurrentNamesWhole(t *testing.T) {

	t.Cleanup(func() { theme.Apply(theme.Default) })
	longest := theme.Default
	for _, th := range theme.All() {
		if len(th.Name) > len(longest.Name) {
			longest = th
		}
	}
	theme.Apply(longest)

	screen, app, _ := picker(t)
	if want := longest.Name + " (current)"; !strings.Contains(screenText(app, screen), want) {
		t.Errorf("%q isn't shown whole:\n%s", want, screenText(app, screen))
	}
}
