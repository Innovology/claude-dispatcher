package dispatch

import (
	"os"
	"testing"
)

// No test reads the human's own config for where dev shells are kept, or sweeps
// the human's own folder of them: a resume of a record that names no profile
// asks gcRoots, a launch also sweeps stateRoots, and a test that wants either
// says where.
func TestMain(m *testing.M) {
	gcRoots = func() string { return "" }
	stateRoots = func() string { return "" }
	os.Exit(m.Run())
}
