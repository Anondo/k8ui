package tui

import (
	"strings"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// frameTitle returns the navigator's frame title.
func frameTitle(n *nav.Navigator) string {
	return n.Root().(interface{ GetTitle() string }).GetTitle()
}

func TestOnForwardEvent(t *testing.T) {

	active := domain.Forward{
		ID:             1,
		ForwardRequest: domain.ForwardRequest{Name: "web-0", LocalPort: 8080, RemotePort: 80},
		Status:         domain.ForwardActive,
	}
	starting := domain.Forward{ID: 2, Status: domain.ForwardStarting}
	failed := domain.Forward{
		ID:             3,
		ForwardRequest: domain.ForwardRequest{Service: true, Name: "api", LocalPort: 9000, RemotePort: 80},
		Status:         domain.ForwardFailed,
		Err:            "service api has no ready pods",
	}

	tests := []struct {
		name      string
		list      []domain.Forward
		event     domain.Forward
		wantBadge string
		wantNote  string
	}{
		{"became active", []domain.Forward{active}, active, "⇄ 1 forward[", "✓ forwarding localhost:8080 → pod/web-0:80"},
		{"two running", []domain.Forward{active, starting}, starting, "⇄ 2 forwards", ""},
		{"failed", []domain.Forward{failed}, failed, "", "⚠ port-forward localhost:9000 failed: service api has no ready pods"},
		{"removed", nil, domain.Forward{ForwardRequest: active.ForwardRequest, Removed: true}, "", "stopped localhost:8080 → pod/web-0:80"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			n := nav.New(tview.NewApplication(), tview.NewBox(), 0)
			t.Cleanup(n.Close)
			n.Push(&nav.Screen{Name: "main", View: tview.NewBox()})

			OnForwardEvent(n, Deps{Forwards: &fakeForwards{list: tt.list}}, tt.event)
			title := frameTitle(n)

			if tt.wantBadge != "" && !strings.Contains(title, tt.wantBadge) {
				t.Errorf("title = %q, want badge %q", title, tt.wantBadge)
			}
			if tt.wantBadge == "" && strings.Contains(title, "⇄ ") && !strings.Contains(title, "stopped") {
				t.Errorf("title = %q, want no badge with nothing running", title)
			}
			if tt.wantNote != "" && !strings.Contains(title, tt.wantNote) {
				t.Errorf("title = %q, want notice %q", title, tt.wantNote)
			}
		})
	}
}
