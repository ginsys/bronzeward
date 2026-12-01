package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

const grantAdminUsage = `usage: bronzeward grant-admin -config <file> -subject <sub> -reason <text> -operator <sub>
-subject and -operator are subjects of the configured OIDC issuer. The grant is of the admin role,
installation-wide, whatever grants exist; it is revoked through the API.`

// runGrantAdmin is the operator's way to a first admin, and back to one (persistence-api.md §10.6
// "The first admin"); no API route does this. It needs database access and refuses a schema that is
// not exactly the binary's.
func runGrantAdmin(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("grant-admin", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", "", "deployment configuration file")
	subject := fs.String("subject", "", "the subject who gets the admin role")
	reason := fs.String("reason", "", "why, recorded with the grant")
	operator := fs.String("operator", "", "the operator's subject, recorded as who granted it")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments %v\n%s", fs.Args(), grantAdminUsage)
	}
	var missing []string
	for _, n := range []string{"config", "subject", "reason", "operator"} {
		if fs.Lookup(n).Value.String() == "" {
			missing = append(missing, "missing -"+n)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s\n%s", strings.Join(missing, ", "), grantAdminUsage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store, db, err := openStore(ctx, *path)
	if err != nil {
		return err
	}
	defer db.Close()
	g, err := store.GrantAdmin(ctx, *subject, *reason, *operator)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(stdout, g.ID); err != nil {
		return fmt.Errorf("grant %s was written but not printed: %w", g.ID, err)
	}
	fmt.Fprintf(stderr, "granted admin, installation-wide, to subject %s (%s)\n", *subject, g.Principal)
	return nil
}
