package cockpit

// whole_names_test.go covers where #89's product-wide rows meet #111's name
// widths: the "all N repos · no branch" label sits in the name cell, so the
// product cell may only grow into width that label does not need either.

import (
	"strings"
	"testing"

	"claude-dispatcher/internal/repos"
)

const wholeTwo = "all 2 repos · no branch"

// The dx form: on a row too narrow for the product and the label both, the
// label is whole and the product gives way, as it does to a repo name.
func TestDXWholeProductLabelIsMeasuredWithTheNames(t *testing.T) {
	m := dxNamesModel(t, dxLongProduct())
	ln := dxLineWith(t, m.dxRepoLines(80, 10), wholeTwo)
	if strings.Contains(ln, "equestrian passport") {
		t.Errorf("product grew over the whole-product label's room:\n%q", ln)
	}
	// Where there is room for everything, both are whole.
	ln = dxLineWith(t, m.dxRepoLines(120, 10), wholeTwo)
	if !strings.Contains(ln, "equestrian passport") {
		t.Errorf("product clipped beside a whole-product row with room to spare:\n%q", ln)
	}
}

// The + overlay: the name cell never gives back so much slack that the label
// targets() offers a product under is clipped.
func TestDFWholeProductLabelKeepsItsCell(t *testing.T) {
	rs := []repos.Repo{
		{Name: "api", Product: "equestrian passport"},
		{Name: "web", Product: "equestrian passport"},
	}
	m := dfNamesModel(rs)
	// 44 columns: the names alone would give the product all but 5 of the
	// cell, and the label would be clipped to make room for it.
	out := plain(m.viewDispatchForm(44, 20))
	if !strings.Contains(out, wholeTwo) {
		t.Errorf("the whole-product label was clipped by a name cell sized for %q:\n%s", "api", out)
	}
	// 60: room for the label and the product both.
	out = plain(m.viewDispatchForm(60, 20))
	if !strings.Contains(out, wholeTwo) || !strings.Contains(out, "equestrian passport") {
		t.Errorf("a name clipped on a row with room for both:\n%s", out)
	}
}
