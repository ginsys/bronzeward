package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/provider"
)

// badDomain is a fragment every Talos library refuses at validation. A configuration only a newer
// library refuses needs that library.
const badDomain = "cluster:\n  network:\n    dnsDomain: not a domain\n"

func (b *buildEnv) checkLibrary() (LibraryCheck, string) {
	b.t.Helper()
	var out strings.Builder
	n, err := CheckLibrary(b.t.Context(), b.db, &Publishers{Meta: b.held, Compiler: b.held}, &out, b.t.Logf)
	if err != nil {
		b.t.Fatalf("CheckLibrary: %v", err)
	}
	b.noSecretIn(out.String())
	if want := fmt.Sprintf("\n%d checked, %d refused, %d not checked\n", n.Checked, n.Refused, n.NotChecked); !strings.HasSuffix(out.String(), want) {
		b.t.Fatalf("the output does not end with %q:\n%s", want, out.String())
	}
	return n, out.String()
}

// lineWith is the one line of text that holds every one of parts.
func lineWith(t *testing.T, text string, parts ...string) string {
	t.Helper()
	var found []string
lines:
	for _, l := range strings.Split(text, "\n") {
		for _, p := range parts {
			if !strings.Contains(l, p) {
				continue lines
			}
		}
		found = append(found, l)
	}
	if len(found) != 1 {
		t.Fatalf("%d lines hold %q, want 1:\n%s", len(found), parts, text)
	}
	return found[0]
}

// A machine is checked as it stands, on its Applied release's import base, and after each open draft;
// with nothing applied only the draft holds a configuration. The check leaves both as they were.
func TestCheckLibraryStates(t *testing.T) {
	b := newBuildEnv(t)
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 1}) {
		t.Fatalf("%+v before a release, want the draft's one:\n%s", n, out)
	}
	lineWith(t, out, "1 machine(s) have no applied configuration")

	u, ref := b.build()
	if ref != nil {
		t.Fatalf("buildRelease refused: %v %v", ref, ref.extra)
	}
	b.unit = u
	b.nextDraft()
	releases := count(t, b.db, `SELECT count(*) FROM release`)
	if n, out = b.checkLibrary(); n != (LibraryCheck{Checked: 2}) {
		t.Fatalf("%+v, want the cluster's and the open draft's:\n%s", n, out)
	}
	if strings.Contains(out, "no applied configuration") || !strings.Contains(out, "\nnot covered: a machine changed outside Bronzeward") {
		t.Fatalf("output:\n%s", out)
	}
	if count(t, b.db, `SELECT count(*) FROM release`) != releases {
		t.Fatal("the check made a release")
	}
}

// Every refused configuration is named with its cluster, state, machine and rule: the check goes on
// where a publication stops at its first refusal. The state without the bad fragment passes.
func TestCheckLibraryNamesEveryRefusal(t *testing.T) {
	b := newBuildEnv(t)
	u, ref := b.build()
	if ref != nil {
		t.Fatalf("buildRelease refused: %v %v", ref, ref.extra)
	}
	b.unit = u
	b.nextDraft()
	b.draft = b.job.draft
	b.fragment("network", "site", badDomain)
	second := b.secondMachine("1.37.1")
	b.importBase(second, generatedConfig(t, "1.37.1")+"---\n"+"apiVersion: v1alpha1\nkind: HostnameConfig\nhostname: not a hostname\n")
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 3, Refused: 2}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "refused: ", b.cluster, "draft "+b.draft, "machine "+b.machine, `"rule":"invalid"`, `"not a domain" is not a valid DNS name`)
	lineWith(t, out, "refused: ", b.cluster, "draft "+b.draft, "machine "+second, `"rule":"rejected"`, "duplicate document v1alpha1/HostnameConfig")
}

// A state the check cannot judge is named as not checked with the cause, never left out and never
// counted as checked: a provider that cannot be reached, and a draft no publication could take.
func TestCheckLibraryNotChecked(t *testing.T) {
	b := newBuildEnv(t)
	b.held.readErr = provider.ErrUnavailable
	n, out := b.checkLibrary()
	if n != (LibraryCheck{NotChecked: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "not checked: ", b.cluster, "draft "+b.draft, "the provider could not be reached", `"reference"`)

	b.held.readErr = nil
	b.entry("fragment", "network", nil) // the assignment still selects it
	if n, out = b.checkLibrary(); n != (LibraryCheck{NotChecked: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	lineWith(t, out, "not checked: ", "draft "+b.draft, "an assignment selects a name with no revision")
}

// A cluster with no imported machine holds nothing to check, with an open draft or without.
func TestCheckLibraryEmptyCluster(t *testing.T) {
	b := newBuildEnv(t)
	mustExec(t, b.db, `DELETE FROM draft_source_entry WHERE draft = $1`, b.draft)
	mustExec(t, b.db, `DELETE FROM draft_entry WHERE draft = $1`, b.draft)
	if n, out := b.checkLibrary(); n != (LibraryCheck{}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
}

// An interrupted check is an error, never a list that looks whole.
func TestCheckLibraryInterrupted(t *testing.T) {
	b := newBuildEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out strings.Builder
	held := b.held
	held.onKV = cancel
	_, err := CheckLibrary(ctx, b.db, &Publishers{Meta: held, Compiler: held}, &out, t.Logf)
	if !errors.Is(err, context.Canceled) || strings.Contains(out.String(), " refused, ") {
		t.Fatalf("%v:\n%s", err, out.String())
	}
}
