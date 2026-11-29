// Command websecretfields writes the web console's generated secret-field list for the contract of
// the pinned machinery module: web/src/talos-secret-fields/<contract>.json, made from the contract's
// schema asset (`mise run web-secret-fields`). TestSecretFieldAssets in internal/compile/secretgen
// fails when the committed file differs from a fresh generation.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/compile/secretgen"
	"github.com/ginsys/bronzeward/internal/contract"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "web-secret-fields:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: websecretfields <schema directory> <output directory>")
	}
	version, _, err := compile.Machinery()
	if err != nil {
		return err
	}
	minor, ok := contract.Minor(version)
	if !ok {
		return fmt.Errorf("the pinned module version %q has no readable minor", version)
	}
	schema, err := os.ReadFile(filepath.Join(args[0], minor+".json"))
	if err != nil {
		return err
	}
	out, err := secretgen.Generate(schema, minor)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(args[1], 0o755); err != nil {
		return err
	}
	file := filepath.Join(args[1], minor+".json")
	if err := os.WriteFile(file, out, 0o644); err != nil {
		return err
	}
	fmt.Println(file, len(out), "bytes")
	return nil
}
