// Command decodedata writes the decode data of the pinned machinery module's minor:
// <directory>/<contract>.json (`mise run decode-data`). TestDecodeDataIsGenerated in
// internal/compile/decodegen fails when the committed file differs from a fresh generation.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/compile/decodegen"
	"github.com/ginsys/bronzeward/internal/contract"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "decode-data:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: decodedata <output directory>")
	}
	version, _, err := compile.Machinery()
	if err != nil {
		return err
	}
	minor, ok := contract.Minor(version)
	if !ok {
		return fmt.Errorf("the pinned module version %q has no readable minor", version)
	}
	out, err := decodegen.Generate()
	if err != nil {
		return err
	}
	file := filepath.Join(args[0], minor+".json")
	if err := os.WriteFile(file, out, 0o644); err != nil {
		return err
	}
	fmt.Println(file, len(out), "bytes")
	return nil
}
