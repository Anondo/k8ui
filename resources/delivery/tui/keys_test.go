package tui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// colourTag matches tview colour tags like [warn] and [-].
var colourTag = regexp.MustCompile(`\[[a-z:-]*\]`)

// styleTag matches the tags k8ui styles text with: theme roles, [-] and attributes like [::b].
var styleTag = regexp.MustCompile(`\[(accent|good|warn|bad|muted|info|-|-?::[a-zA-Z-]*)\]`)

// keysBoxLines is how many lines the Keys box shows (the header row is 11 high, less the border).
const keysBoxLines = 9

// Keys boxes taller than the box lose their last lines (the "? All keys" hint).
func TestKeysBoxesFit(t *testing.T) {

	for name, keys := range map[string]string{
		"main": mainKeys(true), "main read-only": mainKeys(false), "namespace": namespaceKeys(true), "namespace read-only": namespaceKeys(false),
		"pod list": podListKeys(true), "pod list read-only": podListKeys(false),
		"logs": logsKeys, "data": dataKeys, "yaml": yamlKeys(true), "yaml read-only": yamlKeys(false), "forwards": forwardsKeys,
		"kind pods": kindKeys(true, domain.KindPod), "kind deployments": kindKeys(true, domain.NamespacedKinds[1]),
		"kind secrets": kindKeys(true, domain.KindSecret), "kind services": kindKeys(true, domain.KindService), "kind other": kindKeys(false, domain.Kind{}),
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
		"logs": logsHelp, "workload logs": workloadLogsHelp, "data": dataHelp, "yaml": yamlHelp(true), "forwards": forwardsHelp,
		"kind pods": kindHelp(true, domain.KindPod), "kind deployments": kindHelp(true, domain.NamespacedKinds[1]),
		"kind secrets": kindHelp(true, domain.KindSecret), "kind configmaps": kindHelp(true, domain.KindConfigMap),
		"kind services": kindHelp(true, domain.KindService), "kind other": kindHelp(false, domain.Kind{}),
	} {
		for _, line := range strings.Split(help, "\n") {
			// Bracketed text that isn't a style tag must be escaped ([x[]), or tview swallows it as a colour.
			plain := []rune(strings.ReplaceAll(styleTag.ReplaceAllString(line, ""), "[]", "]"))
			if n := tview.TaggedStringWidth(line); n != len(plain) {
				t.Errorf("%s help line shows %d of its %d columns: %q", name, n, len(plain), line)
			}
			if len(plain) > nav.HelpWidth {
				t.Errorf("%s help line is %d columns, over %d: %q", name, len(plain), nav.HelpWidth, line)
			}
		}
	}
}

func TestKeysBoxesFitAt80x24(t *testing.T) {

	// At 80x24 the Keys box has 9 rows and may take half of the 78 inner columns, borders included.
	const rows, columns = 9, 78/2 - 2

	for _, actions := range []bool{true, false} {
		all := map[string]string{
			"main": mainKeys(actions), "namespace": namespaceKeys(actions), "pod list": podListKeys(actions),
			"logs": logsKeys, "values": dataKeys, "yaml": yamlKeys(actions), "forwards": forwardsKeys,
			"kind pods": kindKeys(actions, domain.KindPod), "kind deployments": kindKeys(actions, domain.NamespacedKinds[1]),
			"kind other": kindKeys(actions, domain.Kind{}),
		}
		for name, text := range all {
			lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
			if len(lines) > rows {
				t.Errorf("%s keys (actions %v): %d lines, only %d fit", name, actions, len(lines), rows)
			}
			for _, l := range lines {
				if w := tview.TaggedStringWidth(l); w > columns {
					t.Errorf("%s keys (actions %v): %q is %d columns, only %d fit", name, actions, l, w, columns)
				}
			}
		}
	}
}
