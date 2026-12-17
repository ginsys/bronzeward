package client

import (
	"fmt"
	"strings"
)

// SharedNext is the next step a person takes after a refusal about a shared fragment or profile
// (persistence-api.md §3.1.1, operator-experience.md §5.4), from the problem code and its members, or
// "" for any other refusal. The write routes answer them directly and a failed publication carries
// them in its operation's error, so one text serves both. Every value the server chose is printable.
func SharedNext(code string, doc map[string]any) string {
	s := func(k string) string { v, _ := doc[k].(string); return printable(v) }
	named := strings.TrimSpace(s("kind") + " " + s("name"))
	switch {
	case code == "validation-failed" && s("rule") == "library-reference":
		return "a shared document holds no secret reference, so a fragment that holds a secret stays in one cluster: set it there, without --library."
	case code == "validation-failed" && s("rule") == "library-removed":
		return fmt.Sprintf("the shared %s has no head to adopt: bring it back with a shared edit (fragment set --library or profile set --library) and publish that, then adopt it. A cluster that adopted it keeps its revision.", or(named, "name"))
	case code == "validation-failed" && s("rule") == "name-in-two-scopes":
		return fmt.Sprintf("this cluster holds the %s as its own and as a shared one: in the same draft remove one of them (rm for the cluster's own, adopt --remove to stop following the shared one) or copy the shared one into the cluster with detach, then publish again.", or(named, "name"))
	case code == "validation-failed" && s("rule") == "library-pin-conflict":
		return fmt.Sprintf("two sources of this release pin different revisions of the fragment %s: make them agree, by setting the profile that pins the older one again or by adopting the revision the other source pins, then publish again.", or(s("fragment"), "name"))
	case code == "validation-failed" && s("rule") == "detach-pin-not-in-view":
		return fmt.Sprintf("a profile of this cluster pins the fragment %s at a revision the cluster does not hold: adopt that fragment at the pinned revision (fragment adopt %s --revision <the pinned one>), or set the profile again, then publish again.", or(s("fragment"), "name"), or(s("fragment"), "<name>"))
	case code == "stale-input":
		return staleInput(doc)
	case code == "conflict" && s("rule") == "stale-base" && s("scope") == "adoption":
		return staleAdoptionNext(s("head"), s("name"))
	case code == "conflict" && s("rule") == "stale-base":
		return staleBaseNext(s("head"))
	case code == "validation-failed" && s("rule") == "import-base":
		return "the path names no document or key of the applied imported configuration that can go: it names nothing there, lies inside a list, holds a secret reference, " +
			"or is another path's own, or the removal would leave no document. Run import-base thin again without it."
	}
	return ""
}

// ThinnedMoved is the sentence for a thinned import base whose parent is no longer the one applied (persistence-api.md §3.2.2). No
// identifier goes in it.
const ThinnedMoved = "the configuration it was thinned from is no longer the one applied"

// staleAdoptionNext is the next step after a draft write that did not name the revision the cluster's
// adoption holds now (§3.1.1). The shared head's identifier says which adoptions command reads it; the
// name goes into that command quoted, as the server chose it.
func staleAdoptionNext(head, name string) string {
	for prefix, noun := range map[string]string{"frg_": "fragment", "prf_": "profile"} {
		if strings.HasPrefix(head, prefix) {
			return fmt.Sprintf("read what this cluster follows now with %s adoptions %s, then run the command again with --following <the revision shown for this cluster>, or without --following where it shows the cluster follows none.", noun, ShellWord(name))
		}
	}
	return "this cluster's adoption of the shared name changed after you read it: run the command again with the revision it holds now in --following, or without it where it holds none."
}

// staleBaseNext is the next step after a draft write that did not name the revision its source's
// head holds now (§3.1). The head's identifier says which show command reads it, and goes into that command
// quoted, as the server chose it; with no head the write named a revision of a source that has none.
func staleBaseNext(head string) string {
	for prefix, noun := range map[string]string{"frg_": "fragment", "prf_": "profile", "asg_": "assignment"} {
		if strings.HasPrefix(head, prefix) {
			return fmt.Sprintf("read what is published now with %s show %s, make your change from the current revision it shows, then run the command again with --base <that revision ID>, or without --base where it shows none.", noun, ShellWord(head))
		}
	}
	return "nothing is published under this name or machine: run the command again without --base."
}

// staleInput words a stale-input refusal. One that names both a moved adoption and a moved source gets
// one plan: a changed source needs a new draft, and the adoption is staged in the draft that is published.
func staleInput(doc map[string]any) string {
	moved := adoptionMoved(doc)
	switch {
	case thinnedMoved(doc):
		return ThinnedMoved + ": write the thinning again with import-base thin, which starts from the applied configuration now, then publish again."
	case moved != "" && sourceMoved(doc):
		return "the shared name moved after the draft was read (" + moved + ") and another publication changed a source of this release: read the draft again with draft show and stage the adoption again in the draft you publish. Where this draft changes that source, make the change in a new draft, from the current revision (--base), and publish that draft. Where the draft only uses it, publish this draft."
	case moved != "":
		return "the shared name moved after the draft was read (" + moved + "): read the draft again with draft show, stage the adoption again in a new draft and publish that."
	case sourceMoved(doc):
		return "another publication changed a source of this release. Where this draft changes that source, publishing it again is refused again: make the change in a new draft, from the current revision (--base). Where the draft only uses it, publish again."
	}
	return ""
}

// thinnedMoved reports a conflict that names a thinned import base: a machine, the parent the entry was thinned from and the root now.
func thinnedMoved(doc map[string]any) bool {
	cs, _ := doc["conflicts"].([]any)
	for _, c := range cs {
		m, _ := c.(map[string]any)
		_, parent := m["parent"]
		_, root := m["root"]
		if parent && root {
			return true
		}
	}
	return false
}

// sourceMoved reports a conflict that names a source's head and no scope. The answer does not say whether
// the draft changes that source or only uses it, so the step covers both.
func sourceMoved(doc map[string]any) bool {
	cs, _ := doc["conflicts"].([]any)
	for _, c := range cs {
		m, _ := c.(map[string]any)
		if _, ok := m["head"]; ok && m["scope"] == nil {
			return true
		}
	}
	return false
}

// adoptionMoved lists the conflicts of a stale-input refusal that name a shared head (scope adoption):
// the adoption or the head the draft was based on moved.
func adoptionMoved(doc map[string]any) string {
	cs, _ := doc["conflicts"].([]any)
	var moved []string
	for _, c := range cs {
		m, _ := c.(map[string]any)
		if m["scope"] != "adoption" {
			continue
		}
		moved = append(moved, fmt.Sprintf("%s was at adoption %s and is at %s", printable(fmt.Sprint(m["head"])), printable(fmt.Sprint(m["expected"])), printable(fmt.Sprint(m["actual"]))))
	}
	return strings.Join(moved, "; ")
}

func or(s, none string) string {
	if s == "" {
		return none
	}
	return s
}
