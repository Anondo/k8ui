// Package clipboard copies text to the system clipboard using the platform's own tool.
package clipboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// copyTimeout bounds a clipboard tool run (a var so tests can relax it on loaded machines).
var copyTimeout = 3 * time.Second

// Copy writes data to the system clipboard; the data is passed on stdin, never as an argument.
func Copy(data []byte) error {

	for _, cmd := range candidates() {

		if _, err := exec.LookPath(cmd[0]); err != nil {
			continue
		}

		ctx, cancel := context.WithTimeout(context.Background(), copyTimeout)
		c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
		c.Stdin = bytes.NewReader(data)
		err := c.Run()
		cancel()

		if err != nil {
			return fmt.Errorf("%s failed: %v", cmd[0], err)
		}
		return nil
	}

	return errors.New("no clipboard tool found (pbcopy, wl-copy, xclip, xsel or clip.exe)")
}

// candidates lists clipboard commands to try for this platform, in order.
func candidates() [][]string {

	switch runtime.GOOS {
	case "darwin":
		return [][]string{{"pbcopy"}}
	case "windows":
		return [][]string{{"clip.exe"}}
	}

	var cmds [][]string
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		cmds = append(cmds, []string{"wl-copy"})
	}
	cmds = append(cmds,
		[]string{"xclip", "-selection", "clipboard"},
		[]string{"xsel", "--clipboard", "--input"},
		[]string{"clip.exe"}, // WSL
	)
	return cmds
}
