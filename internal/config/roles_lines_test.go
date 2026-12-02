package config

import (
	"strings"
	"testing"
)

// The source-position check reads the file by lines, so the file may hold no line break that yaml.v3
// counts and a line split does not: only \n and \r\n end a line, and no BOM begins one. Such a source
// is refused by Load whatever it says and wherever the character sits (R6-F1). The characters are
// built from their code points, never written out.

const goodBlock = "\n    warden: [{group: g, installation: true}]\n"

var (
	nel, ls, ps, bom = string(rune(0x85)), string(rune(0x2028)), string(rune(0x2029)), string(rune(0xfeff))
	nbsp, han        = string(rune(0xa0)), string(rune(0x6f22))
)

// withBreak is a configuration whose text holds s at one of several places.
func withBreak(s string) map[string]string {
	cfg := func(head, roles, tail string) string {
		return "listen: :1" + head + "\ndatabase: {dsn: x}\n" + execBlock +
			"auth:\n  oidc:\n    issuer: https://idp.example.test\n    audience: bronzeward\n  roles:" + roles + tail
	}
	return map[string]string{
		"before the roles block":   cfg(s+" #x", goodBlock, ""),
		"in a comment":             cfg("", "\n    # a"+s+"b\n    warden: [{group: g, installation: true}]\n", ""),
		"inside a value":           cfg("", "\n    warden: [{group: \"a"+s+"b\", installation: true}]\n", ""),
		"in the entry itself":      cfg("", "\n    warden: [{group: g,"+s+"installation: true}]\n", ""),
		"after the roles":          cfg("", goodBlock, "  deniedSubjects: []"+s+" #x\n"),
		"at the end of the file":   cfg("", goodBlock, "") + s,
		"at the start of the file": s + cfg("", goodBlock, ""),
	}
}

func TestSourceLineBreaksAreRefused(t *testing.T) {
	for _, c := range []struct{ name, s, want string }{
		{"a lone carriage return", "\r", "line break"}, {"NEL", nel, "line break"}, {"LS", ls, "line break"},
		{"PS", ps, "line break"}, {"a BOM", bom, "byte order mark"},
	} {
		for where, src := range withBreak(c.s) {
			if _, err := Load(strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s %s: %v; want a refusal naming the %s", c.name, where, err, c.want)
			}
		}
	}
}

// R6-F1's exact shape: a lone carriage return before the roles block and a comment that mirrors the
// entry, so that a node's line points into the comment.
func TestSourceLoneCarriageReturnTwin(t *testing.T) {
	twin := "\r    warden: [{group: g, installation: ! true}]\n#   warden: [{group: g, installation: t true}]\n"
	if r, err := rolesAt(twin); err == nil || !strings.Contains(err.Error(), "line break") {
		t.Errorf("the twin loaded as %+v, %v; want a refusal naming the line break", r.Warden, err)
	}
	if _, err := rolesAt("\r    warden: [{group: g, installation: true}]\n"); err == nil {
		t.Error("a lone carriage return before the block loaded")
	}
}

// What stays readable: \n, \r\n, a mixture of both, and any other character.
func TestSourceLineEndsStillLoad(t *testing.T) {
	for name, block := range map[string]string{
		"LF": goodBlock, "CRLF": "\r\n    warden: [{group: g, installation: true}]\r\n",
		"mixed":            "\r\n    warden:\n      - group: g\r\n        installation: true\n",
		"non-ASCII, a tab": "\n    # " + nbsp + "\t" + han + "\n    warden: [{group: g, installation: true}]\n",
	} {
		if r, err := rolesAt(block); err != nil || len(r.Warden) != 1 || !r.Warden[0].Installation {
			t.Errorf("%s: %+v, %v; want warden g on the installation", name, r.Warden, err)
		}
	}
}

// Columns are counted in characters: text before a node on its line, multi-byte or not, moves neither a
// good entry out of the check nor a hidden tag into it.
func TestSourceMultiByteColumns(t *testing.T) {
	for _, g := range []string{"g", han, "a" + han + nbsp + "b"} {
		if r, err := rolesAt("\n    warden: [{group: \"" + g + "\", installation: true}]\n"); err != nil || len(r.Warden) != 1 || r.Warden[0].Group != g {
			t.Errorf("group %q: %+v, %v; want it read as written", g, r.Warden, err)
		}
		if r, err := rolesAt("\n    warden: [{group: \"" + g + "\", installation: ! true}]\n"); err == nil {
			t.Errorf("group %q with a bare tag loaded as %+v", g, r.Warden)
		}
	}
}

// R6-F2: a null block is empty roles only when it is empty or a null spelling yaml reads with no
// tag; anything else is a block that disabled the mapping silently.
func TestNullRolesBlocks(t *testing.T) {
	for _, block := range []string{"", " ~", " null", " Null", " NULL", " # nothing\n"} {
		if r, err := rolesAt(block + "\n"); err != nil || r.Warden != nil {
			t.Errorf("roles:%q: %+v, %v; want empty roles", block, r.Warden, err)
		}
	}
	for _, block := range []string{
		" !!null bogus", " !!null", " !!null ~", " ! ~", " &a ~", " &a", " bogus", " 1", " true", " \"\"", " |\n    x\n", " [g]",
	} {
		if r, err := rolesAt(block + "\n"); err == nil {
			t.Errorf("roles:%q loaded as %+v; want a refusal", block, r)
		}
	}
}
