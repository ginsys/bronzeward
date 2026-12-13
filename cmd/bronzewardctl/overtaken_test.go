package main

import (
	"strings"
	"testing"
)

// draft show of an open draft says which entry another publication overtook, by the comparison publication makes:
// the head's counter against the entry's base, and the cluster's adoption counter against an adoption's or a shared
// edit's (ginsys/bronzeward#1355).
func TestDraftShowSaysWhatAnotherPublicationChanged(t *testing.T) {
	head := func(n int) map[string]any { return map[string]any{"headRevision": n} }
	follows := func(n int) map[string]any {
		return map[string]any{"items": []any{map[string]any{"cluster": "cl_1", "revision": frv1, "adoptionRevision": n, "behind": false, "release": nil, "via": nil, "machines": []any{}}}}
	}
	none := map[string]any{"items": []any{}}
	fragment := func(name string, headID any, base any) map[string]any {
		return map[string]any{"kind": "fragment", "name": name, "head": headID, "base": base, "revision": frv2, "number": 2}
	}
	shared := func(name, headID string, base, adoption any) map[string]any {
		e := fragment(name, headID, base)
		e["scope"], e["adoptionBase"] = "library", adoption
		return e
	}
	adoption := func(name, headID string, base any) map[string]any {
		return map[string]any{"kind": "adoption", "of": "fragment", "name": name, "head": headID, "base": base, "revision": frv1}
	}
	entries := []any{
		fragment("moved", "frg_moved", 5),
		fragment("same", "frg_same", 5),
		fragment("fresh", nil, nil),
		fragment("taken", "frg_same", nil),
		fragment("unread", "frg_missing", 5),
		shared("lib-adoption", "frg_adopted", 5, 1),
		shared("lib-unadopted", "frg_unadopted", 5, nil),
		adoption("follows-moved", "frg_adopted", 1),
		adoption("follows-same", "frg_adopted", 2),
		adoption("follows-gone", "frg_unadopted", 4),
	}
	draft := func(state string) map[string]any {
		return map[string]any{"id": "drf_1", "cluster": "cl_1", "title": "t", "state": state, "revision": 2, "entries": entries}
	}
	answers := map[string]any{
		"/drafts/drf_1": draft("open"), "/fragments/frg_moved": head(6), "/fragments/frg_same": head(5),
		"/fragments/frg_adopted": head(5), "/fragments/frg_unadopted": head(5),
		"/fragments/frg_adopted/adoptions": follows(2), "/fragments/frg_unadopted/adoptions": none,
	}
	numberFake(t, answers)
	out := ctl(t, "draft", "show", "drf_1")
	line := func(out, name string) string {
		for _, l := range strings.Split(out, "\n") {
			if f := strings.Fields(l); len(f) > 1 && f[1] == name {
				return l
			}
		}
		t.Fatalf("no line of %s in\n%s", name, out)
		return ""
	}
	const moved, unread = "; changed by another publication", "; whether another publication changed it was not read"
	for name, note := range map[string]string{
		"moved": moved, "same": "", "fresh": "", "taken": moved, "unread": unread,
		"lib-adoption": moved, "lib-unadopted": "",
		"follows-moved": moved, "follows-same": "", "follows-gone": unread,
	} {
		l := line(out, name)
		if note == "" && strings.Contains(l, "another publication") {
			t.Errorf("%s: %q says it changed", name, l)
		}
		if !strings.HasSuffix(l, note) {
			t.Errorf("%s: %q does not end %q", name, l, note)
		}
	}

	// A closed draft has nothing left to publish: nothing is compared, or read for it.
	asked := numberFake(t, map[string]any{"/drafts/drf_1": draft("published"), "/fragments/frg_moved": head(6)})
	if out := ctl(t, "draft", "show", "drf_1"); strings.Contains(out, "another publication") {
		t.Errorf("a closed draft says an entry changed:\n%s", out)
	}
	if n := asked("/fragments/"); n != 0 {
		t.Errorf("a closed draft read %d heads", n)
	}
}
