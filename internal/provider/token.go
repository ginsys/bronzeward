package provider

import (
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
)

// Token is an OpenBao token. It renders as "[openbao token]" under every fmt verb, and holds the
// value behind a pointer: a struct holding a Token in an unexported field is printed by reflection,
// which no method can intercept, and then shows the pointer, not the string.
type Token struct{ p *string }

const tokenText = "[openbao token]"

func (Token) String() string   { return tokenText }
func (Token) GoString() string { return tokenText }

// Format renders every verb as the placeholder, so %d or %x cannot reach the value by reflection.
func (Token) Format(f fmt.State, _ rune) { io.WriteString(f, tokenText) }

func (t Token) value() string {
	if t.p == nil {
		return ""
	}
	return *t.p
}

// maxTokenFile bounds the read: an OpenBao token is about a hundred bytes.
const maxTokenFile = 64 << 10

// ReadTokenFile reads one token from a file (provider authentication by token file: one token per
// component identity, renewed by FileToken). The file must be a regular file reached without following
// a symlink, with no group or other permission bit, holding one token of printable ASCII and at
// most one trailing newline. Errors name the path and never the content.
func ReadTokenFile(path string) (Token, error) {
	// O_NONBLOCK keeps the open of a FIFO with no writer from waiting for one, so the
	// regular-file check below refuses it; a regular file ignores the flag.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Token{}, fmt.Errorf("provider: token file: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return Token{}, fmt.Errorf("provider: token file: %w", err)
	}
	if fi.Mode().IsRegular() && fi.Mode().Perm()&0o077 != 0 {
		return Token{}, fmt.Errorf("provider: token file %s has mode %o; it must grant nothing to group or others (0600)", path, fi.Mode().Perm())
	}
	return readToken(f, "token file")
}

// readToken reads one token from f, which what names in an error: a regular file of at most
// maxTokenFile bytes holding printable ASCII, one trailing newline removed. Errors name the path
// and never the content.
func readToken(f *os.File, what string) (Token, error) {
	path := f.Name()
	fi, err := f.Stat()
	if err != nil {
		return Token{}, fmt.Errorf("provider: %s: %w", what, err)
	}
	if !fi.Mode().IsRegular() {
		return Token{}, fmt.Errorf("provider: %s %s is not a regular file", what, path)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxTokenFile+1))
	if err != nil {
		return Token{}, fmt.Errorf("provider: %s: %w", what, err)
	}
	if len(b) > maxTokenFile {
		return Token{}, fmt.Errorf("provider: %s %s is larger than %d bytes", what, path, maxTokenFile)
	}
	s := strings.TrimSuffix(string(b), "\n")
	if s == "" {
		return Token{}, fmt.Errorf("provider: %s %s is empty", what, path)
	}
	if !printable(s) {
		return Token{}, fmt.Errorf("provider: %s %s holds a character outside printable ASCII, or more than one line", what, path)
	}
	return Token{p: &s}, nil
}

// printable is true of a non-empty string of printable ASCII without spaces: what a header carries.
func printable(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] > '~' {
			return false
		}
	}
	return s != ""
}
