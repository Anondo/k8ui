package tui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/Anondo/k8ui/internal/ui/nav"
)

// colourTag matches tview colour tags like [yellow] and [-].
var colourTag = regexp.MustCompile(`\[[a-z:-]*\]`)

// Help lines longer than the ? popup wrap onto a ragged, unindented line.
func TestHelpTextsFitThePopup(t *testing.T) {

	for name, help := range map[string]string{
		"main": mainHelp, "namespace": namespaceHelp, "pod list": podListHelp, "node": nodeHelp,
		"logs": logsHelp, "data": dataHelp, "yaml": yamlHelp, "forwards": forwardsHelp,
	} {
		for _, line := range strings.Split(colourTag.ReplaceAllString(help, ""), "\n") {
			if n := len([]rune(line)); n > nav.HelpWidth {
				t.Errorf("%s help line is %d columns, over %d: %q", name, n, nav.HelpWidth, line)
			}
		}
	}
}
