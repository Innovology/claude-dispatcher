//go:build !unix

package gcroot

// writable is never asked off Unix: a path that is not slash-separated is
// never encoded, so there is no profile to write (encode).
func writable(string) bool { return true }
