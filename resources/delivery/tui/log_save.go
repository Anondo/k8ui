package tui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// savedPathWidth keeps the saved notice within an 80-column title, cutting a long path in the middle so the file name shows.
const savedPathWidth = 40

// Seams for tests: the clock naming files, and the home directory ~ stands for.
var (
	logNow  = time.Now
	homeDir = os.UserHomeDir
)

// logFileName suggests a file for name's logs in the current directory, e.g. web-0-20261211-100305.log.
func logFileName(name string) string {
	name = strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(name)
	return name + "-" + logNow().Format("20060102-150405") + ".log"
}

// openSaveLogs asks where to save the lines pane shows (logs from namespace), then writes them as plain text.
func openSaveLogs(n *nav.Navigator, d Deps, namespace string, pane *logPane, name string) {

	lines := pane.shown()
	if len(lines) == 0 {
		n.Notify("[warn]⚠ no log lines to save[-]")
		return
	}

	what := fmt.Sprintf("%d lines as shown, without colours", len(lines))
	if pane.filter != "" {
		what = fmt.Sprintf("%d lines matching /%s, without colours", len(lines), tview.Escape(pane.filter))
	}
	details := []string{what}
	if pane.dropped > 0 {
		details = append(details, fmt.Sprintf("[warn]The first %d lines aren't kept: k8ui holds the last %d.[-]", pane.dropped, logMaxLines))
	}
	info := dialogLines(d, namespace, details)
	info = append(info, "")
	status := len(info) // the line saying why a save didn't happen
	info = append(info, "[muted]Enter saves · Esc cancels[-]")

	text := newDialogText(info)
	form := newDialogForm()
	input := tview.NewInputField().
		SetLabel("File: ").
		SetText(name).
		SetFieldWidth(0)
	form.AddFormItem(input)

	say := func(msg string) {
		info[status] = msg
		text.SetText(joinLines(info))
	}

	replace := "" // the existing file Enter was pressed on once, so a second Enter replaces it
	input.SetChangedFunc(func(string) {
		replace = ""
		say("[muted]Enter saves · Esc cancels[-]")
	})

	submit := func() bool {

		focusField(n, form, 0) // a refusal leaves focus in the file name, also from the Save button
		path, err := expandHome(strings.TrimSpace(input.GetText()))
		switch {
		case err != nil:
			say("[bad]⚠ " + tview.Escape(err.Error()) + "[-]")
			return true
		case path == "":
			say("[bad]⚠ type a file name[-]")
			return true
		}
		if abs, err := filepath.Abs(path); err == nil {
			path = abs // the notice says where it went
		}

		if _, err := os.Stat(path); err == nil && replace != path {
			replace = path
			say("[warn]⚠ " + tview.Escape(filepath.Base(path)) + " exists: Enter again replaces it[-]")
			return true
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			say("[bad]⚠ " + tview.Escape(err.Error()) + "[-]")
			return true
		}

		// Logs can hold secrets, so only the user may read the file.
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			say("[bad]⚠ " + tview.Escape(cutMiddle(err.Error(), confirmWidth-8)) + "[-]")
			return true
		}

		n.CloseModal()
		n.Notify(fmt.Sprintf("[good]✓ saved %d lines to %s[-]", len(lines), tview.Escape(cutMiddle(path, savedPathWidth))))
		return true
	}

	onEnter(input, submit)
	addButton(form, "Cancel", n.CloseModal)
	addButton(form, "Save", func() { submit() })

	form.SetFocus(0) // the file name
	showDialog(n, "Save logs", text, nil, confirmWidth, form, 1, false)
}

// expandHome turns a leading ~ into the home directory.
func expandHome(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") && !strings.HasPrefix(path, `~\`) {
		return path, nil
	}
	home, err := homeDir()
	if err != nil {
		return "", fmt.Errorf("no home directory for ~: %v", err)
	}
	return filepath.Join(home, path[1:]), nil
}
