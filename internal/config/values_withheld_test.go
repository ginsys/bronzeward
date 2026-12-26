package config

import (
	"strings"
	"testing"
)

// A message about the configuration file names the line and the type, never a value of the file: a
// connection string or a password can stand where another value belongs.
func TestLoadErrorsHoldNoValue(t *testing.T) {
	const short, long = "s3cr3t", "postgres://bw:s3cr3t-long@db.example/bw"
	rest := "\n" + execBlock + authBlock
	for name, c := range map[string]struct{ doc, want string }{
		"a short value for a block":       {"listen: :1\ndatabase: " + short + rest, "line 2: cannot unmarshal !!str into config.Database"},
		"a connection string for a block": {"listen: :1\ndatabase: " + long + rest, "line 2: cannot unmarshal !!str into config.Database"},
		"a value with a backtick":         {"listen: :1\ndatabase: \"s3` into cr3t\"" + rest, "line 2: cannot unmarshal !!str into config.Database"},
		"a value over two lines":          {"listen: :1\ndatabase: |\n  s3\n  cr3t\n" + rest, "line 2: cannot unmarshal !!str into config.Database"},
		"a tag":                           {"listen: :1\ndatabase: !s3cr3t x" + rest, "line 2: cannot unmarshal a value into config.Database"},
		"two values":                      {"listen: [a]\ndatabase: " + short + rest, "line 2: cannot unmarshal !!str into config.Database"},
		"a connection string as a key":    {"listen: :1\ndatabase: {" + long + ": x}" + rest, "line 2: a field not found in type config.Database"},
		"a password as a key":             {"listen: :1\ndatabase: {s3cr3t: x}" + rest, "line 2: a field not found in type config.Database"},
		"a key given twice":               {"listen: :1\ndatabase: {s3cr3t: x, s3cr3t: y}" + rest, "line 2: a field already defined at line 2"},
		"an alias":                        {"listen: :1\ndatabase: {dsn: *s3cr3t}" + rest, "a value that begins with * is an alias"},
		"a number that is none":           {"listen: :1\ndatabase: {dsn: !!int " + short + "}" + rest, "a value does not fit the !! tag in front of it"},
		"an alias of punctuation":         {"listen: :1\ndatabase: {dsn: *--}" + rest, "a value that begins with * is an alias"},
		"a tag in the core namespace":     {"listen: :1\ndatabase: !!cr3t x" + rest, "line 2: cannot unmarshal a value into config.Database"},
		"a tag with a space":              {"listen: :1\ndatabase: !!str%20s3cr3t x" + rest, "line 2: cannot unmarshal a value into config.Database"},
		"a binary value":                  {"listen: :1\ndatabase: {dsn: !!binary s3cr3t-}" + rest, "a value with the tag !!binary is no valid base64"},
		"a tag that does not end":         {"listen: :1\ndatabase: {dsn: !<s3cr3t x}" + rest, "yaml: line 2: did not find the expected '>'"},
		"a tag of letters":                {"listen: :1\ndatabase: !!postg x" + rest, "line 2: cannot unmarshal a value into config.Database"},
		"a list as a key beside a merge":  {"listen: :1\ndatabase: {<<: {dsn: x}, [31337]: y}" + rest, "a list or a mapping stands where a key belongs"},
		"numbers in a key of a merge":     {"listen: :1\ndatabase: {<<: {dsn: x}, {[31337]: x}: y}" + rest, "a list or a mapping stands where a key belongs"},
		"a role":                          {"listen: :1\ndatabase: {dsn: x}\n" + execBlock + strings.Replace(authBlock, "auth:\n", "auth:\n  roles: {s3cr3t: x}\n", 1), "a field not found in type config.Roles"},
		"a key of an entry":               {withRoles("    warden:\n      - {group: g, s3cr3t: x}\n"), "a field is unknown (an entry takes"},
	} {
		_, err := Load(strings.NewReader(c.doc))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error with %q", name, err, c.want)
			continue
		}
		for _, part := range []string{"s3", "cr3t", "postg", "db.example", "--", "31337"} {
			if strings.Contains(err.Error(), part) {
				t.Errorf("%s: the error holds %q of the file: %v", name, part, err)
			}
		}
	}
	// What helps to find a mistake stays: a mistyped name, and the parser's own words.
	for doc, want := range map[string]string{
		"listen: :1\nlisten_addr: :2\n": "line 2: field listen_addr not found in type config.Config",
		"listen: :1\nlisten: :2\n":      "line 2: field listen already defined at line 1",
		"listen: [a\n":                  "did not find expected ',' or ']'",
	} {
		if _, err := Load(strings.NewReader(doc)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", doc, err, want)
		}
	}
}
