package cockpit

// dx_names_test.go covers how wide the dx form's repo list draws a product
// name: whole wherever the row has room for it and the repo name, and clipped
// at the old 14 only on a pane too narrow for both.

import (
	"strings"
	"testing"

	"claude-dispatcher/internal/config"
)

// dxNamesModel is the dx form over a portfolio with one product name longer
// than the 14 columns the list used to give every product.
func dxNamesModel(t *testing.T, byProduct map[string][]repoRef) model {
	t.Helper()
	saved := captureVars()
	t.Cleanup(func() { restoreVars(saved) })
	reposByProduct = byProduct
	m := newModel()
	m.cfg = &config.Config{}
	return m.dxOpen("")
}

func dxLongProduct() map[string][]repoRef {
	return map[string][]repoRef{
		"equestrian passport": {
			{name: "passport-api", out: 1, last: "1d"},
			{name: "passport-web", last: "2d"},
		},
		"shop": {{name: "shop-api", last: "3d"}},
	}
}

// dxColumnOf is the display column s starts at in ln — not its byte offset,
// which the cursor's "▸" would put two columns out.
func dxColumnOf(ln, s string) int {
	i := strings.Index(ln, s)
	if i < 0 {
		return -1
	}
	return dispWidth(ln[:i])
}

// dxLineWith is the rendered list line naming repo, uncoloured.
func dxLineWith(t *testing.T, lines []string, repo string) string {
	t.Helper()
	for _, ln := range lines {
		if p := plain(ln); strings.Contains(p, repo) {
			return p
		}
	}
	t.Fatalf("no list line names %q in:\n%s", repo, strings.Join(lines, "\n"))
	return ""
}

// The reported case: a wide pane, and the product cut to "equestrian pas…"
// with most of the row standing empty beside it.
func TestDXProductNameIsWholeWhereThereIsRoom(t *testing.T) {
	m := dxNamesModel(t, dxLongProduct())
	for _, inner := range []int{100, 120, 200} {
		ln := dxLineWith(t, m.dxRepoLines(inner, 10), "passport-api")
		if !strings.Contains(ln, "equestrian passport") || strings.Contains(ln, "…") {
			t.Errorf("inner=%d: product clipped with room to spare:\n%q", inner, ln)
		}
	}
}

// A list of short product names is laid out exactly as it was: the product
// cell is the design's 14, so the repo names start in the same column.
func TestDXShortProductNamesKeepTheDesignCell(t *testing.T) {
	m := dxNamesModel(t, map[string][]repoRef{
		"shop": {{name: "shop-api", last: "3d"}},
		"ops":  {{name: "ops-infra", last: "5d"}},
	})
	ln := dxLineWith(t, m.dxRepoLines(120, 10), "shop-api")
	want := pad + dxIndent + 2 + dxGapW + dxProductMin + dxGapW
	if got := dxColumnOf(ln, "shop-api"); got != want {
		t.Errorf("repo name at column %d, want the old %d:\n%q", got, want, ln)
	}
}

// On a pane too narrow for both names the repo name is the one kept whole —
// it is the thing being picked — and the product gives way, never below the
// old 14.
func TestDXProductGivesWayToTheRepoName(t *testing.T) {
	// A 47-column row: the mark, the count and the gaps leave 30 for the two
	// names, 12 of them the repo's, so the product gets 18 of its 19.
	rows := []dxRepoRow{
		{repo: "passport-api", product: "equestrian passport"},
		{repo: "shop-api", product: "shop"},
	}
	if w := dxProductWidth(47, rows); w != 18 {
		t.Errorf("product cell %d on a 47-column row, want the 18 the repo name leaves", w)
	}

	// Drawn: the repo name whole, the product clipped, and never past the
	// old 14. Asserted as that rather than as one clipped string, because how
	// much the product gets depends on everything else the name cell draws.
	m := dxNamesModel(t, dxLongProduct())
	ln := dxLineWith(t, m.dxRepoLines(60, 10), "passport-api")
	if strings.Contains(ln, "equestrian passport") || !strings.Contains(ln, "equestrian pa") {
		t.Errorf("product not clipped to the room the repo name leaves:\n%q", ln)
	}

	// A repo name long enough to leave the product less than the old 14, and
	// the product is back at the floor it always had rather than under it.
	long := []dxRepoRow{
		{repo: "passport-api-gateway", product: "equestrian passport"},
		{repo: "shop-api", product: "shop"},
	}
	if w := dxProductWidth(dxShowProductW, long); w != dxProductMin {
		t.Errorf("product cell %d on the narrowest row that shows it, want %d", w, dxProductMin)
	}
}

// Typing a filter must not shift the columns under the human: the widths are
// taken across every candidate, not the rows the filter leaves.
func TestDXNameColumnsStandStillWhileFiltering(t *testing.T) {
	m := dxNamesModel(t, dxLongProduct())
	before := dxColumnOf(dxLineWith(t, m.dxRepoLines(120, 10), "shop-api"), "shop-api")
	m.dxFilter = "shop"
	after := dxColumnOf(dxLineWith(t, m.dxRepoLines(120, 10), "shop-api"), "shop-api")
	if before != after {
		t.Errorf("filtering moved the repo name from column %d to %d", before, after)
	}
}

// Every row stays exactly as wide as the pane, whatever the product is given:
// a cell that grew past the row would push the count and the age off the edge.
func TestDXRepoRowsStayPaneWide(t *testing.T) {
	m := dxNamesModel(t, dxLongProduct())
	for inner := 20; inner <= 200; inner++ {
		for _, ln := range m.dxRepoLines(inner, 10) {
			if got := dispWidth(plain(ln)); got != pad+inner {
				t.Fatalf("inner=%d: row %d wide, want %d:\n%q", inner, got, pad+inner, plain(ln))
			}
		}
	}
}
