package decodegen

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/contract"
)

// The committed data of the pinned module's minor is what the module's types give, byte for byte.
// A contract older than the pinned minor keeps the file its own module wrote: the module pinned now
// does not hold its types.
func TestDecodeDataIsGenerated(t *testing.T) {
	version, _, err := compile.Machinery()
	if err != nil {
		t.Fatal(err)
	}
	minor, ok := contract.Minor(version)
	if !ok {
		t.Fatalf("the pinned module version %q has no readable minor", version)
	}
	committed, err := os.ReadFile(filepath.Join("..", "decodeschema", minor+".json"))
	if os.IsNotExist(err) && !contract.Supported.Listed(minor, version) {
		t.Skipf("the pinned minor %s is not a supported contract and has no data", minor)
	}
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(committed, fresh) {
		t.Fatalf("decodeschema/%s.json is not what the pinned module %s gives: run `mise run decode-data` and commit the result", minor, version)
	}
}

// The registry lists no versions, so Generate tries a fixed list: every registration's case is in
// it, and every registration is a kind the registry answers.
func TestRegistrationsNameOnlyTheTriedVersions(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/siderolabs/talos/pkg/machinery").Output()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(strings.TrimSpace(string(out)), "config", "types")
	registered := 0
	set := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(set, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Register" || len(call.Args) != 2 {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "registry" {
				return true
			}
			registered++
			ast.Inspect(call.Args[1], func(n ast.Node) bool {
				clause, ok := n.(*ast.CaseClause)
				if !ok {
					return true
				}
				for _, e := range clause.List {
					lit, ok := e.(*ast.BasicLit)
					var v string
					if ok {
						v, err = strconv.Unquote(lit.Value)
					}
					if !ok || err != nil || !slices.Contains(versions, v) {
						t.Errorf("%s: a registration answers a version Generate does not try", set.Position(e.Pos()))
					}
				}
				return true
			})
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if kinds := len(registryKinds()); registered != kinds || registered == 0 {
		t.Fatalf("%d registrations in the module, %d kinds in the registry", registered, kinds)
	}
}
