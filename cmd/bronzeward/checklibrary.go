package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/ginsys/bronzeward/internal/api"
	"github.com/ginsys/bronzeward/internal/migrate"
)

// runCheckLibrary is the check before an update that moves the Talos library (persistence-api.md
// §11): an operator command, served by no route. Run from the new release with the server's own
// configuration while the old servers serve, it says which stored configurations the new library
// refuses, and what the update to saved versions changes (§3.8). It ends with an error unless every one
// was checked and none refused; a "note:" line fails nothing.
func runCheckLibrary(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("check-library", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", "", "deployment configuration file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected arguments\nusage: bronzeward check-library -config <file>")
	}
	cfg, err := readConfig(*path)
	if err != nil {
		return fmt.Errorf("reading the configuration: %w", err)
	}
	if cfg.Provider == nil {
		return errors.New("reading the configuration: it names no provider, which holds the configurations' secrets")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, program, err := openProgram(ctx, cfg.Database.DSN)
	if err != nil {
		return fmt.Errorf("opening the database: %w", err)
	}
	defer db.Close()
	if err := migrate.Check(ctx, db, program.Migrations); err != nil {
		return fmt.Errorf("checking the schema: %w", err)
	}
	// The server that runs beside this command renews its token files; a pod signs in at the first read.
	_, pub, _, _, _, _, err := providerClients(cfg.Provider)
	if err != nil {
		return fmt.Errorf("reading the configuration: %w", err)
	}
	n, err := api.CheckLibrary(ctx, db, pub, stdout, log.Printf)
	if err != nil {
		return err
	}
	if n.Refused+n.NotChecked > 0 {
		return fmt.Errorf("%d refused, %d not checked: repair them before the update", n.Refused, n.NotChecked)
	}
	return nil
}
