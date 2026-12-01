package tui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/Anondo/k8ui/internal/ui/nav"
)

// colourTag matches tview colour tags like [yellow] and [-].
var colourTag = regexp.MustCompile(`\[[a-z:-]*\]`)

// keysBoxLines is how many lines the Keys box shows (the header row is 11 high, less the border).
const keysBoxLines = 9

// Keys boxes taller than the box lose their last lines (the "? All keys" hint).
func TestKeysBoxesFit(t *testing.T) {

	for name, keys := range map[string]string{
		"main": mainKeys(true), "main read-only": mainKeys(false), "namespace": namespaceKeys(true), "namespace read-only": namespaceKeys(false),
		"pod list": podListKeys(true), "pod list read-only": podListKeys(false),
		"logs": logsKeys, "data": dataKeys, "yaml": yamlKeys(true), "yaml read-only": yamlKeys(false), "forwards": forwardsKeys,
	} {
		if n := strings.Count(strings.TrimRight(keys, "\n"), "\n") + 1; n > keysBoxLines {
			t.Errorf("%s Keys box has %d lines, over %d", name, n, keysBoxLines)
		}
	}
}

// Help lines longer than the ? popup wrap onto a ragged, unindented line.
func TestHelpTextsFitThePopup(t *testing.T) {

	for name, help := range map[string]string{
		"main": mainHelp(true), "namespace": namespaceHelp(true), "pod list": podListHelp(true), "node": nodeHelp(true),
		"logs": logsHelp, "data": dataHelp, "yaml": yamlHelp(true), "forwards": forwardsHelp,
	} {
		for _, line := range strings.Split(colourTag.ReplaceAllString(help, ""), "\n") {
			if n := len([]rune(line)); n > nav.HelpWidth {
				t.Errorf("%s help line is %d columns, over %d: %q", name, n, nav.HelpWidth, line)
			}
		}
	}
}
