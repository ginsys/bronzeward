package config

import (
	"strings"
	"testing"
	"unicode/utf16"
)

// The source-position check indexes the file as UTF-8 text. yaml.v3 also reads UTF-16 when the file
// begins with a byte order mark, and then a node's column counts UTF-16 characters while the check
// counts the bytes' runes, so a crafted file could make the check confirm a bare tag it cannot see
// (R7-F1). Load refuses every input that is not UTF-8, before any parse. R7-F2: a bare tag written
// in front of an empty value is refused too.

// utf16Of encodes s as UTF-16, big or little endian, with or without a byte order mark.
func utf16Of(s string, bigEndian, withBOM bool) []byte {
	units := utf16.Encode([]rune(s))
	if withBOM {
		units = append([]uint16{0xfeff}, units...)
	}
	var out []byte
	for _, u := range units {
		if bigEndian {
			out = append(out, byte(u>>8), byte(u))
		} else {
			out = append(out, byte(u), byte(u>>8))
		}
	}
	return out
}

// paddedExploit is one line of YAML in which every node of auth.roles sits at a column whose raw
// index, read as the bytes of a UTF-16LE file with its byte order mark, holds the character the
// check expects: a pad inside the audience value holds those characters. The entry's flag is
// `installation: ! true`: the bare tag is not kept in the parsed tree.
func paddedExploit() string {
	const head = `{listen: ":1", database: {dsn: x}, execution: {maxTransportDeadline: 5m}, auth: {oidc: {issuer: "https://idp.example.test", audience: "`
	parts := []struct {
		text string
		want rune // the character the check expects at the node, 0 for text that is no node
	}{
		{`"}, roles: `, 0}, {`{`, '{'}, {`warden`, 'w'}, {`: `, 0}, {`[`, '['}, {`{`, '{'}, {`group`, 'g'}, {`: `, 0},
		{`g`, 'g'}, {`, `, 0}, {`installation`, 'i'}, {`: `, 0}, {`! true`, 't'}, {`}]}}}`, 0},
	}
	type check struct {
		off  int
		want rune
	}
	var tail strings.Builder
	var checks []check
	for _, p := range parts {
		if p.want != 0 && len(checks) > 0 && (tail.Len()-checks[0].off)%2 != 0 {
			tail.WriteString(" ") // every checked node at the same parity of column
		}
		if p.want != 0 {
			checks = append(checks, check{tail.Len(), p.want})
		}
		tail.WriteString(p.text)
	}
	h := len([]rune(head))
	n := h + 10
	if (h+n+checks[0].off)%2 != 0 { // columns are odd: the raw index of an even one is a NUL
		n++
	}
	pad := []rune(strings.Repeat("x", n))
	for _, c := range checks {
		col := h + n + c.off + 1
		pad[(col-3)/2-h] = c.want
	}
	return head + string(pad) + tail.String()
}

func TestUTF16IsRefused(t *testing.T) {
	for name, text := range map[string]string{
		"a plain configuration":    withRoles(goodBlock),
		"a bare tag":               withRoles("\n    warden: [{group: g, installation: ! true}]\n"),
		"the padded one-line file": paddedExploit(),
	} {
		for enc, b := range map[string][]byte{
			"UTF-16LE with a BOM":    utf16Of(text, false, true),
			"UTF-16BE with a BOM":    utf16Of(text, true, true),
			"UTF-16LE without a BOM": utf16Of(text, false, false),
			"UTF-16BE without a BOM": utf16Of(text, true, false),
		} {
			c, err := Load(strings.NewReader(string(b)))
			if err == nil || !strings.Contains(err.Error(), "UTF-8") {
				t.Errorf("%s as %s: %v, warden %+v; want a refusal saying the file must be UTF-8", name, enc, err, c.Auth.Roles.Warden)
			}
		}
	}
}

// Other bytes that are no UTF-8 are refused the same way, wherever they sit, and UTF-8 stays read.
func TestInvalidUTF8IsRefused(t *testing.T) {
	good := withRoles(goodBlock)
	for name, b := range map[string]string{
		"a lone continuation byte": strings.Replace(good, "bronzeward", "bronze\x80ward", 1),
		"a truncated sequence":     strings.Replace(good, "idp", "idp\xe2\x82", 1),
		"a byte that never occurs": strings.Replace(good, "listen", "\xffisten", 1),
		"a NUL byte":               strings.Replace(good, "listen", "list\x00en", 1),
		"at the end of the file":   good + "\xc3",
	} {
		if _, err := Load(strings.NewReader(b)); err == nil || !strings.Contains(err.Error(), "UTF-8") {
			t.Errorf("%s: %v; want a refusal saying the file must be UTF-8", name, err)
		}
	}
	if r, err := rolesAt(goodBlock); err != nil || len(r.Warden) != 1 || !r.Warden[0].Installation {
		t.Errorf("a UTF-8 file: %+v, %v; want it read", r.Warden, err)
	}
}

// R7-F2: yaml.v3 does not keep a bare ! tag, and an empty value has no text to confirm, so the tag
// was not seen in front of it. The node sits at the tag, whose character is not the value's.
func TestBareTagOnAnEmptyValue(t *testing.T) {
	for _, block := range []string{
		" !", " ! # nothing", "\n    warden: !\n", "\n    viewer: [{group: g, installation: true}]\n    warden: !\n",
		"\n    warden: ! \"\"\n", "\n    warden: ! ''\n", "\n    warden: [{group: g, installation: true}]\n    admin: !\n",
	} {
		if r, err := rolesAt(block + "\n"); err == nil {
			t.Errorf("roles:%q loaded as %+v; want a refusal of the bare tag", block, r)
		}
	}
	for _, block := range []string{
		"\n    warden:\n", "\n    warden:\n    viewer: [{group: g, installation: true}]\n", "\n    warden: # none\n",
	} {
		if r, err := rolesAt(block); err != nil || len(r.Warden) != 0 {
			t.Errorf("roles:%q: %+v, %v; want an empty list read as written", block, r.Warden, err)
		}
	}
}
