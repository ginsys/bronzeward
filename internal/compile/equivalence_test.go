package compile

import (
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

func sanitized(t *testing.T, text string, refs map[string]ingest.Reference, embedded ...ingest.Embedded) ingest.Sanitized {
	t.Helper()
	s, err := ingest.Stored(text, ingest.Declarations{References: refs, Embedded: embedded})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const eqBase = `version: v1alpha1
machine:
  type: worker
  token: !bwref token
  network:
    hostname: Xk3qT9
`

var eqRefs = map[string]ingest.Reference{"token": {Kind: provider.KindString, Version: 1}}

var eqKey = KeyRecord{Object: "kv/token", Version: 1, Created: "2026-01-02T03:04:05.000000001Z"}

func side(t *testing.T, base string, fragments ...string) EquivalenceSide {
	t.Helper()
	refs := eqRefs
	s := EquivalenceSide{Base: sanitized(t, base, refs), Keys: map[string]KeyRecord{"token": eqKey}}
	for _, f := range fragments {
		s.Fragments = append(s.Fragments, sanitized(t, f, nil))
	}
	return s
}

func plain(t *testing.T, base string, fragments ...string) EquivalenceSide {
	t.Helper()
	s := EquivalenceSide{Base: sanitized(t, base, nil)}
	for _, f := range fragments {
		s.Fragments = append(s.Fragments, sanitized(t, f, nil))
	}
	return s
}

func want(t *testing.T, got Equivalence, verdict, reason string) {
	t.Helper()
	if got.Verdict != verdict || got.Reason != reason {
		t.Fatalf("got %s/%s %v, want %s/%s", got.Verdict, got.Reason, got.Differences, verdict, reason)
	}
}

// not is a control's assertion: with its test skipped, the required answer is not produced.
func not(t *testing.T, got Equivalence, reason string) {
	t.Helper()
	if got.Reason == reason {
		t.Fatalf("control still answers %s", reason)
	}
}

func TestEquivalentVerdicts(t *testing.T) {
	base := side(t, eqBase)
	want(t, Equivalent(base, side(t, eqBase)), VerdictSame, "")

	changed := Equivalent(base, side(t, `version: v1alpha1
machine:
  type: worker
  token: !bwref token
  network:
    hostname: Pw8mZ2
`))
	want(t, changed, VerdictNotSame, "")
	if w := []Difference{{Path: "/machine/network/hostname"}}; !reflect.DeepEqual(changed.Differences, w) {
		t.Fatalf("differences %v", changed.Differences)
	}

	dropped := Equivalent(base, side(t, "version: v1alpha1\nmachine:\n  type: worker\n  token: !bwref token\n"))
	want(t, dropped, VerdictNotSame, "")

	// A setting moved from the base into a fragment composes the same.
	moved := Equivalent(base, side(t, "version: v1alpha1\nmachine:\n  type: worker\n  token: !bwref token\n",
		"version: v1alpha1\nmachine:\n  network:\n    hostname: Xk3qT9\n"))
	want(t, moved, VerdictSame, "")
}

func TestEquivalentDocumentOrder(t *testing.T) {
	const main = "version: v1alpha1\nmachine:\n  type: worker\n"
	const a = "apiVersion: v1alpha1\nkind: SideroLinkConfig\napiUrl: https://a.example/?jointoken=x\n"
	const b = "apiVersion: v1alpha1\nkind: KmsgLogConfig\nname: remote\nurl: tcp://10.0.0.1:514\n"
	one := plain(t, main+"---\n"+a+"---\n"+b)
	other := plain(t, main, b, a)
	want(t, Equivalent(one, other), VerdictSame, "")
	// The control: a digest of each composition is not equal, so a check deciding by it fails here.
	var digests [2][32]byte
	for i, s := range []EquivalenceSide{one, other} {
		st := &standIns{by: map[standInIdentity]string{}}
		p, reason := st.prepare(s)
		if reason != "" {
			t.Fatal(reason)
		}
		m, err := Compose(p.base, p.fragments)
		if err != nil {
			t.Fatal(err)
		}
		if digests[i], err = m.Digest(); err != nil {
			t.Fatal(err)
		}
	}
	if digests[0] == digests[1] {
		t.Fatal("control: the move does not change the composed bytes")
	}
	dropped := Equivalent(one, plain(t, main, b))
	want(t, dropped, VerdictNotSame, "")
	if w := []Difference{{Kind: "SideroLinkConfig"}}; !reflect.DeepEqual(dropped.Differences, w) {
		t.Fatalf("differences %v", dropped.Differences)
	}
}

func TestEquivalentKeys(t *testing.T) {
	a, b := side(t, eqBase), side(t, eqBase)
	b.Keys = map[string]KeyRecord{"token": {Object: eqKey.Object, Version: 1, Created: "2026-01-02T03:04:05.000000002Z"}}
	got := Equivalent(a, b)
	want(t, got, VerdictCannotDecide, ReasonKeyDiffers)
	if w := []Difference{{Path: "/machine/token"}}; !reflect.DeepEqual(got.Differences, w) {
		t.Fatalf("differences %v", got.Differences)
	}
	not(t, equivalent(a, b, equivalenceRules{noCreated: true}), ReasonKeyDiffers)
	not(t, equivalent(a, b, equivalenceRules{nameVersionOnly: true}), ReasonKeyDiffers)
	not(t, equivalent(a, b, equivalenceRules{keysEqual: true}), ReasonKeyDiffers)

	// A plain difference beside it is still key-differs.
	c := side(t, "version: v1alpha1\nmachine:\n  type: worker\n  token: !bwref token\n")
	c.Keys = b.Keys
	want(t, Equivalent(a, c), VerdictCannotDecide, ReasonKeyDiffers)

	// A source that holds a stand-in's form does not make the sides the same.
	forged := plain(t, "version: v1alpha1\nmachine:\n  type: worker\n  token: AAAAAAAAAAAAAAAAAAAAAA==\n  network:\n    hostname: Xk3qT9\n")
	want(t, Equivalent(a, forged), VerdictCannotDecide, ReasonKeyDiffers)
}

func TestEquivalentUnsupported(t *testing.T) {
	ok := side(t, eqBase)
	refused := func(t *testing.T, s EquivalenceSide, skip equivalenceRules) {
		t.Helper()
		want(t, Equivalent(ok, s), VerdictCannotDecide, ReasonUnsupportedReference)
		want(t, Equivalent(s, ok), VerdictCannotDecide, ReasonUnsupportedReference)
		not(t, equivalent(ok, s, skip), ReasonUnsupportedReference)
	}
	t.Run("a fragment holds a reference", func(t *testing.T) {
		s := side(t, eqBase)
		s.Fragments = []ingest.Sanitized{sanitized(t, "version: v1alpha1\nmachine:\n  env:\n    A: !bwref token\n", eqRefs)}
		refused(t, s, equivalenceRules{anyFragmentReference: true})
	})
	t.Run("a kind that is no string", func(t *testing.T) {
		s := side(t, eqBase)
		s.Base = sanitized(t, eqBase, map[string]ingest.Reference{"token": {Kind: provider.KindInteger, Version: 1}})
		refused(t, s, equivalenceRules{anyKind: true})
	})
	t.Run("a key at a document's name", func(t *testing.T) {
		s := side(t, eqBase+"---\napiVersion: v1alpha1\nkind: KmsgLogConfig\nname: !bwref token\nurl: tcp://10.0.0.1:514\n")
		refused(t, s, equivalenceRules{structural: true})
	})

	writes := map[string]string{
		"a literal at the field":     "version: v1alpha1\nmachine:\n  token: abc\n",
		"an empty value at it":       "version: v1alpha1\nmachine:\n  token: \"\"\n",
		"a null at it":               "version: v1alpha1\nmachine:\n  token: null\n",
		"a null above it":            "version: v1alpha1\nmachine: null\n",
		"a $patch on the way":        "version: v1alpha1\nmachine:\n  $patch: delete\n",
		"a $patch on the document":   "version: v1alpha1\n$patch: delete\n",
		"a merge key bringing it":    "version: v1alpha1\ndebug: false\nx: &m\n  token: abc\nmachine:\n  <<: *m\n",
		"an alias of a whole parent": "version: v1alpha1\nx: &m\n  token: abc\nmachine: *m\n",
	}
	for name, f := range writes {
		t.Run(name, func(t *testing.T) {
			p, reason := (&standIns{by: map[standInIdentity]string{}}).prepare(side(t, eqBase))
			if reason != "" || len(p.fragments) != 0 {
				t.Fatal(reason)
			}
			s := sanitized(t, f, nil)
			r, err := ingest.StandIns(s, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := reaches(r, []keyField{{"", []string{"machine", "token"}}})
			if err != nil || !got {
				t.Fatalf("reaches %v %v", got, err)
			}
		})
	}
	t.Run("a write beside the key is compared", func(t *testing.T) {
		s := side(t, eqBase, "version: v1alpha1\nmachine:\n  env:\n    A: b\n")
		want(t, Equivalent(ok, s), VerdictNotSame, "")
	})
	t.Run("a write at the key", func(t *testing.T) {
		refused(t, side(t, eqBase, "version: v1alpha1\nmachine:\n  token: abc\n"), equivalenceRules{anyWrite: true})
	})
}

// persistence-api.md §3.2.3 lists unsupported-reference before not-composed, so a fragment that
// writes a key's field is unsupported-reference whether or not it also holds a whole-number float.
// Whichever the answer, a side that holds either is never decided: the invariant is that no
// combination here gives same or not-same, and the control without any of them gives same.
func TestEquivalentUnsupportedBeforeNotComposed(t *testing.T) {
	const float = "      evictionSoftGracePeriod: 1.0\n"
	const head = "version: v1alpha1\nmachine:\n"
	const kubelet = "  kubelet:\n    extraConfig:\n"
	ok := side(t, eqBase)
	cases := []struct{ name, fragment, reason string }{
		{"a write at the key and a float", head + "  token: abc\n" + kubelet + float, ReasonUnsupportedReference},
		{"a float and a write at the key, in this order", head + kubelet + float + "  token: abc\n", ReasonUnsupportedReference},
		{"a write at the key", head + "  token: abc\n", ReasonUnsupportedReference},
		{"a float beside the key", head + kubelet + float, ReasonNotComposed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := side(t, eqBase, c.fragment)
			want(t, Equivalent(ok, s), VerdictCannotDecide, c.reason)
			want(t, Equivalent(s, ok), VerdictCannotDecide, c.reason)
			want(t, Equivalent(s, s), VerdictCannotDecide, c.reason)
		})
	}
	// The control: with neither, the same fragments compare.
	beside := side(t, eqBase, head+kubelet+"      evictionSoftGracePeriod: 0.5\n")
	want(t, Equivalent(beside, beside), VerdictSame, "")
	// The control for the reach test: with it skipped, the float is what is left.
	both := side(t, eqBase, head+"  token: abc\n"+kubelet+float)
	want(t, equivalent(ok, both, equivalenceRules{anyWrite: true}), VerdictCannotDecide, ReasonNotComposed)
}

// A key that is not a string is beside a field unless a token could name it: the machinery may load
// such a key by its own text (.inf, a timestamp, yes), so every token that is not a plain name keeps
// the answer "reaches" (compilation.md §6.2, the last bullet).
func TestReachesNonStringKeys(t *testing.T) {
	reach := func(t *testing.T, fragment string, at ...string) bool {
		t.Helper()
		r, err := ingest.StandIns(sanitized(t, fragment, nil), nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := reaches(r, []keyField{{"", at}})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	const head = "version: v1alpha1\nmachine:\n  env:\n"
	cases := []struct {
		name, fragment string
		at             []string
		reaches        bool
	}{
		{"an integer key beside a plain name", head + "    A: b\n    1: x\n", []string{"machine", "env", "KEY"}, false},
		{"a boolean key beside a plain name", head + "    true: x\n", []string{"machine", "env", "KEY"}, false},
		{"a null key beside a plain name", head + "    null: x\n    ~: y\n", []string{"machine", "env", "KEY"}, false},
		{"a key of the document beside the path", "version: v1alpha1\n1: x\nmachine:\n  env:\n    A: b\n", []string{"machine", "env", "KEY"}, false},
		{"the control: a string key is matched by name", head + "    KEY: x\n    1: y\n", []string{"machine", "env", "KEY"}, true},
		{"a boolean key at the word true", head + "    true: x\n", []string{"machine", "env", "true"}, true},
		{"a key .inf at the token .inf", head + "    .inf: x\n", []string{"machine", "env", ".inf"}, true},
		{"a key yes at the token yes", head + "    yes: x\n", []string{"machine", "env", "yes"}, true},
		{"a timestamp key at its token", head + "    2001-12-14: x\n", []string{"machine", "env", "2001-12-14"}, true},
		{"a hexadecimal key at its token", head + "    0x10: x\n", []string{"machine", "env", "0x10"}, true},
		{"an integer key at a token that is no plain name", head + "    1: x\n", []string{"machine", "env", "1"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := reach(t, c.fragment, c.at...); got != c.reaches {
				t.Fatalf("reaches %v, want %v", got, c.reaches)
			}
		})
	}
	for tok, plain := range map[string]bool{"KEY": true, "kube_proxy-1": true, "_x": true, "Yes": false, "NULL": false, "n": false,
		"y": false, "On": false, "": false, "1a": false, ".inf": false, "a b": false} {
		if plainName(tok) != plain {
			t.Errorf("plainName(%q) = %v", tok, !plain)
		}
	}
}

// identifies reads a top-level key beside a key that is not a string.
func TestIdentifiesBesideNonStringKey(t *testing.T) {
	base := sanitized(t, "apiVersion: v1alpha1\n1: x\nkind: !bwref token\n", eqRefs)
	var placed []string
	r, err := ingest.StandIns(base, func(name string, ref ingest.Reference) string {
		placed = append(placed, "STAND-IN-"+name)
		return placed[len(placed)-1]
	})
	if err != nil {
		t.Fatal(err)
	}
	if at, err := identifies(r, placed); err != nil || !at {
		t.Fatalf("identifies %v %v", at, err)
	}
}

func TestEquivalentSourceForms(t *testing.T) {
	ok := side(t, eqBase)
	// A key that is not a string is not matched by name: the write counts as reaching.
	boolKey := side(t, eqBase, "version: v1alpha1\nmachine:\n  env:\n    true: x\n")
	st := &standIns{by: map[standInIdentity]string{}}
	p, reason := st.prepare(boolKey)
	if reason != "" && reason != ReasonUnsupportedReference {
		t.Fatal(reason)
	}
	if len(p.fragments) == 0 {
		t.Fatalf("no prepared fragment, reason %q", reason)
	}
	if got, err := reaches(p.fragments[0], []keyField{{"", []string{"machine", "env", "true"}}}); err != nil || !got {
		t.Fatalf("reaches %v %v", got, err)
	}
	// A key brought to a document's kind by an alias is said from the source, not as not-composed.
	alias := side(t, "version: v1alpha1\nmachine:\n  type: worker\n  token: &k !bwref token\n---\napiVersion: v1alpha1\nkind: *k\n")
	want(t, Equivalent(ok, alias), VerdictCannotDecide, ReasonUnsupportedReference)
}

// compilation.md §6.2's generated writes: beside each key's field, composing with stand-ins and
// putting each value back gives what composing with the values gives.
func TestEquivalentGeneratedWrites(t *testing.T) {
	const base = `version: v1alpha1
machine:
  type: controlplane
  token: !bwref token
cluster:
  token: !bwref cluster-token
  secret: !bwref secret
  controlPlane:
    endpoint: !bwref endpoint
`
	refs := map[string]ingest.Reference{}
	values := map[string]provider.Value{}
	placed := map[string]string{"endpoint": "https://192.0.2.1:6443"}
	for _, name := range []string{"token", "cluster-token", "secret"} {
		placed[name] = "made-up-" + name
	}
	s := EquivalenceSide{Keys: map[string]KeyRecord{}}
	for name, v := range placed {
		refs[name] = ingest.Reference{Kind: provider.KindString, Version: 1}
		s.Keys[name] = KeyRecord{Object: "kv/" + name, Version: 1}
		value, err := provider.NewValue(provider.KindString, v)
		if err != nil {
			t.Fatal(err)
		}
		values[name] = value
	}
	s.Base = sanitized(t, base, refs)
	// compare reports whether the two ways of composing write give the same bytes.
	compare := func(write string) bool {
		t.Helper()
		f := sanitized(t, write, nil)
		in := s
		in.Fragments = []ingest.Sanitized{f}
		st := &standIns{by: map[standInIdentity]string{}, rules: equivalenceRules{anyWrite: true}}
		p, reason := st.prepare(in)
		if reason != "" {
			t.Fatal(write, reason)
		}
		stood, err := Compose(p.base, p.fragments)
		if err != nil {
			return false
		}
		resolved, err := ingest.Resolve(s.Base, values)
		if err != nil {
			t.Fatal(err)
		}
		fragment, err := ingest.Resolve(f, nil)
		if err != nil {
			t.Fatal(err)
		}
		real, err := Compose(resolved, []ingest.Resolved{fragment})
		if err != nil {
			t.Fatal(write, err)
		}
		text := string(stood.bytes())
		for id, v := range st.by {
			text = strings.ReplaceAll(text, v, placed[id.name])
		}
		return text == string(real.bytes())
	}
	for _, write := range []string{
		"version: v1alpha1\nmachine:\n  env:\n    A: b\n",
		"version: v1alpha1\nmachine:\n  certSANs:\n    - a.example\n",
		"version: v1alpha1\ncluster:\n  clusterName: beside\n",
		"version: v1alpha1\ncluster:\n  network:\n    dnsDomain: beside.local\n",
		"version: v1alpha1\ncluster:\n  controlPlane:\n    localAPIServerPort: 6444\n",
	} {
		if !compare(write) {
			t.Errorf("a write beside a key differs:\n%s", write)
		}
	}
	// The control, an earlier rule's wrong case: the machinery merges a URL part by part, so a
	// stand-in over a fragment that writes it does not compose as the value does.
	const over = "version: v1alpha1\ncluster:\n  controlPlane:\n    endpoint: https://other.example\n"
	if compare(over) {
		t.Fatal("control: a write at a URL key composes alike")
	}
	in := s
	in.Fragments = []ingest.Sanitized{sanitized(t, over, nil)}
	want(t, Equivalent(in, in), VerdictCannotDecide, ReasonUnsupportedReference)
}

// A boolean key and a string key of one text are two keys the machinery keeps.
func TestEquivalentKeyTypes(t *testing.T) {
	const head = "version: v1alpha1\nmachine:\n  kubelet:\n    extraConfig:\n      evictionHard:\n"
	boolKey := plain(t, head+"        true: 100Mi\n")
	strKey := plain(t, head+"        \"true\": 100Mi\n")
	got := Equivalent(boolKey, strKey)
	want(t, got, VerdictNotSame, "")
	// The control: compared by key text alone the two are the same; only the tag tells them apart. It
	// fails if the texts differ (the two would then be told apart without the tag) or the tags agree.
	texts := func(s EquivalenceSide) []string {
		var out []string
		for k := range members(s.docNode(t)) {
			out = append(out, k)
		}
		return out
	}
	if !reflect.DeepEqual(texts(boolKey), texts(strKey)) {
		t.Fatalf("control: the key texts differ: %v and %v", texts(boolKey), texts(strKey))
	}
	if reflect.DeepEqual(keyTags(boolKey.docNode(t)), keyTags(strKey.docNode(t))) {
		t.Fatal("control: the two keys carry one tag")
	}
	want(t, Equivalent(boolKey, plain(t, head+"        true: 100Mi\n")), VerdictSame, "")
	// Two keys of one text in a mapping cannot be named apart in a path.
	both := plain(t, head+"        true: 100Mi\n", "version: v1alpha1\nmachine:\n  kubelet:\n    extraConfig:\n      evictionHard:\n        \"true\": 200Mi\n")
	want(t, Equivalent(both, both), VerdictCannotDecide, ReasonNotComposed)
}

// The encoder writes a float that equals an integer as that integer, so 1 and 1.0 could not be told
// apart in the composed text: a source holding one is not composed.
func TestEquivalentNegativeZero(t *testing.T) {
	// The loader of the pinned machinery reads a plain -0 as negative floating-point zero, which the
	// encoder writes as 0 again: two sources holding it, or one holding 0, could not be told apart.
	const head = "version: v1alpha1\nmachine:\n  kubelet:\n    extraConfig:\n      evictionSoftGracePeriod: "
	want(t, Equivalent(plain(t, head+"-0\n"), plain(t, head+"-0\n")), VerdictCannotDecide, ReasonNotComposed)
	if got := Equivalent(plain(t, head+"0\n"), plain(t, head+"-0\n")); got.Verdict == VerdictSame {
		t.Errorf("0 and -0 are the same: %+v", got)
	}
	// The control: an ordinary negative integer still compares.
	want(t, Equivalent(plain(t, head+"-5\n"), plain(t, head+"-5\n")), VerdictSame, "")
	want(t, Equivalent(plain(t, head+"-5\n"), plain(t, head+"-6\n")), VerdictNotSame, "")
}

func TestEquivalentIntegralFloat(t *testing.T) {
	const head = "version: v1alpha1\nmachine:\n  kubelet:\n    extraConfig:\n      evictionSoftGracePeriod: "
	for _, v := range []string{"1.0", "2e3", "1_0.0"} {
		got := Equivalent(plain(t, head+"1\n"), plain(t, head+v+"\n"))
		if got.Verdict == VerdictSame {
			t.Errorf("1 and %s are the same", v)
		}
		want(t, Equivalent(plain(t, head+v+"\n"), plain(t, head+v+"\n")), VerdictCannotDecide, ReasonNotComposed)
	}
	// The control: a float with a fraction is written as it is and compares.
	want(t, Equivalent(plain(t, head+"0.5\n"), plain(t, head+"0.5\n")), VerdictSame, "")
	want(t, Equivalent(plain(t, head+"0.5\n"), plain(t, head+"0.25\n")), VerdictNotSame, "")
}

// Two keys of one text in a composed mapping, a boolean and a string, cannot be named apart in a
// path; uniqueKeys is what refuses them (the machinery cannot copy such a mapping once a fragment
// is applied, so the check is reached with the base alone).
func TestComposedDocumentsRefuseKeysOfOneText(t *testing.T) {
	const mixed = "version: v1alpha1\nmachine:\n  kubelet:\n    extraConfig:\n      evictionHard:\n        TRUE: 100Mi\n        \"true\": 200Mi\n"
	p, reason := (&standIns{by: map[standInIdentity]string{}}).prepare(plain(t, mixed))
	if reason != "" {
		t.Fatal(reason)
	}
	m, err := Compose(p.base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := composedDocuments(m); err == nil || !strings.Contains(err.Error(), "two keys of one text") {
		t.Fatalf("composedDocuments: %v", err)
	}
	// The control: one key of each text is accepted.
	p, _ = (&standIns{by: map[standInIdentity]string{}}).prepare(plain(t, strings.Replace(mixed, "TRUE", "other", 1)))
	m, err = Compose(p.base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := composedDocuments(m); err != nil {
		t.Fatal(err)
	}
}

// A fragment that writes a mapping into a field the machinery replaces whole (merge:"replace",
// here cluster.apiServer.auditPolicy), with no token on the way to a reference, is beside the key
// (compilation.md §6.2). The replacement drops the referenced node from each composition, so two
// releases that differ only by the key compare the same, and the answer is right: a key of one
// text and a key of another could not be told apart because neither is there. Where a side keeps
// the node (no fragment, or a field that is not replaced) the differing keys are key-differs, never
// same. The string key and the integer key take one path (ginsys/bronzeward#1427).
func TestEquivalentReplacedFieldWithAReference(t *testing.T) {
	const base = "version: v1alpha1\ncluster:\n  apiServer:\n    auditPolicy:\n      note: !bwref token\n"
	other := eqKey
	other.Version, other.Created = 2, "2026-02-03T04:05:06.000000001Z"
	build := func(key KeyRecord, base string, fragments ...string) EquivalenceSide {
		s := side(t, base, fragments...)
		s.Keys = map[string]KeyRecord{"token": key}
		return s
	}
	for _, key := range []string{"foo", "1"} {
		replace := "version: v1alpha1\ncluster:\n  apiServer:\n    auditPolicy:\n      " + key + ": x\n"
		t.Run("key "+key, func(t *testing.T) {
			a, b := build(eqKey, base, replace), build(other, base, replace)
			want(t, Equivalent(a, b), VerdictSame, "")
			// One side keeps the node: the keys differ, and the check does not say same.
			c := build(other, base)
			want(t, Equivalent(a, c), VerdictCannotDecide, ReasonKeyDiffers)
		})
	}
	// The control: the same fragment beside a field that is not replaced keeps the node on both
	// sides, so the keys differ.
	const kept = "version: v1alpha1\nmachine:\n  token: !bwref token\n"
	beside := "version: v1alpha1\nmachine:\n  network:\n    hostname: Xk3qT9\n"
	want(t, Equivalent(build(eqKey, kept, beside), build(other, kept, beside)), VerdictCannotDecide, ReasonKeyDiffers)
}

// compilation.md §6.2 "Normalisation": a composed mapping that holds two keys of one text is not
// compared, so a base alone with a boolean true and a string "true" is not-composed, though it
// composes and is equal to itself (ginsys/bronzeward#1427). The control gives one key of each text.
func TestEquivalentKeysOfOneTextNotCompared(t *testing.T) {
	const mixed = "version: v1alpha1\nmachine:\n  kubelet:\n    extraConfig:\n      evictionHard:\n        TRUE: 100Mi\n        \"true\": 200Mi\n"
	want(t, Equivalent(plain(t, mixed), plain(t, mixed)), VerdictCannotDecide, ReasonNotComposed)
	other := strings.Replace(mixed, "TRUE", "other", 1)
	want(t, Equivalent(plain(t, other), plain(t, other)), VerdictSame, "")
}

func TestEquivalentNotComposed(t *testing.T) {
	ok := side(t, eqBase)
	want(t, Equivalent(ok, side(t, "version: v1alpha1\nmachine:\n  type: worker\n  token: !bwref token\n  nosuch: 1\n")),
		VerdictCannotDecide, ReasonNotComposed)
	two := "apiVersion: v1alpha1\nkind: KmsgLogConfig\nname: remote\nurl: tcp://10.0.0.1:514\n"
	want(t, Equivalent(plain(t, two+"---\n"+two), plain(t, two)), VerdictCannotDecide, ReasonNotComposed)
	missing := side(t, eqBase)
	missing.Keys = nil
	want(t, Equivalent(ok, missing), VerdictCannotDecide, ReasonNotComposed)
}

// docNode is the first document of a plain side, composed, for a test that reads its nodes.
func (s EquivalenceSide) docNode(t *testing.T) *yaml.Node {
	t.Helper()
	p, reason := (&standIns{by: map[standInIdentity]string{}}).prepare(s)
	if reason != "" {
		t.Fatal(reason)
	}
	m, err := Compose(p.base, p.fragments)
	if err != nil {
		t.Fatal(err)
	}
	var n yaml.Node
	if err := yaml.Unmarshal(m.bytes(), &n); err != nil {
		t.Fatal(err)
	}
	at := n.Content[0]
	for _, k := range []string{"machine", "kubelet", "extraConfig", "evictionHard"} {
		if at = members(at)[k]; at == nil {
			t.Fatalf("no %s in the composed document", k)
		}
	}
	return at
}

// A side whose layers set a key that a node of its contract merges otherwise than this library is not
// decided: composed here, it is not what the release holds (ginsys/bronzeward#1212). The library here is
// of the contract's own minor and only its version is stood in for, so what is shown is where the check
// answers; the wrong "same" it prevents needs the newer library's own merge.
func TestEquivalentKeysTheNodeMergesOtherwise(t *testing.T) {
	const head = "version: v1alpha1\nmachine:\n  type: worker\n---\n"
	refused := map[string]bool{}
	for _, m := range measuredPairs(t) {
		both := plain(t, head+m.base, m.patch)
		both.Contract = mergeContract
		newerLibrary(t, "v1.14.9")
		if e := Equivalent(both, both); e.Verdict != VerdictSame {
			t.Fatalf("%s, control, the library of the contract's own minor: %+v", m.name, e)
		}
		newerLibrary(t, "v1.15.0")
		if m.differs() {
			_, id, _ := strings.Cut(m.name, " ")
			kind, _, _ := strings.Cut(id, "/")
			refused[kind] = true
			want(t, Equivalent(both, both), VerdictCannotDecide, ReasonNotComposed)
			// The control: without the check the side is compared as any other.
			want(t, equivalent(both, both, equivalenceRules{anyMerge: true}), VerdictSame, "")
		} else if e := Equivalent(both, both); e.Verdict != VerdictSame {
			t.Errorf("%s: both libraries keep the same, and it is not decided: %+v", m.name, e)
		}
		other := both
		other.Contract = "v1.15"
		if e := Equivalent(other, other); e.Verdict != VerdictSame {
			t.Errorf("%s: a node of the library's own minor: %+v", m.name, e)
		}
	}
	if len(refused) != 6 {
		t.Errorf("not decided for the kinds %v, want the container and the five volume kinds", refused)
	}

	// Either side alone, in either place. The two are the cases a check of the new release at publication
	// misses: the Applied one sets the key twice and the new one once, and the reverse, already published.
	doc := func(arg string) string { return strings.Replace(webArgs, "--a", arg, 1) }
	once, twice := plain(t, head+webOther, doc("--b")), plain(t, head+doc("--a"), doc("--b"))
	once.Contract, twice.Contract = mergeContract, mergeContract
	newerLibrary(t, "v1.15.0")
	want(t, Equivalent(twice, once), VerdictCannotDecide, ReasonNotComposed)
	want(t, Equivalent(once, twice), VerdictCannotDecide, ReasonNotComposed)
	want(t, Equivalent(once, once), VerdictSame, "")
	// Without the check this build's library answers same both times, which is wrong: a node of the
	// contract keeps both values of the side that sets the key twice.
	want(t, equivalent(twice, once, equivalenceRules{anyMerge: true}), VerdictSame, "")
	want(t, equivalent(once, twice, equivalenceRules{anyMerge: true}), VerdictSame, "")
}
