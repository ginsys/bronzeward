package main

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/dbtest"
)

var (
	tokenLine = regexp.MustCompile(`^bwt_tok_[a-z2-7]{26}\.[A-Za-z0-9_-]{43}\n$`)
	identity  = regexp.MustCompile(`idn_[a-z2-7]{26}`)
)

func TestTokenCommand(t *testing.T) {
	_, dsn := dbtest.New(t)
	cfg := configFile(t, dsn)
	if err := runMigrate([]string{"-config", cfg}, io.Discard); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if err := runToken([]string{"issue", "-config", cfg, "-name", "ci", "-roles", "author,publisher",
		"-responsible", "h-all", "-operator", "h-operator"}, &out, &errb); err != nil {
		t.Fatalf("issue: %v; %s", err, errb.String())
	}
	if !tokenLine.MatchString(out.String()) {
		t.Fatalf("issue printed %q on stdout; want exactly the token line", out.String())
	}
	first := strings.TrimSpace(out.String())
	idn := identity.FindString(errb.String())
	if idn == "" {
		t.Fatalf("issue named no identity: %q", errb.String())
	}
	out.Reset()
	if err := runToken([]string{"list", "-config", cfg}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	_, secret, _ := strings.Cut(first, ".")
	if l := out.String(); !strings.Contains(l, idn) || !strings.Contains(l, "h-all") || !strings.Contains(l, "author,publisher") || strings.Contains(l, secret) {
		t.Fatalf("list: %q", l)
	}
	out.Reset()
	if err := runToken([]string{"rotate", "-config", cfg, "-identity", idn, "-operator", "h-operator"}, &out, io.Discard); err != nil || !tokenLine.MatchString(out.String()) || strings.TrimSpace(out.String()) == first {
		t.Fatalf("rotate: %q, %v", out.String(), err)
	}
	errb.Reset()
	if err := runToken([]string{"revoke", "-config", cfg, "-identity", idn, "-operator", "h-operator"}, io.Discard, &errb); err != nil || !strings.Contains(errb.String(), "revoked tok_") {
		t.Fatalf("revoke: %q, %v", errb.String(), err)
	}
	for name, args := range map[string][]string{
		"warden role":      {"issue", "-config", cfg, "-name", "x", "-roles", "warden", "-responsible", "h-all", "-operator", "h-operator"},
		"admin role":       {"issue", "-config", cfg, "-name", "x", "-roles", "admin", "-responsible", "h-all", "-operator", "h-operator"},
		"the old approver": {"issue", "-config", cfg, "-name", "x", "-roles", "approver", "-responsible", "h-all", "-operator", "h-operator"},
		"old recovery":     {"issue", "-config", cfg, "-name", "x", "-roles", "recovery-admin", "-responsible", "h-all", "-operator", "h-operator"},
		"missing operator": {"issue", "-config", cfg, "-name", "x", "-roles", "author", "-responsible", "h-all"},
		"flag of another":  {"revoke", "-config", cfg, "-identity", idn, "-operator", "h-operator", "-name", "x"},
		"unknown command":  {"grant", "-config", cfg},
		"no command":       {},
	} {
		if err := runToken(args, io.Discard, io.Discard); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// §10.3.1: the tool grants permissions beside roles. list shows them (a dash for none), a rotation
// that names none keeps them, `-permissions none` clears them, and a name it does not know, or a
// permission with no role, is refused with nothing issued.
func TestTokenCommandPermissions(t *testing.T) {
	_, dsn := dbtest.New(t)
	cfg := configFile(t, dsn)
	if err := runMigrate([]string{"-config", cfg}, io.Discard); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (stdout, stderr string, err error) {
		var out, errb bytes.Buffer
		err = runToken(args, &out, &errb)
		return out.String(), errb.String(), err
	}
	listed := func(idn string) []string {
		t.Helper()
		out, _, err := run("list", "-config", cfg)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(out), "\n")
		header := strings.Fields(lines[0])
		if len(header) != 8 || header[4] != "ROLES" || header[5] != "PERMISSIONS" {
			t.Fatalf("list header %v", header)
		}
		for _, l := range lines[1:] {
			if f := strings.Fields(l); len(f) == 8 && f[0] == idn && f[7] == "valid" {
				return f
			}
		}
		t.Fatalf("no valid row for %s in %q", idn, out)
		return nil
	}
	_, errb, err := run("issue", "-config", cfg, "-name", "onboarder", "-roles", "author", "-permissions", "inventory,first-key",
		"-responsible", "h-all", "-operator", "h-operator")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	idn := identity.FindString(errb)
	if f := listed(idn); f[4] != "author" || f[5] != "inventory,first-key" {
		t.Fatalf("after issue: roles %q permissions %q", f[4], f[5])
	}
	if _, _, err := run("rotate", "-config", cfg, "-identity", idn, "-operator", "h-operator"); err != nil {
		t.Fatal(err)
	}
	if f := listed(idn); f[5] != "inventory,first-key" {
		t.Fatalf("a rotation that names none lost them: %q", f[5])
	}
	if _, _, err := run("rotate", "-config", cfg, "-identity", idn, "-operator", "h-operator", "-permissions", "key-replacement"); err != nil {
		t.Fatal(err)
	}
	if f := listed(idn); f[4] != "author" || f[5] != "key-replacement" {
		t.Fatalf("after a rotation that replaces them: roles %q permissions %q", f[4], f[5])
	}
	if _, _, err := run("rotate", "-config", cfg, "-identity", idn, "-operator", "h-operator", "-permissions", "none"); err != nil {
		t.Fatal(err)
	}
	if f := listed(idn); f[5] != "-" {
		t.Fatalf("after -permissions none: %q; want a dash", f[5])
	}
	_, errb, err = run("issue", "-config", cfg, "-name", "plain", "-roles", "viewer", "-responsible", "h-all", "-operator", "h-operator")
	if err != nil {
		t.Fatal(err)
	}
	if f := listed(identity.FindString(errb)); f[5] != "-" {
		t.Fatalf("an identity issued with none: %q; want a dash", f[5])
	}
	for name, args := range map[string][]string{
		"unknown permission":     {"issue", "-config", cfg, "-name", "x", "-roles", "author", "-permissions", "root", "-responsible", "h-all", "-operator", "h-operator"},
		"a role as permission":   {"issue", "-config", cfg, "-name", "x", "-roles", "author", "-permissions", "author", "-responsible", "h-all", "-operator", "h-operator"},
		"permission twice":       {"issue", "-config", cfg, "-name", "x", "-roles", "author", "-permissions", "inventory,inventory", "-responsible", "h-all", "-operator", "h-operator"},
		"none beside a name":     {"issue", "-config", cfg, "-name", "x", "-roles", "author", "-permissions", "none,inventory", "-responsible", "h-all", "-operator", "h-operator"},
		"rotate unknown":         {"rotate", "-config", cfg, "-identity", idn, "-operator", "h-operator", "-permissions", "root"},
		"revoke takes no flag":   {"revoke", "-config", cfg, "-identity", idn, "-operator", "h-operator", "-permissions", "inventory"},
		"list takes no flag":     {"list", "-config", cfg, "-permissions", "inventory"},
		"permission with a role": {"issue", "-config", cfg, "-name", "x", "-roles", "", "-permissions", "inventory", "-responsible", "h-all", "-operator", "h-operator"},
	} {
		if _, _, err := run(args...); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if out, _, err := run("list", "-config", cfg); err != nil || strings.Contains(out, " x ") {
		t.Fatalf("a refused command issued an identity: %q, %v", out, err)
	}
}

// A denied identity's current token is refused (§10.4), so list must not call it valid.
func TestTokenStateDenied(t *testing.T) {
	if s := tokenState(auth.Listed{IdentityDenied: true, CurrentEpoch: true}); s != "identity-denied" {
		t.Fatalf("state of a denied identity's current token: %q", s)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

// The token is its only copy: a write that fails after the transaction committed must not look
// like success, and the error must say the token exists so the operator rotates it.
func TestTokenCommandUnprintedTokenFails(t *testing.T) {
	_, dsn := dbtest.New(t)
	cfg := configFile(t, dsn)
	if err := runMigrate([]string{"-config", cfg}, io.Discard); err != nil {
		t.Fatal(err)
	}
	var errb bytes.Buffer
	err := runToken([]string{"issue", "-config", cfg, "-name", "ci", "-roles", "author",
		"-responsible", "h-all", "-operator", "h-operator"}, failingWriter{}, &errb)
	if err == nil || !strings.Contains(err.Error(), "rotate") || !identity.MatchString(err.Error()) {
		t.Fatalf("issue with a failing stdout: %v; want an error naming the identity and rotate", err)
	}
}

func TestTokenCommandRefusesAnUnmigratedDatabase(t *testing.T) {
	_, dsn := dbtest.Empty(t)
	err := runToken([]string{"list", "-config", configFile(t, dsn)}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "run bronzeward migrate") {
		t.Fatalf("token list on an unmigrated database: %v", err)
	}
}
