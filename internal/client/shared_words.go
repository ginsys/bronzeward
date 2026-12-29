package client

import (
	"fmt"
	"strconv"
	"strings"
)

// SharedNext is the next step a person takes after a refusal about a shared fragment or profile
// (persistence-api.md §3.1.1, operator-experience.md §5.4), from the problem code and its members, or
// "" for any other refusal. The write routes answer them directly and a failed publication carries
// them in its operation's error, so one text serves both. Every value the server chose is printable.
// A command the step names names x.
func SharedNext(x *Context, code string, doc map[string]any) string {
	s := func(k string) string { v, _ := doc[k].(string); return printable(v) }
	named := strings.TrimSpace(s("kind") + " " + s("name"))
	switch {
	case code == "validation-failed" && s("rule") == "library-reference":
		return fmt.Sprintf("a shared document holds no secret reference, so a fragment that holds a secret stays in one cluster: set it in a change of that cluster (%s).", x.Command("help fragment set"))
	case code == "validation-failed" && s("rule") == "library-removed":
		return fmt.Sprintf("the shared %s has no head to adopt: bring it back with fragment save or profile save, then adopt it. A cluster that adopted it keeps its revision.", or(named, "name"))
	case code == "validation-failed" && s("rule") == "name-in-two-scopes":
		return fmt.Sprintf("this cluster holds the %s as its own and as a shared one: in the same draft remove one of them (rm for the cluster's own, adopt --remove to stop following the shared one) or copy the shared one into the cluster with detach, then publish again.", or(named, "name"))
	case code == "validation-failed" && s("rule") == "library-pin-conflict":
		return fmt.Sprintf("two sources of this release pin different revisions of the fragment %s: make them agree, by setting the profile that pins the older one again or by adopting the revision the other source pins, then publish again.", or(s("fragment"), "name"))
	case code == "validation-failed" && s("rule") == "detach-pin-not-in-view":
		word := "<name>"
		if v := s("fragment"); v != "" {
			word = ShellWord(v)
		}
		return fmt.Sprintf("a profile of this cluster pins the fragment %s at a revision the cluster does not hold: adopt that fragment at the pinned revision (%s), or set the profile again, then publish again.", or(s("fragment"), "name"), x.Command("fragment adopt "+word+" --revision <the pinned one>"))
	case code == "stale-input":
		return staleInput(doc)
	case code == "conflict" && s("rule") == "stale-base" && s("scope") == "adoption":
		return staleAdoptionNext(x, s("head"), s("name"))
	case code == "conflict" && s("rule") == "stale-base":
		return staleBaseNext(x, s("head"))
	case code == "validation-failed" && s("rule") == "import-base":
		at := ""
		// The refusal line above names the path; this says the place in words, so the path is shown once.
		if words, ok := thinWords(s("path")); ok {
			at = "The place " + words + " cannot go. "
		}
		return at + "Either it names nothing in the applied imported configuration now (the configuration may have changed since you read it), or it lies inside a list, " +
			"holds a secret reference, is held by another path of the same request, or removing it would leave no document. Run import-base thin again without it."
	}
	return ""
}

// libraryNext is the next step after a refused save or removal in the library (§3.1.3), from the route sent and
// the problem's members, or "" where the step of any other refusal serves.
func libraryNext(x *Context, route, code string, doc map[string]any) string {
	method, rest, ok := strings.Cut(route, " /api/v1/library/")
	if !ok {
		return ""
	}
	noun := "profile"
	if strings.HasPrefix(rest, "fragments/") {
		noun = "fragment"
	}
	s := func(k string) string { v, _ := doc[k].(string); return printable(v) }
	show := func(noun, name string) string { return x.Command(noun + " show " + ShellWord(name)) }
	switch rule := s("rule"); {
	case code == "conflict" && rule == "stale-base" && s("profile") != "":
		return fmt.Sprintf("read the profile with %s, then run the command again with --profile %s, or without it where the profile is taken out or does not exist.", show("profile", s("profile")), ShellWord(s("profile")))
	case code == "conflict" && rule == "stale-base" && method == "DELETE":
		return fmt.Sprintf("read it with %s, then run the command again with --base <the revision it shows>. To remove a cluster's own %s instead, give --draft <draft>.", show(noun, s("name")), noun)
	case code == "conflict" && rule == "stale-base":
		return fmt.Sprintf("read it with %s, make your change from what it shows, then run the command again with --base <the revision it shows>, or without --base where the name has none or is taken out.", show(noun, s("name")))
	case code == "not-found" && method == "DELETE":
		return fmt.Sprintf("%s shows what the library holds. To remove a cluster's own %s instead, give --draft <draft>.", x.Command(noun+" list"), noun)
	case code != "validation-failed":
		return ""
	case rule == "pin-not-head":
		return "name the fragment to pin what the library holds now, or give a revision the profile holds."
	case rule == "profile-not-holding":
		return fmt.Sprintf("leave --profile %s out, or change that profile first with %s.", ShellWord(s("profile")), x.Command("profile save "+ShellWord(s("profile"))+" --fragments <name>[,...] --base <prv_ ID>"))
	case rule == "library-pin-conflict":
		return "name each fragment once."
	case rule == "profile-overlap":
		return "change one of the fragments of each setting, or leave one out of the profile."
	}
	return ""
}

