package theme

import (
	"math"
	"slices"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// luminance is a colour's WCAG relative luminance.
func luminance(c tcell.Color) float64 {
	r, g, b := c.RGB()
	lin := func(v int32) float64 {
		s := float64(v) / 255
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

// contrast is the WCAG contrast ratio of two colours, from 1 to 21.
func contrast(a, b tcell.Color) float64 {
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

// Every named theme must be readable: text and statuses stand out from the background, and the selected row from itself.
func TestNamedThemesAreReadable(t *testing.T) {

	for _, th := range All() {
		if th.TerminalCells {
			continue // the default theme uses the terminal's colours, whatever they are
		}

		checks := []struct {
			what   string
			fg, bg tcell.Color
			min    float64
		}{
			{"text", th.Text, th.Background, 4.5},
			{"selected row", th.SelectionFg, th.SelectionBg, 4.5},
			{"text in fields and buttons", th.Text, th.Field, 4.5},
			{"good", th.Good, th.Background, 3},
			{"warn", th.Warn, th.Background, 3},
			{"bad", th.Bad, th.Background, 3},
			{"info", th.Info, th.Background, 3},
			{"accent", th.Accent, th.Background, 3},
			{"title", th.Title, th.Background, 3},
			{"focused border", th.FocusBorder, th.Background, 3},
			{"muted", th.Muted, th.Background, 2},
			{"disabled button", th.Muted, th.Field, 1.8},
		}
		for _, c := range checks {
			if got := contrast(c.fg, c.bg); got < c.min {
				t.Errorf("%s: %s contrast %.2f, want at least %.1f", th.Name, c.what, got, c.min)
			}
		}

		if th.Field == th.Background {
			t.Errorf("%s: fields must stand out from the background", th.Name)
		}
		if th.Good == th.Warn || th.Warn == th.Bad || th.Good == th.Bad {
			t.Errorf("%s: good, warn and bad must differ", th.Name)
		}
	}
}

func TestThemeList(t *testing.T) {

	names := Names()
	if names[0] != "default" || len(names) != len(others)+1 {
		t.Fatalf("Names() = %q, want default first then every theme", names)
	}
	if !slices.IsSorted(names[1:]) {
		t.Errorf("themes after default should be alphabetical: %q", names)
	}
	for _, want := range []string{"nord", "dracula", "gruvbox", "catppuccin", "solarized-dark", "solarized-light", "mono", "batman", "ironman", "doctor-doom", "captain-america"} {
		if !slices.Contains(names, want) {
			t.Errorf("no %s theme", want)
		}
	}

	if th, ok := Get("Doctor-Doom"); !ok || th.Name != "doctor-doom" {
		t.Errorf("Get should ignore case; got %q, %v", th.Name, ok)
	}
	if _, ok := Get("joker"); ok {
		t.Error("Get(joker) found a theme")
	}
}

func TestApply(t *testing.T) {

	t.Cleanup(func() { Apply(Default) })

	nord, _ := Get("nord")
	Apply(nord)

	if Current().Name != "nord" {
		t.Fatalf("Current() = %q", Current().Name)
	}
	if tview.Styles.ContrastBackgroundColor != nord.Field {
		t.Error("buttons and fields should use the theme's field colour")
	}
	if tview.Styles.PrimitiveBackgroundColor != nord.Background || tview.Styles.BorderColor != nord.Border || tview.Styles.PrimaryTextColor != nord.Text {
		t.Error("tview's styles don't follow the theme")
	}
	if tview.Borders.TopLeft != '╭' || tview.Borders.TopLeftFocus != '╭' {
		t.Errorf("nord's rounded corners weren't applied: %q %q", tview.Borders.TopLeft, tview.Borders.TopLeftFocus)
	}
	for role, want := range map[string]tcell.Color{"good": nord.Good, "warn": nord.Warn, "bad": nord.Bad, "muted": nord.Muted, "info": nord.Info, "accent": nord.Accent} {
		if got := tcell.GetColor(role); got != want {
			t.Errorf("tag [%s] = %v, want %v", role, got, want)
		}
	}

	// The default theme puts tview's own styles and lines back.
	Apply(Default)
	if tview.Styles != tviewDefaults || tview.Borders != bordersDefault {
		t.Error("the default theme should restore tview's own styles and lines")
	}
	if tcell.GetColor("warn") != tcell.ColorYellow || tcell.GetColor("muted") != tcell.ColorGray {
		t.Error("the default theme's roles should be the colours k8ui always used")
	}
}

func TestFrames(t *testing.T) {

	cases := []struct {
		lines            Lines
		plain, focused   rune // top-left corners
		plainH, focusedH rune
	}{
		{Plain, '┌', '╔', '─', '═'},
		{Rounded, '╭', '╭', '─', '─'},
		{Heavy, '┌', '┏', '─', '━'},
	}
	for _, c := range cases {
		th := Theme{Lines: c.lines}
		if f := th.Frame(false); f.TL != c.plain || f.H != c.plainH {
			t.Errorf("lines %d unfocused: %+v", c.lines, f)
		}
		if f := th.Frame(true); f.TL != c.focused || f.H != c.focusedH {
			t.Errorf("lines %d focused: %+v", c.lines, f)
		}
	}
}

func TestSelectionAndFill(t *testing.T) {

	batman, _ := Get("batman")

	if fg, bg, _ := batman.Selection().Decompose(); fg != batman.SelectionFg || bg != batman.SelectionBg {
		t.Errorf("selection = %v on %v", fg, bg)
	}

	// Cells left default take the theme's colours; set ones and attributes stay.
	fg, bg, attr := batman.Fill(tcell.StyleDefault.Bold(true)).Decompose()
	if fg != batman.Text || bg != batman.Background || attr&tcell.AttrBold == 0 {
		t.Errorf("Fill(bold) = %v on %v (%v)", fg, bg, attr)
	}
	if fg, _, _ := batman.Fill(tcell.StyleDefault.Foreground(tcell.ColorRed)).Decompose(); fg != tcell.ColorRed {
		t.Errorf("Fill replaced a set colour: %v", fg)
	}

	// The default theme leaves cells in the terminal's colours.
	if got := Default.Fill(tcell.StyleDefault); got != tcell.StyleDefault {
		t.Errorf("default Fill = %v, want the style unchanged", got)
	}
}
