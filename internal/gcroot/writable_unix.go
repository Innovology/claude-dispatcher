//go:build unix

package gcroot

import "golang.org/x/sys/unix"

// writable reports whether nix, running as this user, could write a profile
// into dir.
func writable(dir string) bool { return unix.Access(dir, unix.W_OK) == nil }
