package compile

import (
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// What an author learns about a resolved secret from text they wrote themselves
// (ginsys/bronzeward#1367). Every value here is synthetic. Each case records what the compiler does
// today, so a change to what it redacts or refuses fails here and has to restate the limit
// (compilation.md §8.4). Publication itself is not exercised.
func TestRedactionOracle(t *testing.T) {
	base := source(t, string(generatedBase(t)), ingest.Declarations{}, nil)
	// compileWith compiles the base with one fragment that references app/str, which holds secret.
	compileWith := func(t *testing.T, secret, fragment string) (Compiled, error) {
		t.Helper()
		frag := source(t, fragment, strRef("app/str"),
			map[string]provider.Value{"app/str": value(t, provider.KindString, secret)})
		return Compile(Input{Base: base, Fragments: []Source{frag}, Mode: ModeMetal, Contract: testContract})
	}
	// try writes the author's literals beside the reference, one annotation each.
	try := func(t *testing.T, secret string, literals ...string) (Compiled, error) {
		t.Helper()
		var b strings.Builder
		b.WriteString("machine:\n  nodeAnnotations:\n    ref: !bwref app/str\n")
		for i, l := range literals {
			fmt.Fprintf(&b, "    g%d: %q\n", i, l)
		}
		return compileWith(t, secret, b.String())
	}
	refusal := func(t *testing.T, err error) *Error {
		t.Helper()
		var e *Error
		if !errors.As(err, &e) {
			t.Fatalf("want a refusal, got %v", err)
		}
		t.Log("observed:", e)
		return e
	}
	refusedAt := func(t *testing.T, err error, rule Rule, paths ...string) {
		t.Helper()
		if e := refusal(t, err); e.Rule != rule || !slices.Equal(e.Paths, paths) {
			t.Errorf("want %s at %v, got %s at %v", rule, paths, e.Rule, e.Paths)
		}
	}
	// shown compares the review's line of each literal, whole.
	shown := func(t *testing.T, c Compiled, err error, lines ...string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.Redacted()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for l := range strings.SplitSeq(out, "\n") {
			if s := strings.TrimSpace(l); len(s) > 1 && s[0] == 'g' && s[1] >= '0' && s[1] <= '9' {
				got = append(got, s)
			}
		}
		t.Log("observed:", strings.Join(got, "; "))
		if !slices.Equal(got, lines) {
			t.Errorf("want the lines %q, got %q", lines, got)
		}
	}
	const at = "doc[0]/machine/nodeAnnotations/"

	// Which short secrets exist: ingestion extracts a marked value of any length, here one byte.
	t.Run("ingestion extracts a short marked value", func(t *testing.T) {
		s := source(t, "machine:\n  nodeAnnotations:\n    k: q\n", ingest.Declarations{}, nil, "doc[0]/machine/nodeAnnotations/k")
		var got []any
		for _, v := range s.Values {
			x, err := v.Decode()
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, x)
		}
		t.Log("observed: extracted values:", got)
		if len(got) != 1 || got[0] != "q" {
			t.Errorf("want the one value q, got %v", got)
		}
	})

	// Below the six-byte floor the output check refuses nothing, and the review marks the guess that
	// equals the secret and shows the others.
	t.Run("review mark confirms a short guess", func(t *testing.T) {
		c, err := try(t, "q7-", "q6-", "q7-", "q8-")
		shown(t, c, err, "g0: q6-", "g1: <redacted:value>", "g2: q8-")
	})

	// The review also looks for a string value's base64 encoding, which the output check does only
	// where the reference declares it, so an encoded guess of a plain string value of any length
	// that holds no other form passes that check and is marked.
	t.Run("review mark confirms an encoded guess of a long value", func(t *testing.T) {
		enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
		c, err := try(t, "synth-7", enc("synth-6"), enc("synth-7"))
		shown(t, c, err, "g0: "+enc("synth-6"), "g1: <redacted:value>")
	})

	// The output check starts at six bytes.
	t.Run("copy refusal starts at six bytes", func(t *testing.T) {
		c, err := try(t, "synt5", "synt5")
		shown(t, c, err, "g0: <redacted:value>")
		_, err = try(t, "synth6", "synth6")
		refusedAt(t, err, RuleCopy, at+"g0")
	})

	// From six bytes, a literal that contains the secret is refused and every path that does is
	// named, so one compilation tests many guesses.
	t.Run("copy refusal names the guesses that hit", func(t *testing.T) {
		if _, err := try(t, "synth-7", "synth-1", "synth-2"); err != nil {
			t.Fatal("control: wrong guesses were refused:", err)
		}
		_, err := try(t, "synth-7", "synth-1", "synth-7", "synth-2", "synth-5 synth-7 synth-9")
		refusedAt(t, err, RuleCopy, at+"g1", at+"g3")
	})

	// A refusal's paths are redacted, so a key equal to a value of any length is written
	// <redacted> where another key is written as it stands.
	t.Run("refusal path confirms a key", func(t *testing.T) {
		for key, want := range map[string]string{"q7-": at + "<redacted>", "q6-": at + "q6-"} {
			// The literal x0- is the stand-in of q7-, which draws a refusal that names the path.
			_, err := compileWith(t, "q7-", fmt.Sprintf("machine:\n  nodeAnnotations:\n    ref: !bwref app/str\n    %q: x0-\n", key))
			refusedAt(t, err, RuleFidelity, want)
		}
	})

	// A value spelled across a key and its value is no leaf's copy, and the rendered review holds
	// it, so no review is produced.
	t.Run("withheld review confirms a value spelled across a key", func(t *testing.T) {
		for _, c := range []struct {
			val      string
			withheld bool
		}{{"7y", false}, {"7x", true}} {
			got, err := compileWith(t, "synth: 7x", "machine:\n  nodeAnnotations:\n    ref: !bwref app/str\n    synth: "+c.val+"\n")
			if err != nil {
				t.Fatal(err)
			}
			out, err := got.Redacted()
			t.Log("observed: review error:", err)
			if c.withheld && (!errors.Is(err, errRedactSurvive) || out != "") {
				t.Errorf("synth: %s: want no review, got %d bytes and %v", c.val, len(out), err)
			}
			if !c.withheld && (err != nil || out == "") {
				t.Errorf("synth: %s: want a review, got %d bytes and %v", c.val, len(out), err)
			}
		}
	})

	// A validation message quotes an authored literal, but the output check comes first, so a
	// literal holding the secret is refused as a copy and draws no message.
	t.Run("validation message adds nothing to the copy refusal", func(t *testing.T) {
		for _, c := range []struct {
			literal string
			rule    Rule
			quoted  bool
		}{{"synth-1 !", RuleInvalid, true}, {"synth-7 !", RuleCopy, false}} {
			_, err := compileWith(t, "synth-7", fmt.Sprintf("machine:\n  nodeLabels:\n    g: %q\n  nodeAnnotations:\n    ref: !bwref app/str\n", c.literal))
			e := refusal(t, err)
			if e.Rule != c.rule || strings.Contains(e.Message, c.literal) != c.quoted || !c.quoted && e.Message != "" {
				t.Errorf("literal %q: want %s quoted %v, got %s with message %q", c.literal, c.rule, c.quoted, e.Rule, e.Message)
			}
		}
	})

	// A literal equal to the secret's shape stand-in (compilation.md §8.1) is refused as a
	// fidelity failure.
	t.Run("stand-in refusal confirms a short shape", func(t *testing.T) {
		if _, err := try(t, "q7-K", "x0-x", "x0-Xx"); err != nil {
			t.Fatal("control: wrong shapes were refused:", err)
		}
		_, err := try(t, "q7-K", "x0-X")
		refusedAt(t, err, RuleFidelity, at+"g0")
	})

	// A stand-in of five bytes or more starts with zq and an occurrence number below 1000, and a
	// literal is matched by containment, so one literal can try every number. What is confirmed is
	// the shape from the sixth byte on.
	t.Run("stand-in refusal confirms a long tail shape", func(t *testing.T) {
		every := func(tail string) string {
			var s []string
			for i := range 1000 {
				s = append(s, fmt.Sprintf("zq%03d%s", i, tail))
			}
			return strings.Join(s, " ")
		}
		for _, tail := range []string{"-x", "-"} {
			if _, err := try(t, "synth-7", every(tail)); err != nil {
				t.Fatalf("control: the tail %q was refused: %v", tail, err)
			}
		}
		_, err := try(t, "synth-7", every("-0"))
		refusedAt(t, err, RuleFidelity, at+"g0")
	})

	// ownStandIn reports the trace pass's refusal of a value that equals its own stand-in.
	ownStandIn := func(t *testing.T, err error) {
		t.Helper()
		var r *ingest.Refusal
		if !errors.As(err, &r) || r.Rule != ingest.RuleTraceIndistinct {
			t.Fatalf("want %s, got %v", ingest.RuleTraceIndistinct, err)
		}
		t.Log("observed:", err)
	}

	// A value that is its own stand-in is refused with no literal at all, which tells that it is
	// made of x, X, 0 and other bytes the stand-in keeps.
	t.Run("value equal to its stand-in is refused", func(t *testing.T) {
		_, err := try(t, "x0-")
		ownStandIn(t, err)
	})

	// An integer's stand-in is 61000 plus its occurrence number, so publication refuses the one
	// integer value that equals it.
	t.Run("integer equal to its stand-in is refused", func(t *testing.T) {
		var refused []int
		for n := 61000; n < 61100; n++ {
			frag := source(t, "machine:\n  features:\n    kubePrism:\n      port: !bwref app/int\n",
				refs(map[string]ingest.Reference{"app/int": ref(provider.KindInteger)}),
				map[string]provider.Value{"app/int": value(t, provider.KindInteger, n)})
			_, err := Compile(Input{Base: base, Fragments: []Source{frag}, Mode: ModeMetal, Contract: testContract})
			if err != nil {
				ownStandIn(t, err)
				refused = append(refused, n)
			}
		}
		t.Log("observed: refused integers:", refused)
		// The port is occurrence 9, after the generated base's schema secrets.
		if !slices.Equal(refused, []int{61009}) {
			t.Errorf("want only 61009 refused, got %v", refused)
		}
	})
}
