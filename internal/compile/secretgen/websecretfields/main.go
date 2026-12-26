// Command websecretfields writes the web console's generated secret-field list for each contract
// this build renders: web/src/talos-secret-fields/<contract>.json, made from the contract's schema
// asset and the pinned machinery module's redaction (`mise run web-secret-fields`).
// TestSecretFieldAssets in internal/compile/secretgen fails when a committed file differs from a
// fresh generation.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/compile/secretgen"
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
	contracts, err := compile.SupportedContracts()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(args[1], 0o755); err != nil {
		return err
	}
	for _, c := range contracts {
		schema, err := os.ReadFile(filepath.Join(args[0], c+".json"))
		if err != nil {
			return err
		}
		out, err := secretgen.Generate(schema, c)
		if err != nil {
			return err
		}
		file := filepath.Join(args[1], c+".json")
		if err := os.WriteFile(file, out, 0o644); err != nil {
			return err
		}
		fmt.Println(file, len(out), "bytes")
	}
	return nil
}