// ThinPlace says a path of compilation §2.2 (doc[n], then an RFC 6901 pointer) as a person reads it, with the path beside it once so
// that it can be typed again: `machine > network in document 1 (doc[0]/machine/network)`. A path it cannot read as that is shown as it was
// given.
func ThinPlace(p string) string {
	words, ok := thinWords(p)
	if !ok {
		return printable(p)
	}
	return words + " (" + printable(p) + ")"
}

// thinWords says the place of a path in words alone, or false where the path is not doc[n] with an optional pointer.
func thinWords(p string) (string, bool) {
	rest, ok := strings.CutPrefix(p, "doc[")
	num, tail, closed := strings.Cut(rest, "]")
	n, err := strconv.Atoi(num)
	if !ok || !closed || err != nil || n < 0 || strings.Contains(tail, "|") || tail != "" && !strings.HasPrefix(tail, "/") {
		return "", false
	}
	if tail == "" {
		return fmt.Sprintf("document %d", n+1), true
	}
	tokens := strings.Split(strings.TrimPrefix(tail, "/"), "/")
	for i, t := range tokens {
		tokens[i] = strings.ReplaceAll(strings.ReplaceAll(t, "~1", "/"), "~0", "~") // RFC 6901: ~1 first, then ~0
	}
	return fmt.Sprintf("%s in document %d", printable(strings.Join(tokens, " > ")), n+1), true
}

// ThinnedMoved is the sentence for a thinned import base whose parent is no longer the one applied (persistence-api.md §3.2.2). No
// identifier goes in it.
const ThinnedMoved = "the configuration it was thinned from is no longer the one applied"

// staleAdoptionNext is the next step after a draft write that did not name the revision the cluster's
// adoption holds now (§3.1.1). The shared head's identifier says which adoptions command reads it; the
// name goes into that command quoted, as the server chose it.
func staleAdoptionNext(x *Context, head, name string) string {
	for prefix, noun := range map[string]string{"frg_": "fragment", "prf_": "profile"} {
		if strings.HasPrefix(head, prefix) {
			return fmt.Sprintf("read what this cluster follows now with %s, then run the command again with --following <the revision in this cluster's row that has - under VIA>, or without --following where it has no such row.", x.Command(noun+" uses "+ShellWord(name)+" --all"))
		}
	}
	return "this cluster's adoption of the shared name changed after you read it: run the command again with the revision it holds now in --following, or without it where it holds none."
}

// staleBaseNext is the next step after a draft write that did not name the revision its source's
// head holds now (§3.1). The head's identifier says which show command reads it, and goes into that command
// quoted, as the server chose it; with no head the write named a revision of a source that has none.
func staleBaseNext(x *Context, head string) string {
	for prefix, noun := range map[string]string{"frg_": "fragment", "prf_": "profile", "asg_": "assignment"} {
		if strings.HasPrefix(head, prefix) {
			return fmt.Sprintf("read what is published now with %s, make your change from the current revision it shows, then run the command again with --base <that revision ID>, or without --base where it shows none.", x.Command(noun+" show "+ShellWord(head)))
		}
	}
	return "nothing is published under this name or machine: run the command again without --base."
}

// staleInput words a stale-input refusal. One that names both a moved adoption and a moved source gets
// one plan: a changed source needs a new draft, and the adoption is staged in the draft that is published.
func staleInput(doc map[string]any) string {
	thin := ""
	if thinnedMoved(doc) {
		thin = ThinnedMoved + ": write the thinning again with import-base thin, which starts from the applied configuration now, then publish again."
	}
	moved := adoptionMoved(doc)
	var rest string
	switch {
	case moved != "" && sourceMoved(doc):
		rest = "the shared name moved after the draft was read (" + moved + ") and another publication changed a source of this release: read the draft again with draft show and stage the adoption again in the draft you publish. Where this draft changes that source, make the change in a new draft, from the current revision (--base), and publish that draft. Where the draft only uses it, publish this draft."
	case moved != "":
		rest = "the shared name moved after the draft was read (" + moved + "): read the draft again with draft show, stage the adoption again in a new draft and publish that."
	case sourceMoved(doc):
		rest = "another publication changed a source of this release. Where this draft changes that source, publishing it again is refused again: make the change in a new draft, from the current revision (--base). Where the draft only uses it, publish again."
	}
	// Both in one answer: the other conflict's plan, then the thinning written again in whichever draft is published, since that step
	// belongs to that draft and not to the one that was refused.
	if thin != "" && rest != "" {
		return rest + " Also, " + ThinnedMoved + ": in the draft you publish, write the thinning again with import-base thin, which starts from the applied configuration now, before you publish."
	}
	return thin + rest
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
