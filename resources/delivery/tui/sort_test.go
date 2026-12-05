package tui

import (
	"strings"
	"testing"

	"github.com/Anondo/k8ui/domain"
)

func TestKindOf(t *testing.T) {

	for _, tc := range []struct {
		values []string
		want   columnKind
	}{
		{[]string{"0", "3 (5m ago)", "12"}, countColumn},
		{[]string{"1/1", "0/2", "<none>"}, fractionColumn},
		{[]string{"11d", "5h3m", "2y34d", "45s"}, ageColumn},
		{[]string{"250m", "1", "1.5"}, amountColumn},
		{[]string{"128Mi", "1Gi", "512Ki"}, amountColumn},
		{[]string{"Running", "Pending"}, textColumn},
		{[]string{"10.0.1.3", "10.0.1.12"}, textColumn},
		{[]string{"<none>", ""}, textColumn}, // nothing to judge by
		{nil, textColumn},
	} {
		if got := kindOf(tc.values); got != tc.want {
			t.Errorf("kindOf(%q) = %v, want %v", tc.values, got, tc.want)
		}
	}
}

func TestParseAs(t *testing.T) {

	for _, tc := range []struct {
		kind columnKind
		v    string
		want float64
		ok   bool
	}{
		{countColumn, "3 (5m ago)", 3, true},
		{countColumn, "3x", 0, false},
		{fractionColumn, "1/2", 0.5, true},
		{fractionColumn, "0/0", 1, true}, // nothing wanted is fully ready
		{fractionColumn, "1", 0, false},
		{ageColumn, "1d2h", 86400 + 7200, true},
		{ageColumn, "2y", 2 * 365 * 86400, true},
		{ageColumn, "5", 0, false},
		{amountColumn, "250m", 0.25, true},
		{amountColumn, "2Ki", 2048, true},
		{amountColumn, "1.5G", 1.5e9, true},
		{amountColumn, "abc", 0, false},
		{textColumn, "anything", 0, false},
	} {
		got, ok := parseAs(tc.kind, tc.v)
		if ok != tc.ok || got != tc.want {
			t.Errorf("parseAs(%v, %q) = %v, %v; want %v, %v", tc.kind, tc.v, got, ok, tc.want, tc.ok)
		}
	}
}

func TestNaturalCompare(t *testing.T) {

	for _, tc := range []struct {
		a, b string
		want int // sign
	}{
		{"pod-2", "pod-10", -1},
		{"pod-10", "pod-2", 1},
		{"Api", "api", 0},
		{"api", "web", -1},
		{"web", "web-0", -1},
		{"10.0.1.3", "10.0.1.12", -1},
		{"a01", "a1", -1}, // same number, different text: still a stable order
		{"a", "1", 1},
	} {
		got := naturalCompare(tc.a, tc.b)
		if (got < 0) != (tc.want < 0) || (got > 0) != (tc.want > 0) {
			t.Errorf("naturalCompare(%q, %q) = %d, want sign %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func rowsOf(cells ...[]string) []domain.Row {
	rows := make([]domain.Row, len(cells))
	for i, c := range cells {
		rows[i] = domain.Row{Namespace: "web", Name: c[0], Cells: c}
	}
	return rows
}

func names(rows []domain.Row) string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Name
	}
	return strings.Join(out, ",")
}

func TestSortRows(t *testing.T) {

	all := rowsOf(
		[]string{"pod-10", "1/1", "0", "2d"},
		[]string{"pod-2", "0/1", "5 (1m ago)", "5h"},
		[]string{"pod-1", "<none>", "0", "45s"},
		[]string{"pod-3", "1/1", "5", "2d"},
	)

	for _, tc := range []struct {
		name string
		sort tableSort
		want string
	}{
		{"server order", serverOrder, "pod-10,pod-2,pod-1,pod-3"},
		{"names, naturally", tableSort{col: 0}, "pod-1,pod-2,pod-3,pod-10"},
		{"names reversed", tableSort{col: 0, desc: true}, "pod-10,pod-3,pod-2,pod-1"},
		{"not ready first; placeholder last; ties by name", tableSort{col: 1}, "pod-2,pod-3,pod-10,pod-1"},
		{"ready first; placeholder still last", tableSort{col: 1, desc: true}, "pod-3,pod-10,pod-2,pod-1"},
		{"most restarts first; ties by name", tableSort{col: 2, desc: true}, "pod-2,pod-3,pod-1,pod-10"},
		{"newest first", tableSort{col: 3}, "pod-1,pod-2,pod-3,pod-10"},
		{"column past the row's cells: by name", tableSort{col: 9}, "pod-1,pod-2,pod-3,pod-10"},
	} {
		rows := append([]domain.Row(nil), all...)
		sortRows(rows, all, tc.sort, false)
		if got := names(rows); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestSortRowsJudgesKindFromAllRows(t *testing.T) {

	// The full column isn't all ages ("1"), so it compares as text: 2m before 90s. Judged from the
	// filtered rows alone it would compare as ages (90s before 2m), so a filter would reorder the list.
	all := rowsOf([]string{"a", "90s"}, []string{"b", "2m"}, []string{"c", "1"})
	shown := []domain.Row{all[0], all[1]}

	sortRows(shown, all, tableSort{col: 1}, false)
	if got := names(shown); got != "b,a" {
		t.Errorf("got %s, want b,a (compared as the full column is)", got)
	}
}
