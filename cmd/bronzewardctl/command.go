package main

import (
	"flag"
	"slices"
	"strconv"
	"strings"

	"github.com/ginsys/bronzeward/internal/client"
)

// The command the outcome-unknown block prints to repeat a write (client-contracts.md §8.4 item 4) is
// the arguments as typed, with what a repeat must give by identifier put in place of what was typed.

// word is one argument as typed: a flag with its value, or a positional argument.
type word struct {
	flag   string   // the flag's name, "" for a positional argument
	tokens []string // as typed
}

// value is a flag's value, or a positional argument itself.
func (w word) value() string {
	if w.flag != "" && len(w.tokens) == 1 {
		_, v, _ := strings.Cut(w.tokens[0], "=")
		return v
	}
	return w.tokens[len(w.tokens)-1]
}

func flagWord(name, value string) word { return word{name, []string{"--" + name, value}} }

// argWord is a positional argument, after "--" where it would otherwise be read as a flag.
func argWord(value string) word {
	if len(value) > 1 && value[0] == '-' {
		return word{"", []string{"--", value}}
	}
	return word{"", []string{value}}
}

// command is one command line.
type command struct {
	global []word   // the global flags typed before the command's last word
	name   []string // the command's words
	words  []word
}

// repeatOnly are the flags the block writes itself.
var repeatOnly = []string{"idempotency-key", "expect-epoch", "expect-principal", "if-match"}

// typedWords splits args, which fs has parsed, as parse read them: flags anywhere, a flag that is not a
// boolean taking the next argument, and "--" making the one after it positional.
func typedWords(fs *flag.FlagSet, args []string) []word {
	var out []word
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			if i+1 < len(args) {
				i++
				out = append(out, word{"", []string{a, args[i]}})
			}
			continue
		case len(a) < 2 || a[0] != '-':
			out = append(out, argWord(a))
			continue
		}
		name, _, joined := strings.Cut(strings.TrimPrefix(a[1:], "-"), "=")
		w := word{name, []string{a}}
		if f := fs.Lookup(name); f != nil && !joined && i+1 < len(args) {
			if b, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !b.IsBoolFlag() {
				i++
				w.tokens = append(w.tokens, args[i])
			}
		}
		out = append(out, w)
	}
	return out
}

func (c *command) has(name string) bool {
	return slices.ContainsFunc(c.words, func(w word) bool { return w.flag == name })
}

func (c *command) drop(names ...string) {
	c.words = slices.DeleteFunc(c.words, func(w word) bool { return slices.Contains(names, w.flag) })
}

// put writes in where the first word that match takes stood, or at the end, and removes what match takes.
func (c *command) put(match func(word) bool, in ...word) {
	at := slices.IndexFunc(c.words, match)
	c.words = slices.DeleteFunc(c.words, match)
	if at < 0 {
		at = len(c.words)
	}
	c.words = slices.Insert(c.words, at, in...)
}

// set gives the flag the values, one flag each.
func (c *command) set(name string, values ...string) {
	in := make([]word, len(values))
	for i, v := range values {
		in[i] = flagWord(name, v)
	}
	c.put(func(w word) bool { return w.flag == name }, in...)
}

// place replaces the positional arguments.
func (c *command) place(values ...string) {
	in := make([]word, len(values))
	for i, v := range values {
		in[i] = argWord(v)
	}
	c.put(func(w word) bool { return w.flag == "" }, in...)
}

// identify names the machine ref, a positional argument or --machine, by its identifier, and drops the
// --cluster that only narrows a name: a repeat by name is refused (§8.4 item 4).
func (c *command) identify(id, ref string) {
	if c.has("machine") {
		c.set("machine", id)
	} else if i := slices.IndexFunc(c.words, func(w word) bool { return w.flag == "" }); i >= 0 && c.words[i].value() == ref {
		c.words[i] = argWord(id)
	}
	c.drop("cluster")
}

// replaced is another command, for a step of a composite that another command repeats, with the global
// flags typed.
func (c *command) replaced(name string, words ...word) *command {
	for _, w := range c.words {
		if slices.Contains(globalFlags, w.flag) {
			words = append(words, w)
		}
	}
	return &command{global: c.global, name: strings.Fields(name), words: words}
}

// args are the arguments of the command without the flags the block writes, naming context when
// none was typed, so that the line reaches the same server from anywhere.
func (c *command) args(context string) []string {
	var typed string
	for _, w := range slices.Concat(c.global, c.words) { // the last typed stands
		if w.flag == "context" {
			typed = w.value()
		}
	}
	var out []string
	if typed == "" { // none, or empty: both leave the selection to the environment
		out = []string{"--context", context}
	}
	add := func(words []word) {
		for _, w := range words {
			if !slices.Contains(repeatOnly, w.flag) && (typed != "" || w.flag != "context") {
				out = append(out, w.tokens...)
			}
		}
	}
	add(c.global)
	out = append(out, c.name...)
	add(c.words)
	return out
}

// again names what the command reads that its line cannot hold; line is the carry-on's arguments, or
// nil, which may no longer send what was typed.
func (e *env) again(line []string) []string {
	var out []string
	if e.tokenStdin {
		out = append(out, "the token on standard input")
	}
	var document, declarations, marks, talosconfig, firstKey bool
	for _, w := range e.typed.words { // the last of a flag typed twice stands
		switch w.flag {
		case "file":
			document = w.value() == "-" || isStdin(w.value())
		case "declarations":
			declarations = isStdin(w.value())
		case "talosconfig":
			talosconfig = isStdin(w.value())
		case "first-key-file":
			firstKey = isStdin(w.value())
		case "marks":
			v, err := strconv.ParseBool(w.value())
			marks = err != nil || v // no value is true
		}
	}
	if document {
		what := "the document on standard input"
		if strings.Join(e.typed.name, " ") == "config set" {
			what = "the value on standard input"
		}
		out = append(out, what)
	}
	if declarations {
		out = append(out, "the declarations on standard input")
	}
	if talosconfig {
		out = append(out, "the talosconfig on standard input")
	}
	if firstKey && (line == nil || slices.Contains(line, "--first-key-file")) {
		out = append(out, "the first key on standard input")
	}
	if marks || strings.Join(e.typed.name, " ") == "import mark" {
		out = append(out, "the marks")
	}
	return out
}

// repeatLine gives w what the outcome-unknown block prints to repeat it.
func (e *env) repeatLine(c *client.Client, w *client.Write) {
	if e.typed == nil {
		return
	}
	switch {
	case w.Command != nil:
	case e.carryOn != nil:
		w.CarryOn = e.carryOn(c)
	default:
		w.Command = e.contextArgs(c)
	}
	var line []string
	if w.CarryOn != nil {
		line = w.CarryOn.Args
	}
	w.Again = e.again(line)
}

// contextArgs are the typed arguments, naming c's context where none was typed.
func (e *env) contextArgs(c *client.Client) []string {
	return e.typed.args(c.Context.Name)
}
