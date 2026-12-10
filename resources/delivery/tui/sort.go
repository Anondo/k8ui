package tui

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Anondo/k8ui/domain"
)

// tableSort is a table's sort order: a column index (-1 keeps the server's order) and its direction.
type tableSort struct {
	col  int
	desc bool
}

// serverOrder keeps rows as the API server listed them (by name).
var serverOrder = tableSort{col: -1}

// columnKind is how a column's values compare.
type columnKind int

const (
	textColumn     columnKind = iota // natural order: pod-2 before pod-10
	countColumn                      // "3", or RESTARTS like "3 (5m ago)"
	fractionColumn                   // READY like "1/2", by ratio
	ageColumn                        // AGE like "5h3m" or "2y34d", by duration
	amountColumn                     // quantities like "250m", "128Mi" or "1.5"
)

var (
	countRe    = regexp.MustCompile(`^(\d+)( \(.*\))?$`)
	fractionRe = regexp.MustCompile(`^(\d+)/(\d+)$`)
	ageRe      = regexp.MustCompile(`^(\d+[smhdy])+$`)
	ageUnitRe  = regexp.MustCompile(`(\d+)([smhdy])`)
	amountRe   = regexp.MustCompile(`^(\d+(?:\.\d+)?)(m|k|Ki|Mi|Gi|Ti|Pi|Ei|M|G|T|P|E)?( \d+%)?$`)
	digitsRe   = regexp.MustCompile(`\d+|\D+`)
)

var (
	ageUnits    = map[string]float64{"s": 1, "m": 60, "h": 3600, "d": 86400, "y": 365 * 86400}
	amountUnits = map[string]float64{
		"": 1, "m": 1e-3,
		"k": 1e3, "M": 1e6, "G": 1e9, "T": 1e12, "P": 1e15, "E": 1e18,
		"Ki": 1 << 10, "Mi": 1 << 20, "Gi": 1 << 30, "Ti": 1 << 40, "Pi": 1 << 50, "Ei": 1 << 60,
	}
)

// defaultDescending lists the columns whose first sort is largest-first, because the top is what matters:
// the pods restarting the most. Everything else starts ascending, so AGE shows the newest first and READY
// puts not-ready (0/1) above ready.
var defaultDescending = map[string]bool{"RESTARTS": true, metricCPU: true, metricMem: true}

// placeholder reports values with nothing to compare, like "" or "<none>"; they always sort last.
func placeholder(v string) bool {
	return v == "" || v == noMetric || strings.HasPrefix(v, "<")
}

// kindOf picks the most specific kind that every non-placeholder value parses as (text if none).
func kindOf(values []string) columnKind {

	for _, k := range []columnKind{countColumn, fractionColumn, ageColumn, amountColumn} {
		seen := false
		all := true
		for _, v := range values {
			if placeholder(v) {
				continue
			}
			seen = true
			if _, ok := parseAs(k, v); !ok {
				all = false
				break
			}
		}
		if seen && all {
			return k
		}
	}

	return textColumn
}

// parseAs reads v as a number of kind k.
func parseAs(k columnKind, v string) (float64, bool) {

	switch k {
	case countColumn:
		if m := countRe.FindStringSubmatch(v); m != nil {
			n, _ := strconv.ParseFloat(m[1], 64)
			return n, true
		}
	case fractionColumn:
		if m := fractionRe.FindStringSubmatch(v); m != nil {
			a, _ := strconv.ParseFloat(m[1], 64)
			b, _ := strconv.ParseFloat(m[2], 64)
			if b == 0 {
				return 1, true // nothing wanted counts as fully ready
			}
			return a / b, true
		}
	case ageColumn:
		if ageRe.MatchString(v) {
			total := 0.0
			for _, m := range ageUnitRe.FindAllStringSubmatch(v, -1) {
				n, _ := strconv.ParseFloat(m[1], 64)
				total += n * ageUnits[m[2]]
			}
			return total, true
		}
	case amountColumn:
		if m := amountRe.FindStringSubmatch(v); m != nil {
			n, _ := strconv.ParseFloat(m[1], 64)
			return n * amountUnits[m[2]], true
		}
	}

	return 0, false
}

// compareValues orders a and b (neither a placeholder) as kind k: negative, zero or positive.
func compareValues(k columnKind, a, b string) int {

	if k != textColumn {
		x, _ := parseAs(k, a)
		y, _ := parseAs(k, b)
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	}

	return naturalCompare(a, b)
}

// naturalCompare orders strings ignoring case, with digit runs compared as numbers (pod-2 before pod-10).
func naturalCompare(a, b string) int {

	as := digitsRe.FindAllString(strings.ToLower(a), -1)
	bs := digitsRe.FindAllString(strings.ToLower(b), -1)

	for i := 0; i < len(as) && i < len(bs); i++ {
		x, y := as[i], bs[i]
		if x == y {
			continue
		}
		xn, xerr := strconv.ParseUint(x, 10, 64)
		yn, yerr := strconv.ParseUint(y, 10, 64)
		if xerr == nil && yerr == nil && xn != yn {
			if xn < yn {
				return -1
			}
			return 1
		}
		return strings.Compare(x, y)
	}

	return len(as) - len(bs)
}

// cell returns a row's value in column col, "" if it has none.
func cell(r domain.Row, col int) string {
	if col < 0 || col >= len(r.Cells) {
		return ""
	}
	return r.Cells[col]
}

// sortRows sorts rows in place by s. The column's kind is judged from all, so it doesn't change with a
// filter. Placeholders go last in either direction; ties are broken by name, so the order is stable
// across refreshes. at, if set, gives the times rows are ordered by (the AGE or LAST SEEN column).
func sortRows(rows, all []domain.Row, s tableSort, at func(domain.Row) time.Time) {

	if s.col < 0 {
		return
	}

	values := make([]string, len(all))
	for i, r := range all {
		values[i] = cell(r, s.col)
	}
	kind := kindOf(values)

	sort.SliceStable(rows, func(i, j int) bool {

		if at != nil {
			if ti, tj := at(rows[i]), at(rows[j]); !ti.IsZero() && !tj.IsZero() && !ti.Equal(tj) {
				return ti.After(tj) != s.desc // ascending AGE: the newest first
			}
		}

		a, b := cell(rows[i], s.col), cell(rows[j], s.col)

		if pa, pb := placeholder(a), placeholder(b); pa != pb {
			return pb
		} else if !pa {
			c := compareValues(kind, a, b)
			if s.desc {
				c = -c
			}
			if c != 0 {
				return c < 0
			}
		}

		if c := naturalCompare(rows[i].Name, rows[j].Name); c != 0 {
			return c < 0
		}
		return rows[i].Namespace < rows[j].Namespace
	})
}
