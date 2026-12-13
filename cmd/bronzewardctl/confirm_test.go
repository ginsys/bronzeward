package main

import (
	"io"
	"testing"
)

// TestConfirmYesTakesOnlyYAndYes: only y or yes, in either case, answers a question. A long s folds to s
// under Unicode case folding and is neither.
func TestConfirmYesTakesOnlyYAndYes(t *testing.T) {
	for typed, sends := range map[string]bool{"y\n": true, "Y\n": true, "yes\n": true, "YES\n": true, "yeſ\n": false, "ye\n": false, "n\n": false} {
		setStdin(t, typed)
		if err := (&env{err: io.Discard}).confirmYes("Send it?"); (err == nil) != sends {
			t.Errorf("%q: %v", typed, err)
		}
	}
}
