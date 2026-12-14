package dispatch

import (
	"os"
	"testing"
)

// No test reads the human's own config for where dev shells are kept: a resume
// of a record that names no profile asks gcRoots, and a test that wants one
// kept says where.
func TestMain(m *testing.M) {
	gcRoots = func() string { return "" }
	os.Exit(m.Run())
}
