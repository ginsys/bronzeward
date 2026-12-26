package config

import (
	"errors"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The parser's three messages on one node, and what each quotes of the file: a value, which can hold line
// breaks and backticks, with its tag; a key; a key.
var (
	wrongType = regexp.MustCompile(`(?s)^(line \d+: cannot unmarshal )(\S+).* (into \S+)$`)
	wrongKey  = regexp.MustCompile(`(?s)^(line \d+: )field (.*) ((?:not found|already set) in type \S+)$`)
	givenKey  = regexp.MustCompile(`(?s)^(line \d+: )mapping key "(.*)" (already defined at line \d+)$`)
	onLine    = regexp.MustCompile(`^line \d+: `)
	coreTag   = regexp.MustCompile(`^!![a-z]+$`)
	fieldName = regexp.MustCompile(`^[A-Za-z_]{1,32}$`)
	// quoted is from the first quote of any other message to its last; the parser's own words quote
	// punctuation only, as in: did not find expected ',' or ']'.
	quoted      = regexp.MustCompile("(?s)['\"`].*['\"`]")
	punctuation = regexp.MustCompile(`^'[[:punct:]]+'( or '[[:punct:]]+')*$`)
)

// withoutValues is a YAML error of the configuration file with its line, type and field and without a
// value of the file: a connection string or a password can stand where another value belongs, and the
// error goes to a terminal and a log.
func withoutValues(err error) error {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return errors.New(quoted.ReplaceAllStringFunc(err.Error(), func(s string) string {
			if punctuation.MatchString(s) {
				return s
			}
			return "(a value)"
		}))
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
