package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// helpFiles hold help, the reference and completion: their command lines are the command set's own wording,
// not a command printed for this run.
var helpFiles = []string{"commandtable.go", "completion.go", "reference.go"}

// notPrinted are phrases the rules below match that print no command to run, each with its reason.
var notPrinted = map[string]string{
	"no context selected: add one with bronzewardctl context add": "there is no context to name",
	"bronzewardctl %s, needs API revision":                        "the version line",
	"Next: recovery account, or recovery resolve if":              "names two verbs, without their arguments",
	"run bronzewardctl proposal accept again":                     "names the verb to repeat; the line to run follows",
	"bronzewardctl --context ":                                    "the helper that writes the context",
	"Enter recovery first: %s":                                    "qualified where it is filled",
	`"Adopt these machines" and bronzewardctl apply`:              "names the ways a plan is made, in the sentence the console shows word for word",
	"help %s: %v": "an error's prefix",
	"GET /api/v1/plans/%s shows state %s, approval %s, apply %s": "a read's result",
}

// commandRules give the forms of a command written out in a literal. A literal under next, Command or a
// write's Check is named by the context there.
func commandRules() []*regexp.Regexp {
	var all, leaves, first []string
	for _, c := range cmdTable {
		first = append(first, strings.Fields(c.path)[0])
		if slices.ContainsFunc(cmdTable, func(o cmdEntry) bool { return strings.HasPrefix(o.path, c.path+" ") }) {
			continue
		}
		all = append(all, regexp.QuoteMeta(c.path))
		// A one-word command that takes nothing, such as status, is a plain word in the middle of prose.
		if c.synopsis != c.path || strings.Contains(c.path, " ") {
			leaves = append(leaves, regexp.QuoteMeta(c.path))
		}
	}
	const flag = `(?: --[a-z-]+)`
	leaf := `(?:` + strings.Join(leaves, "|") + `)` + flag + `*`
	led := `(?:` + strings.Join(all, "|") + `)` + flag + `*` // a command the sentence leads to
	return []*regexp.Regexp{
		// the program's name before a command, or before a global flag of one
		regexp.MustCompile(`bronzewardctl (?:-|(?:` + strings.Join(first, "|") + `)\b)`),
		// a command that an argument follows
		regexp.MustCompile(`(?:^|[\s(])` + leaf + `(?: $| %)`),
		// a command that ends a sentence which leads to it
		regexp.MustCompile(`(?:with|:|[Rr]un) ` + led + `\.?\n*$`),
		// a command named as the next thing to do, whatever follows it
		regexp.MustCompile(`[Nn]ext: ` + led + `\b`),
		// a command said to show what the sentence sends the person to read
		regexp.MustCompile(`(?:^|[\s(])` + leaf + ` (?:shows|reads|lists) (?:it|its|them|whether)\b`),
		// the program's name before a command put together at run time
		regexp.MustCompile(`bronzewardctl %`),
	}
}

func printsCommand(rules []*regexp.Regexp, s string) bool {
	for phrase := range notPrinted {
		s = strings.ReplaceAll(s, phrase, "")
	}
	return slices.ContainsFunc(rules, func(r *regexp.Regexp) bool { return r.MatchString(s) })
}

// Every command the client prints names the context the run selected: a literal that writes one out passes it
// through next or Command, or is a write's Check, which Send names.
func TestNoCommandPrintedWithoutContext(t *testing.T) {
	rules := commandRules()
	var files []string
	for _, dir := range []string{".", "../../internal/client"} {
		found, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(found) == 0 {
			t.Fatalf("no source in %s: %v", dir, err)
		}
		files = append(files, found...)
	}
	fset := token.NewFileSet()
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") || slices.Contains(helpFiles, filepath.Base(path)) {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				var name string
				switch fun := x.Fun.(type) {
				case *ast.Ident:
					name = fun.Name
				case *ast.SelectorExpr:
					name = fun.Sel.Name
				}
				return name != "next" && name != "Command"
			case *ast.KeyValueExpr:
				k, ok := x.Key.(*ast.Ident)
				return !ok || k.Name != "Check"
			case *ast.AssignStmt:
				s, ok := x.Lhs[0].(*ast.SelectorExpr)
				return !ok || s.Sel.Name != "Check"
			case *ast.BasicLit:
				if x.Kind != token.STRING {
					return true
				}
				if s, err := strconv.Unquote(x.Value); err == nil && printsCommand(rules, s) {
					t.Errorf("%s: %q prints a command that does not name the context", fset.Position(x.Pos()), s)
				}
			}
			return true
		})
	}
}

// The rules catch each form, and leave a verb's own name alone.
func TestCommandRules(t *testing.T) {
	rules := commandRules()
	for _, s := range []string{
		"read it: bronzewardctl plan show ",
		"plan apply ",
		"open it with plan show %s",
		"Follow it with: operation list",
		"Next: recovery mark ",
		"plan list --machine ",
		"Next: recovery status names the next step of each scope.",
		"bronzewardctl %s show %s\n",
		"bronzewardctl -o json operation list",
		"Run operation list",
		"Read it again with: status",
		"Read it again with: status\n",
		"act list --all shows whether a file was handed out",
	} {
		if !printsCommand(rules, s) {
			t.Errorf("not caught: %q", s)
		}
	}
	for _, s := range []string{
		"plan apply",
		"approve --start prints lines and asks a question",
		"this bronzewardctl needs revision %d or later",
		"bronzewardctl: ",
		"the plan %s is revoked",
	} {
		if printsCommand(rules, s) {
			t.Errorf("caught, and prints no command: %q", s)
		}
	}
}
