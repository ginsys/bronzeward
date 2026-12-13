package compile

import (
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
// today, so a change to redaction or to publication fails here and has to restate the limit
// (compilation.md §8.4).
func TestRedactionOracle(t *testing.T) {
	base := source(t, string(generatedBase(t)), ingest.Declarations{}, nil)
	// try compiles the base with a fragment that resolves secret at one annotation and writes the
	// author's literals beside it, one annotation each.
	try := func(t *testing.T, secret string, literals ...string) (Compiled, error) {
		t.Helper()
		var b strings.Builder
		b.WriteString("machine:\n  nodeAnnotations:\n    ref: !bwref app/str\n")
		for i, l := range literals {
			fmt.Fprintf(&b, "    g%d: %q\n", i, l)
		}
		frag := source(t, b.String(), strRef("app/str"),
			map[string]provider.Value{"app/str": value(t, provider.KindString, secret)})
		return Compile(Input{Base: base, Fragments: []Source{frag}, Mode: ModeMetal})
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
	shown := func(t *testing.T, c Compiled, lines ...string) {
		t.Helper()
		out, err := c.Redacted()
		if err != nil {
			t.Fatal(err)
		}
		for l := range strings.SplitSeq(out, "\n") {
			if s := strings.TrimSpace(l); strings.HasPrefix(s, "g") && len(s) > 1 && s[1] >= '0' && s[1] <= '9' {
				t.Log("observed:", s)
			}
		}
		for _, want := range lines {
			if !strings.Contains(out, want) {
				t.Errorf("the redacted configuration lacks %q", want)
			}
		}
	}

	// Which short secrets exist: ingestion extracts a marked value of any length, here two bytes.
	t.Run("ingestion extracts a short marked value", func(t *testing.T) {
		s := source(t, "machine:\n  nodeAnnotations:\n    k: q7\n", ingest.Declarations{}, nil, "doc[0]/machine/nodeAnnotations/k")
		var got []any
		for _, v := range s.Values {
			x, err := v.Decode()
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, x)
		}
		t.Log("observed: extracted values:", got)
		if len(got) != 1 || got[0] != "q7" {
			t.Errorf("want the one value q7, got %v", got)
		}
	})

	// S1: below the six-byte floor nothing refuses, and the review marks the guess that equals the
	// secret and shows the others.
	t.Run("review mark confirms a short guess", func(t *testing.T) {
		c, err := try(t, "q7-", "q6-", "q7-", "q8-")
		if err != nil {
			t.Fatal(err)
		}
		shown(t, c, "g0: q6-", "g1: <redacted:value>", "g2: q8-")
	})

	// S2: from six bytes, publication refuses a literal that contains the secret and names every
	// path that does, so one compilation tests many guesses.
	t.Run("copy refusal names the guesses that hit", func(t *testing.T) {
		if _, err := try(t, "synth-7", "synth-1", "synth-2"); err != nil {
			t.Fatal("control: wrong guesses were refused:", err)
		}
		_, err := try(t, "synth-7", "synth-1", "synth-7", "synth-2", "synth-5 synth-7 synth-9")
		e := refusal(t, err)
		want := []string{"doc[0]/machine/nodeAnnotations/g1", "doc[0]/machine/nodeAnnotations/g3"}
		if e.Rule != RuleCopy || !slices.Equal(e.Paths, want) {
			t.Errorf("want %s at %v, got %s at %v", RuleCopy, want, e.Rule, e.Paths)
		}
	})

	// S3: a validation message quotes an authored literal, but the output check comes first, so a
	// literal holding the secret is refused as a copy and draws no marked message.
	t.Run("validation message adds nothing to the copy refusal", func(t *testing.T) {
		for _, c := range []struct {
			literal string
			rule    Rule
		}{{"synth-1 !", RuleInvalid}, {"synth-7 !", RuleCopy}} {
			frag := source(t, fmt.Sprintf("machine:\n  nodeLabels:\n    g: %q\n  nodeAnnotations:\n    ref: !bwref app/str\n", c.literal),
				strRef("app/str"), map[string]provider.Value{"app/str": value(t, provider.KindString, "synth-7")})
			_, err := Compile(Input{Base: base, Fragments: []Source{frag}, Mode: ModeMetal})
			if e := refusal(t, err); e.Rule != c.rule {
				t.Errorf("literal %q: want %s, got %s", c.literal, c.rule, e.Rule)
			}
		}
	})

	// S4: a literal equal to the secret's shape stand-in (compilation.md §8.1) is refused as a
	// fidelity failure, whatever the secret's characters are: it confirms a length and the class of
	// each byte.
	t.Run("stand-in refusal confirms a short shape", func(t *testing.T) {
		if _, err := try(t, "q7-K", "x0-x", "x0-Xx"); err != nil {
			t.Fatal("control: wrong shapes were refused:", err)
		}
		_, err := try(t, "q7-K", "x0-X")
		e := refusal(t, err)
		if e.Rule != RuleFidelity || !slices.Equal(e.Paths, []string{"doc[0]/machine/nodeAnnotations/g0"}) {
			t.Errorf("want %s at g0, got %s at %v", RuleFidelity, e.Rule, e.Paths)
		}
	})

	// S4, long form: a stand-in of five bytes or more starts with zq and an occurrence number, and
	// a literal is matched by containment, so one literal can try every number. What is confirmed
	// is the length and the shape from the sixth byte on.
	t.Run("stand-in refusal confirms a long tail shape", func(t *testing.T) {
		every := func(tail string) string {
			var s []string
			for i := range 100 {
				s = append(s, fmt.Sprintf("zq%03d%s", i, tail))
			}
			return strings.Join(s, " ")
		}
		if _, err := try(t, "synth-7", every("-x")); err != nil {
			t.Fatal("control: a wrong tail shape was refused:", err)
		}
		_, err := try(t, "synth-7", every("-0"))
		if e := refusal(t, err); e.Rule != RuleFidelity {
			t.Errorf("want %s, got %s", RuleFidelity, e.Rule)
		}
	})
}
