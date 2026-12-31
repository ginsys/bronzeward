package main

import (
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// The list's words for a machine are the console's (ginsys/bronzeward#1832).
func TestMachineListStateWords(t *testing.T) {
	old, now := "rel_1", "rel_2"
	at := func(release, source string) *apitypes.Applied {
		return &apitypes.Applied{Release: release, Source: source}
	}
	drift := &apitypes.OpenDriftBody{}
	read := &apitypes.ObservedBody{}
	for _, tc := range []struct {
		name            string
		m               apitypes.MachineBody
		state, observed string
	}{
		{"adopted", apitypes.MachineBody{Desired: &old, Applied: at(old, "adoption"), PendingConvergence: true}, "adopted", "none"},
		{"adopted, in form only", apitypes.MachineBody{Desired: &old, Applied: at(old, "adoption"), PendingConvergence: true, FormOnly: true}, "adopted (differs in form only)", "none"},
		{"a later release over an adoption", apitypes.MachineBody{Desired: &now, Applied: at(old, "adoption"), PendingConvergence: true}, "release not applied yet", "none"},
		{"changed and adopted", apitypes.MachineBody{Desired: &old, Applied: at(old, "adoption"), PendingConvergence: true, OpenDrift: drift, Observed: read}, "changed on the machine", "differs from applied"},
		{"changed and frozen", apitypes.MachineBody{Desired: &now, Applied: at(old, "operation"), PendingConvergence: true, OpenDrift: drift, Frozen: true}, "changed on the machine, frozen", "none"},
		{"a read, nothing applied", apitypes.MachineBody{Desired: &old, Observed: read}, "-", "differs from desired"},
		{"a read, nothing to compare with", apitypes.MachineBody{Observed: read}, "-", "-"},
	} {
		tc.m.ScopeState = "normal"
		if got := stateCell(tc.m); got != tc.state {
			t.Errorf("%s: state %q, want %q", tc.name, got, tc.state)
		}
		if got, _, _ := strings.Cut(observedCell(tc.m), ", "); got != tc.observed {
			t.Errorf("%s: observed %q, want %q", tc.name, got, tc.observed)
		}
	}
}
