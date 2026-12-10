package theme

import "github.com/gdamore/tcell/v2"

// hex is a 0xRRGGBB colour; terminals without true colour get the nearest one they have.
func hex(v int32) tcell.Color {
	return tcell.NewHexColor(v)
}

// Default is k8ui's original look: tview's own colours, terminal colours in table cells, and standard colours for statuses.
var Default = Theme{
	Name:          "default",
	Background:    tcell.ColorBlack,
	Text:          tcell.ColorWhite,
	Muted:         tcell.ColorGray,
	Border:        tcell.ColorWhite,
	FocusBorder:   tcell.ColorWhite,
	Title:         tcell.ColorWhite,
	SelectionBg:   tcell.ColorWhite,
	SelectionFg:   tcell.ColorBlack,
	Good:          tcell.ColorGreen,
	Warn:          tcell.ColorYellow,
	Bad:           tcell.ColorRed,
	Info:          tcell.ColorAqua,
	Accent:        tcell.ColorYellow,
	Lines:         Plain,
	TerminalCells: true,
}

// others are the named themes besides the default.
var others = []Theme{
	{
		Name: "nord", Lines: Rounded,
		Background: hex(0x2E3440), Text: hex(0xD8DEE9), Muted: hex(0x7B88A1),
		Border: hex(0x4C566A), Field: hex(0x3B4252), FocusBorder: hex(0x88C0D0), Title: hex(0x88C0D0),
		SelectionBg: hex(0x88C0D0), SelectionFg: hex(0x2E3440),
		Good: hex(0xA3BE8C), Warn: hex(0xEBCB8B), Bad: hex(0xBF616A), Info: hex(0x81A1C1), Accent: hex(0x88C0D0),
	},
	{
		Name: "dracula", Lines: Plain,
		Background: hex(0x282A36), Text: hex(0xF8F8F2), Muted: hex(0x6272A4),
		Border: hex(0x44475A), Field: hex(0x44475A), FocusBorder: hex(0xBD93F9), Title: hex(0xFF79C6),
		SelectionBg: hex(0xBD93F9), SelectionFg: hex(0x282A36),
		Good: hex(0x50FA7B), Warn: hex(0xF1FA8C), Bad: hex(0xFF5555), Info: hex(0x8BE9FD), Accent: hex(0xFF79C6),
	},
	{
		Name: "gruvbox", Lines: Plain,
		Background: hex(0x282828), Text: hex(0xEBDBB2), Muted: hex(0x928374),
		Border: hex(0x504945), Field: hex(0x3C3836), FocusBorder: hex(0xFABD2F), Title: hex(0xFABD2F),
		SelectionBg: hex(0xFABD2F), SelectionFg: hex(0x282828),
		Good: hex(0xB8BB26), Warn: hex(0xFABD2F), Bad: hex(0xFB4934), Info: hex(0x83A598), Accent: hex(0xFE8019),
	},
	{
		Name: "catppuccin", Lines: Rounded,
		Background: hex(0x1E1E2E), Text: hex(0xCDD6F4), Muted: hex(0x7F849C),
		Border: hex(0x45475A), Field: hex(0x313244), FocusBorder: hex(0xCBA6F7), Title: hex(0xCBA6F7),
		SelectionBg: hex(0xCBA6F7), SelectionFg: hex(0x1E1E2E),
		Good: hex(0xA6E3A1), Warn: hex(0xF9E2AF), Bad: hex(0xF38BA8), Info: hex(0x89DCEB), Accent: hex(0xF5C2E7),
	},
	{
		Name: "solarized-dark", Lines: Plain,
		Background: hex(0x002B36), Text: hex(0x93A1A1), Muted: hex(0x657B83),
		Border: hex(0x586E75), Field: hex(0x073642), FocusBorder: hex(0x268BD2), Title: hex(0x268BD2),
		SelectionBg: hex(0x93A1A1), SelectionFg: hex(0x002B36),
		Good: hex(0x859900), Warn: hex(0xB58900), Bad: hex(0xDC322F), Info: hex(0x2AA198), Accent: hex(0xCB4B16),
	},
	{
		Name: "solarized-light", Lines: Plain,
		Background: hex(0xFDF6E3), Text: hex(0x536870), Muted: hex(0x93A1A1),
		Border: hex(0x93A1A1), Field: hex(0xEEE8D5), FocusBorder: hex(0x268BD2), Title: hex(0x268BD2),
		SelectionBg: hex(0x586E75), SelectionFg: hex(0xFDF6E3),
		Good: hex(0x738A00), Warn: hex(0xA07800), Bad: hex(0xDC322F), Info: hex(0x218F87), Accent: hex(0xCB4B16),
	},
	{
		// Greyscale: statuses differ by brightness, failures brightest.
		Name: "mono", Lines: Plain,
		Background: hex(0x000000), Text: hex(0xC0C0C0), Muted: hex(0x6C6C6C),
		Border: hex(0x808080), Field: hex(0x303030), FocusBorder: hex(0xFFFFFF), Title: hex(0xFFFFFF),
		SelectionBg: hex(0xFFFFFF), SelectionFg: hex(0x000000),
		Good: hex(0xA8A8A8), Warn: hex(0xD0D0D0), Bad: hex(0xFFFFFF), Info: hex(0xB2B2B2), Accent: hex(0xFFFFFF),
	},
	{
		Name: "batman", Lines: Plain,
		Background: hex(0x0D0D0D), Text: hex(0xD6D6D6), Muted: hex(0x6B6B6B),
		Border: hex(0x3A3A3A), Field: hex(0x262626), FocusBorder: hex(0xFFD200), Title: hex(0xFFD200),
		SelectionBg: hex(0xFFD200), SelectionFg: hex(0x0D0D0D),
		Good: hex(0x8FBF5A), Warn: hex(0xFFB000), Bad: hex(0xE0423A), Info: hex(0x5B8DB8), Accent: hex(0xFFD200),
	},
	{
		Name: "ironman", Lines: Plain,
		Background: hex(0x1A0A0A), Text: hex(0xF2E6D9), Muted: hex(0x8C6B5E),
		Border: hex(0x5C1A1A), Field: hex(0x3A1414), FocusBorder: hex(0xE62429), Title: hex(0xF4C430),
		SelectionBg: hex(0x8E1414), SelectionFg: hex(0xF4C430),
		Good: hex(0x9CCC65), Warn: hex(0xFFA726), Bad: hex(0xFF5252), Info: hex(0x7FDBFF), Accent: hex(0xF4C430),
	},
	{
		Name: "doctor-doom", Lines: Heavy,
		Background: hex(0x121614), Text: hex(0xC9CED1), Muted: hex(0x6E7579),
		Border: hex(0x2F3B34), Field: hex(0x1F2A24), FocusBorder: hex(0x3FA34D), Title: hex(0xC0C0C0),
		SelectionBg: hex(0x2E6B3A), SelectionFg: hex(0xE8ECEE),
		Good: hex(0x5FBF6A), Warn: hex(0xD4A017), Bad: hex(0xC0392B), Info: hex(0x8FA3AD), Accent: hex(0x3FA34D),
	},
	{
		Name: "captain-america", Lines: Rounded,
		Background: hex(0x0B1A3A), Text: hex(0xF5F5F5), Muted: hex(0x8A9BBF),
		Border: hex(0x2C4A85), Field: hex(0x1C3166), FocusBorder: hex(0xD7263D), Title: hex(0xFFFFFF),
		SelectionBg: hex(0xD7263D), SelectionFg: hex(0xFFFFFF),
		Good: hex(0x6BCB77), Warn: hex(0xF2C14E), Bad: hex(0xFF6B6B), Info: hex(0x7FB2F0), Accent: hex(0x7FB2F0),
	},
}
