package cockpit

// df_names_test.go covers how wide the + overlay draws a repo name: the
// designed 34 where everything fits, wider for a long name, and narrower — never
// under the names' own width — where the product would otherwise be clipped.

import (
	"strings"
	"testing"

	"claude-dispatcher/internal/repos"
)

// dfNamesModel is the + overlay open on its repo step over repos rs.
func dfNamesModel(rs []repos.Repo) model {
	m := newModel()
	df := newDispatchForm(nil)
	df.repos = rs
	m.dispatchForm = df
	return m
}

func dfLongProduct() []repos.Repo {
	return []repos.Repo{
		{Name: "passport-api", Product: "equestrian passport"},
		{Name: "shop-api", Product: "shop"},
		{Name: "blog"},
	}
}

// The overlay's twin of the reported case: on a narrow terminal its 34-column
// name cell stood two-thirds blank while the product beside it was clipped.
func TestDFProductNameTakesTheNameCellsSlack(t *testing.T) {
	m := dfNamesModel(dfLongProduct())
	out := plain(m.viewDispatchForm(50, 20))
	if !strings.Contains(out, "equestrian passport") {
		t.Errorf("product clipped beside a half-empty name cell:\n%s", out)
	}
	if !strings.Contains(out, "passport-api") {
		t.Errorf("the name cell gave back more than its slack:\n%s", out)
	}
}

// A wide terminal keeps the designed 34, and a repo name longer than that is
// whole wherever the row can hold it beside its product.
func TestDFNameCellKeepsItsDesignAndGrowsForALongName(t *testing.T) {
	if w := dfNameWidth(120, dfLongProduct()); w != dfNameMin {
		t.Errorf("short names on a wide row: name cell %d, want the designed %d", w, dfNameMin)
	}
	long := append(dfLongProduct(), repos.Repo{Name: "equestrian-passport-identity-gateway", Product: "equestrian passport"})
	m := dfNamesModel(long)
	out := plain(m.viewDispatchForm(120, 20))
	if !strings.Contains(out, "equestrian-passport-identity-gateway") {
		t.Errorf("a 36-character repo name clipped on a 120-column row:\n%s", out)
	}
	// Too narrow for both: the name keeps its old 34 rather than less.
	if w := dfNameWidth(50, long); w != dfNameMin {
		t.Errorf("long name on a narrow row: name cell %d, want the floor %d", w, dfNameMin)
	}
}

// Filtering must not shift the product column under the human.
func TestDFNameCellStandsStillWhileFiltering(t *testing.T) {
	m := dfNamesModel(dfLongProduct())
	at := func(out string) int {
		for _, ln := range strings.Split(plain(out), "\n") {
			if strings.Contains(ln, "shop-api") {
				return dxColumnOf(ln, "shop")
			}
		}
		return -1
	}
	before := at(m.viewDispatchForm(50, 20))
	m.dispatchForm.filter.SetValue("shop")
	if after := at(m.viewDispatchForm(50, 20)); before != after || before < 0 {
		t.Errorf("filtering moved the product from column %d to %d", before, after)
	}
}
