package config

import (
	"errors"
	"io"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The parser's three messages on one node, and what each quotes of the file: a value, which can hold line
// breaks and backticks, with its tag; a key; a key.
var (
	wrongType = regexp.MustCompile("(?s)^(line \\d+: cannot unmarshal )(.*?)(?: `.*)? (into \\S+)$")
	wrongKey  = regexp.MustCompile(`(?s)^(line \d+: )field (.*) ((?:not found|already set) in type \S+)$`)
	givenKey  = regexp.MustCompile(`(?s)^(line \d+: )mapping key "(.*)" (already defined at line \d+)$`)
	onLine    = regexp.MustCompile(`^(yaml: )?line \d+: `)
	coreTag   = regexp.MustCompile(`^!!(str|int|float|bool|null|timestamp|binary|seq|map|merge)$`)
	fieldName = regexp.MustCompile(`^[A-Za-z_]{1,32}$`) // longer than any field of the file
	// fixed is a message that the parser writes from its own words alone, as in: did not find expected ',' or ']'.
	fixed = regexp.MustCompile(`^yaml: (line \d+: )?(block sequence entries|control characters|could not find|did not find|` +
		`document contains|exceeded max depth|found|map merge requires|mapping (keys|values) are) `)
)

// Every other message quotes the file and gives no line, so these say what to look for instead.
var quoting = []struct{ start, words string }{
	{"yaml: unknown anchor ", "a value that begins with * is an alias, and no anchor has its name; put plain text in quotes"},
	{"yaml: cannot decode ", "a value does not fit the !! tag in front of it"},
	{"yaml: !!binary value ", "a value with the tag !!binary is no valid base64"},
	{"yaml: anchor ", "an anchor's value contains an alias of itself"},
	{"yaml: runtime error: hash of unhashable type", "a list or a mapping stands where a key belongs"},
	{"yaml: invalid map key", "a list or a mapping stands where a key belongs"},
}

// withoutValues is a YAML error of the configuration file with its line, type and field and without a
// value of the file: a connection string or a password can stand where another value belongs, and the
// error goes to a terminal and a log.
func withoutValues(err error) error {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		if errors.Is(err, io.EOF) || fixed.MatchString(err.Error()) { // the end of an empty file
			return err
		}
		for _, q := range quoting {
			if strings.HasPrefix(err.Error(), q.start) {
				return errors.New("yaml: " + q.words)
			}
		}
		where := onLine.FindString(err.Error())
		if where == "" {
			where = "yaml: "
		}
		return errors.New(where + "the file cannot be read, and the parser's message is not shown because it can quote the file")
	}
	lines := make([]string, len(te.Errors))
	for i, e := range te.Errors {
		if m := wrongType.FindStringSubmatch(e); m != nil {
			if !coreTag.MatchString(m[2]) {
				m[2] = "a value"
			}
			lines[i] = m[1] + m[2] + " " + m[3]
		} else if m := wrongKey.FindStringSubmatch(e); m != nil {
			lines[i] = m[1] + field(m[2]) + " " + m[3]
		} else if m := givenKey.FindStringSubmatch(e); m != nil {
			lines[i] = m[1] + field(m[2]) + " " + m[3]
		} else {
			lines[i] = onLine.FindString(e) + "a value cannot be read"
		}
	}
	return errors.New("yaml: unmarshal errors:\n  " + strings.Join(lines, "\n  "))
}

// field names a key that can be a mistyped field name, and no other: a value can stand where a key belongs.
func field(name string) string {
	if fieldName.MatchString(name) {
		return "field " + name
	}
	return "a field"
}
