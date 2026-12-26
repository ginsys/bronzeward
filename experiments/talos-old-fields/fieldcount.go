//go:build ignore

// Counts the deprecated fields of the v1alpha1 machine configuration and compares
// them with the fields the published JSON schema leaves out (ginsys/bronzeward#1704).
//
// usage: go run fieldcount.go <talos checkout at one tag>
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
)

type row struct {
	path, goName, mark          string
	under, nodoc, inSchema, def bool
}

var (
	structs    = map[string]*ast.StructType{}
	schema     = map[string]map[string]bool{}
	rows       []row
	otherMarks []string
)

func main() {
	root := os.Args[1]
	load(filepath.Join(root, "pkg/machinery/config/types/v1alpha1"))
	loadSchema(filepath.Join(root, "pkg/machinery/config/schemas/config.schema.json"))
	walk("Config", "", false, map[string]bool{})

	var dep, top, out, unexplained int
	fmt.Println("# fields marked Deprecated: path, Go name, under a deprecated parent, in schema, mark")
	for _, r := range rows {
		if r.mark == "" {
			continue
		}
		dep++
		if !r.under {
			top++
		}
		fmt.Printf("D\t%s\t%s\tunder=%v\tschema=%v\t%s\n", r.path, r.goName, r.under, r.inSchema, r.mark)
	}
	fmt.Println("# fields not marked and not in the schema, outside a deprecated parent")
	for _, r := range rows {
		if r.mark != "" || r.under || r.inSchema {
			continue
		}
		out++
		why := "nodoc"
		switch {
		case !r.def:
			why = "parent type has no schema definition"
		case !r.nodoc:
			why = "unexplained"
			unexplained++
		}
		fmt.Printf("S\t%s\t%s\t%s\n", r.path, r.goName, why)
	}
	fmt.Println("# Deprecated marks that are not on a field reached from Config")
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.goName] = true
	}
	n := 0
	for _, m := range otherMarks {
		if !seen[strings.SplitN(m, "\t", 2)[0]] {
			n++
			fmt.Println("O\t" + m)
		}
	}
	fmt.Printf("# totals: fields reached %d, deprecated %d, of those not under a deprecated parent %d, "+
		"unmarked but left out of schema %d (unexplained %d), other marks %d\n", len(rows), dep, top, out, unexplained, n)
}

func load(dir string) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	check(err)
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || strings.HasPrefix(filepath.Base(f), "zz_generated") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, parser.ParseComments)
		check(err)
		for _, d := range file.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if m := mark(d.Doc); m != "" {
					otherMarks = append(otherMarks, fmt.Sprintf("func %s\t%s:%d\t%s", d.Name.Name, filepath.Base(f), fset.Position(d.Pos()).Line, m))
				}
			case *ast.GenDecl:
				for _, s := range d.Specs {
					ts, ok := s.(*ast.TypeSpec)
					if !ok {
						if v, ok := s.(*ast.ValueSpec); ok {
							if m := mark(v.Doc) + mark(d.Doc); m != "" {
								otherMarks = append(otherMarks, fmt.Sprintf("value %s\t%s:%d\t%s", v.Names[0].Name, filepath.Base(f), fset.Position(v.Pos()).Line, m))
							}
						}
						continue
					}
					if m := mark(d.Doc) + mark(ts.Doc); m != "" {
						otherMarks = append(otherMarks, fmt.Sprintf("type %s\t%s:%d\t%s", ts.Name.Name, filepath.Base(f), fset.Position(ts.Pos()).Line, m))
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					structs[ts.Name.Name] = st
					for _, field := range st.Fields.List {
						if m := mark(field.Doc); m != "" && len(field.Names) > 0 {
							otherMarks = append(otherMarks, fmt.Sprintf("%s.%s\t%s:%d\t%s", ts.Name.Name, field.Names[0].Name, filepath.Base(f), fset.Position(field.Pos()).Line, m))
						}
					}
				}
			}
		}
	}
}

// mark is the text of the Deprecated paragraph of a doc comment, "" where there is none.
func mark(c *ast.CommentGroup) string {
	if c == nil {
		return ""
	}
	_, after, found := strings.Cut(c.Text(), "Deprecated:")
	if !found {
		return ""
	}
	para, _, _ := strings.Cut(after, "\n\n")
	return strings.Join(strings.Fields(para), " ")
}

func loadSchema(path string) {
	b, err := os.ReadFile(path)
	check(err)
	var s struct {
		Defs map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"$defs"`
	}
	check(json.Unmarshal(b, &s))
	for name, d := range s.Defs {
		t, ok := strings.CutPrefix(name, "v1alpha1.")
		if !ok {
			continue
		}
		schema[t] = map[string]bool{}
		for p := range d.Properties {
			schema[t][p] = true
		}
	}
}

func walk(typ, at string, under bool, open map[string]bool) {
	st := structs[typ]
	if st == nil || open[typ] {
		return
	}
	open[typ] = true
	defer delete(open, typ)
	for _, f := range st.Fields.List {
		if f.Tag == nil || len(f.Names) == 0 {
			continue
		}
		tag, err := strconv.Unquote(f.Tag.Value)
		check(err)
		name, _, _ := strings.Cut(reflect.StructTag(tag).Get("yaml"), ",")
		if name == "" || name == "-" {
			continue
		}
		path := at + "." + name
		m := mark(f.Doc)
		props, def := schema[typ]
		rows = append(rows, row{path: path, goName: typ + "." + f.Names[0].Name, mark: m, under: under,
			nodoc: f.Doc != nil && strings.Contains(raw(f.Doc), "docgen:nodoc"), inSchema: props[name], def: def})
		next, suffix := element(f.Type, "")
		walk(next, path+suffix, under || m != "", open)
	}
}

func raw(c *ast.CommentGroup) string {
	var b strings.Builder
	for _, l := range c.List {
		b.WriteString(l.Text)
	}
	return b.String()
}

// element is the named type behind pointers, lists and maps, and how a path into it is written.
func element(e ast.Expr, suffix string) (string, string) {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name, suffix
	case *ast.StarExpr:
		return element(t.X, suffix)
	case *ast.ArrayType:
		return element(t.Elt, suffix+"[]")
	case *ast.MapType:
		return element(t.Value, suffix+".<key>")
	}
	return "", suffix
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
