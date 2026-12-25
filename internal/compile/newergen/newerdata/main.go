// Command newerdata writes the value table of every supported contract:
// <output directory>/<contract>.json (`mise run newer-data`). TestValueTableIsGenerated in
// internal/compile/newergen fails when a committed file differs from a fresh generation.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ginsys/bronzeward/internal/compile/newergen"
	"github.com/ginsys/bronzeward/internal/contract"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "newer-data:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: newerdata <probe directory> <output directory>")
	}
	for _, e := range contract.Supported {
		out, err := newergen.Generate(args[0], e.Contract)
		if err != nil {
			return err
		}
		file := filepath.Join(args[1], e.Contract+".json")
		if err := os.WriteFile(file, out, 0o644); err != nil {
			return err
		}
		fmt.Println(file, len(out), "bytes")
	}
	return nil
}
