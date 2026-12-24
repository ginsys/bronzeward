// Command bronzeward is the Bronzeward server and its operator commands.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ginsys/bronzeward/internal/api"
	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/database"
	"github.com/ginsys/bronzeward/internal/migrate"
	"github.com/ginsys/bronzeward/internal/monitor"
	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/server"
	"github.com/ginsys/bronzeward/internal/staging"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: bronzeward serve|migrate|token|grant-admin|orphans|version ...")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version":
		// The version GET /server reports, without a configuration or a database.
		fmt.Println(api.Version())
	case "serve":
		if err := serve(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "bronzeward serve:", err)
			os.Exit(1)
		}
	case "migrate":
		if err := runMigrate(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "bronzeward migrate:", err)
			os.Exit(1)
		}
	case "token":
		if err := runToken(os.Args[2:], os.Stdout, os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "bronzeward token:", err)
			os.Exit(1)
		}
	case "grant-admin":
		if err := runGrantAdmin(os.Args[2:], os.Stdout, os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "bronzeward grant-admin:", err)
			os.Exit(1)
		}
	case "orphans":
		if err := runOrphans(os.Args[2:], os.Stdout, os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "bronzeward orphans:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "bronzeward: unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
}

func readConfig(path string) (config.Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return config.Config{}, err
	}
	defer f.Close()
	return config.Load(f)
}

// runMigrate brings the schema to this binary's version, then checks it as serve does
// (persistence-api.md §11 rule 9: the only way the schema changes; servers of the previous release
// may keep running). -servers-stopped, on the command line only, states that every server is
// stopped and admits a skipped release.
func runMigrate(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	path := fs.String("config", "", "deployment configuration file")
	stopped := fs.Bool("servers-stopped", false, "every server is stopped: admit an update that skips a release")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := readConfig(*path)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, program, err := openProgram(ctx, cfg.Database.DSN)
	if err != nil {
		return err
	}
	defer db.Close()
	u, err := migrate.Update(ctx, db, program, *stopped)
	if err != nil {
		return err
	}
	if u.Applied == nil {
		u.Applied = []int{}
	}
	fmt.Fprintf(out, "applied %v\n", u.Applied)
	if u.Created {
		fmt.Fprintf(out, "installation epoch %s recorded\n", u.Epoch)
	}
	// A newer release may have migrated since: the version is stated only once the server's check
	// passes.
	if err := migrate.Check(ctx, db, program.Migrations); err != nil {
		return err
	}
	fmt.Fprintf(out, "the schema is at version %d and admits this binary, at %d\n", u.Version, len(program.Migrations))
	return nil
}

// openProgram opens the database as this binary: its sessions carry its schema version, and a
// floor above it refuses every connection (§11 rule 9).
func openProgram(ctx context.Context, dsn string) (*sql.DB, migrate.Program, error) {
	program, err := migrate.Current()
	if err != nil {
		return nil, program, err
	}
	db, err := database.OpenAs(ctx, dsn, program)
	return db, program, err
}

// signInRetry is how long a failed pod sign-in waits before the next.
const signInRetry = 5 * time.Second

// probeRead bounds reading one probe request. No probe sends a body, and net/http reads a declared
// one before it answers.
const probeRead = 5 * time.Second

func serve(args []string) error {
	ctx, stop := signalContext()
	defer stop()
	return serveContext(ctx, args, os.Stdout)
}

// serveContext is serve until ctx ends. It binds the configured address before it touches the
// database, so that a taken address ends it at once with the address in the error, and writes the
// address as the kernel bound it, one line "listening on <host:port>", to out: with `listen:
// 127.0.0.1:0` that is how a caller learns the port. A bound address is not a ready server: /livez
// answers once the server serves. With -recovery-start, the process is persistence-api §12.2's
// recovery start: it runs no publish worker, adoption or drift loop or executor, and until its
// entry commits it runs no sweep or dependency monitor and serves only the recovery entry.
func serveContext(ctx context.Context, args []string, out io.Writer) (result error) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	path := fs.String("config", "", "deployment configuration file")
	recovery := fs.Bool("recovery-start", false, "start after a restore: serve only the recovery entry until it commits")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := readConfig(*path)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	// A no-op once Serve has closed it; every earlier return closes it here. The report is not a
	// precondition of serving, so the write's error is dropped. A pipe closed by its reader still ends
	// the process by SIGPIPE, as it does for any write to standard output.
	defer ln.Close()
	_, _ = fmt.Fprintf(out, "listening on %s\n", ln.Addr())
	// The probes' listener (persistence-api §9.5) is bound with the API's and served with it.
	var healthLn net.Listener
	if cfg.Health != nil {
		if healthLn, err = net.Listen("tcp", cfg.Health.Listen); err != nil {
			return fmt.Errorf("health: %w", err)
		}
		defer healthLn.Close()
		_, _ = fmt.Fprintf(out, "health on %s\n", healthLn.Addr())
	}
	startCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	db, program, err := openProgram(startCtx, cfg.Database.DSN)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := migrate.Check(startCtx, db, program.Migrations); err != nil {
		return err
	}
	// The epoch this process starts in: it issues ownership under it only (persistence-api §5.1).
	var epoch string
	if err := db.QueryRowContext(startCtx, `SELECT epoch FROM installation_state`).Scan(&epoch); err != nil {
		return fmt.Errorf("installation state: %w", err)
	}
	// Without a provider all three are nil: the ingestion and publication routes answer 503, and no
	// publish worker runs.
	var ing api.Ingester
	var pub *api.Publishers
	var exe api.Executor
	var sg api.Signer
	var pr api.Presence
	var keep []upkeep
	if cfg.Provider != nil {
		if ing, pub, exe, sg, pr, keep, err = providerClients(cfg.Provider); err != nil {
			return err
		}
		// Each identity's token is looked after from the start and apart from it: a token file's is
		// renewed (compilation §1.1.1), a pod sign-in tried until it succeeds (§1.1). A sealed or
		// unreachable OpenBao does not end the server.
		for _, k := range keep {
			go k.run(ctx)
		}
	}
	// Every server sweeps, ingestion configured or not: another instance on the same database
	// may have left claims behind.
	every := fallbackSweep
	if cfg.Ingestion != nil {
		every = cfg.Ingestion.Sweep
	}
	// A recovery start records nothing in the restored epoch before its entry: reads already treat a
	// due claim as abandoned, and the entry abandons every earlier-epoch claim itself (compilation
	// §3.5, execution-recovery §7.2). It sweeps once its entry has committed (afterEntry).
	if !*recovery {
		startSweep(startCtx, ctx, db, every, log.Printf)
	}
	// The dependency monitor passes under the metadata identity until the signal; every instance
	// runs one, and the per-dependency lock keeps two from classifying the same dependency
	// (dependency-monitor §6.1). A recovery start runs none until its entry has committed (§6.1).
	runMonitor := func() {
		if pub != nil {
			go monitor.New(db, pub.Meta, monitor.Defaults(), log.Printf, os.Stderr).Run(ctx)
		}
	}
	onEntry := startMonitor(ctx, db, *recovery, every, runMonitor)
	// Discovery is lazy: serve starts while the issuer is down, and requests answer 503 until it is up.
	verifier := auth.NewVerifier(cfg.Auth, db, auth.Discover(cfg.Auth.OIDC))
	// The ingest runners and the publish worker stop with the signal; a claim or job left held
	// lapses with its lease.
	handler := api.New(ctx, db, verifier, cfg.Auth, cfg.Execution, ing, pub, exe, sg, pr, cfg.Talos.MaxCertLifetime, cfg.Handouts.MaxLifetime, cfg.Ingestion, epoch, *recovery, onEntry)
	srv := server.NewHTTP(ln.Addr().String(), server.New(handler))
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	var probesEnded chan struct{} // stays nil, and never ready, without a health listener
	if healthLn != nil {
		// It closes after the API server has shut down.
		probes := server.NewHTTP(healthLn.Addr().String(), server.Health(readiness(ctx, keep, func(probe context.Context) error {
			return migrate.Check(probe, db, program.Migrations)
		})))
		probes.ReadTimeout = probeRead
		probesEnded = make(chan struct{})
		var failed error
		go func() {
			defer close(probesEnded)
			if err := probes.Serve(healthLn); !errors.Is(err, http.ErrServerClosed) {
				failed = fmt.Errorf("health listener: %w", err)
			}
		}()
		// However serve ends, a listener that failed is part of its result.
		defer func() {
			probes.Close()
			<-probesEnded
			result = errors.Join(result, failed)
		}()
	}
	select {
	case err := <-errc:
		return err
	case <-probesEnded: // it ends only by failing until it is closed
	case <-ctx.Done():
		// The database closes only after the send in flight has its response (persistence-api §11 rule 10).
		err := stopServing(srv.Shutdown, handler.Wait, cfg.Execution.MaxTransportDeadline+stopGrace, log.Printf)
		if served := <-errc; err == nil && !errors.Is(served, http.ErrServerClosed) {
			err = served
		}
		return err
	}
	shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shut); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// readiness is what /readyz asks (persistence-api.md §9.5): every pod sign-in of keep has succeeded
// once, the database answers with a schema this binary serves, and serving has not ended.
func readiness(serving context.Context, keep []upkeep, database func(context.Context) error) func(context.Context) error {
	return func(probe context.Context) error {
		for _, k := range keep {
			if k.signIn != nil && !k.signIn.SignedIn() {
				return errors.New("an identity has not signed in")
			}
		}
		err := database(probe)
		if serving.Err() != nil { // read last: the signal may arrive while the database is asked
			return errors.New("the server is stopping")
		}
		return err
	}
}

// upkeep is what keeps one identity's token: run looks after it from the server's start until it
// ends, the sign-in or the token file's renewal (compilation.md §1.1.1). signIn is the identity's pod
// sign-in, nil with a token file.
type upkeep struct {
	run    func(context.Context)
	signIn interface{ SignedIn() bool } // a *provider.SignIn
}

// providerClients builds the server's provider identities, each with its own credential
// (compilation.md §1): ingestion's, publication's metadata and compiler identities, and the
// executor's, which observations read the Talos access under (persistence-api.md §3.3), and the
// signer's, which stores each cluster's CA key (§3.4) and is nil when unconfigured (no control plane
// configuration can then be imported, compilation.md §2.3 step 3a), and the access presence
// identity's, which reads the metadata of that key (§3.3) and is nil when unconfigured. With
// provider.kubernetesAuth each identity signs in with the pod's token (§1.1); otherwise each reads
// its token file, an unreadable one named by its field. keep holds each identity's upkeep.
func providerClients(p *config.Provider) (api.Ingester, *api.Publishers, api.Executor, api.Signer, api.Presence, []upkeep, error) {
	var keep []upkeep
	var roles config.KubernetesRoles
	if p.KubernetesAuth != nil {
		roles = p.KubernetesAuth.Roles
	}
	credential := func(identity, role, field, path string) (provider.Credential, error) {
		if p.KubernetesAuth == nil {
			f, err := provider.NewFileToken(provider.FileTokenConfig{Address: p.Address, Namespace: p.Namespace,
				Identity: identity, Path: path, Logf: log.Printf})
			if err != nil {
				return nil, fmt.Errorf("provider.%s: %w", field, err)
			}
			keep = append(keep, upkeep{run: f.Run})
			return f, nil
		}
		s, err := podSignIn(p, identity, role)
		if err != nil {
			return nil, err
		}
		keep = append(keep, upkeep{run: func(ctx context.Context) { _ = s.Await(ctx, signInRetry) }, signIn: s})
		return s, nil
	}
	fail := func(err error) (api.Ingester, *api.Publishers, api.Executor, api.Signer, api.Presence, []upkeep, error) {
		return nil, nil, nil, nil, nil, nil, err
	}
	k := p.Keys
	cred, err := credential("ingestion", roles.Ingestion, "ingestionTokenFile", p.IngestionTokenFile)
	if err != nil {
		return fail(err)
	}
	ing, err := provider.NewIngestion(p.Address, p.Namespace, cred, provider.Keys{Baseline: k.Baseline, Staging: k.Staging, Digest: k.Digest})
	if err != nil {
		return fail(err)
	}
	if cred, err = credential("compiler", roles.Compiler, "compilerTokenFile", p.CompilerTokenFile); err != nil {
		return fail(err)
	}
	compiler, err := provider.NewCompiler(p.Address, p.Namespace, cred, k.Artifact)
	if err != nil {
		return fail(err)
	}
	if cred, err = credential("metadata", roles.Metadata, "metadataTokenFile", p.MetadataTokenFile); err != nil {
		return fail(err)
	}
	meta, err := provider.NewMetadata(p.Address, p.Namespace, cred)
	if err != nil {
		return fail(err)
	}
	if cred, err = credential("executor", roles.Executor, "executorTokenFile", p.ExecutorTokenFile); err != nil {
		return fail(err)
	}
	exe, err := provider.NewExecutor(p.Address, p.Namespace, cred, k.Artifact)
	if err != nil {
		return fail(err)
	}
	// The two optional identities stay a nil interface, never a typed nil, when unconfigured.
	var sg api.Signer
	if p.SignerTokenFile != "" || roles.Signer != "" {
		if cred, err = credential("signer", roles.Signer, "signerTokenFile", p.SignerTokenFile); err != nil {
			return fail(err)
		}
		if sg, err = provider.NewSigner(p.Address, p.Namespace, cred); err != nil {
			return fail(err)
		}
	}
	var pr api.Presence
	if p.PresenceTokenFile != "" || roles.Presence != "" {
		if cred, err = credential("presence", roles.Presence, "presenceTokenFile", p.PresenceTokenFile); err != nil {
			return fail(err)
		}
		if pr, err = provider.NewPresence(p.Address, p.Namespace, cred); err != nil {
			return fail(err)
		}
	}
	return ing, &api.Publishers{Meta: meta, Compiler: compiler}, exe, sg, pr, keep, nil
}

// podSignIn prepares one identity's sign-in under provider.kubernetesAuth.
func podSignIn(p *config.Provider, identity, role string) (*provider.SignIn, error) {
	a := p.KubernetesAuth
	s, err := provider.NewSignIn(provider.SignInConfig{Address: p.Address, Namespace: p.Namespace, Mount: a.Mount,
		Role: role, TokenFile: a.TokenFile, Identity: identity, Logf: log.Printf})
	if err != nil {
		return nil, fmt.Errorf("provider.kubernetesAuth: %w", err)
	}
	return s, nil
}

// startMonitor starts the dependency monitor with a normal start. A recovery start records no
// classification, alert or progress before its entry (dependency-monitor §10.1 item 13): the
// monitor runs only from the returned onEntry, after the entry has committed.
func startMonitor(life context.Context, db *sql.DB, recovery bool, every time.Duration, runMonitor func()) (onEntry func()) {
	if recovery {
		return afterEntry(life, db, every, runMonitor)
	}
	runMonitor()
	return nil
}

// afterEntry is what a recovery start runs once its entry has committed: the staging sweep, which
// it skipped before entry (compilation §3.5), and the dependency monitor (dependency-monitor §6.1).
// Its first sweep runs beside the entry's reply, which a slow sweep must not delay.
func afterEntry(life context.Context, db *sql.DB, every time.Duration, runMonitor func()) func() {
	return func() {
		go startSweep(life, life, db, every, log.Printf)
		runMonitor()
	}
}

// fallbackSweep is the sweep interval of a server without an ingestion block, which names its
// own. The interval is open (compilation §3.5).
var fallbackSweep = time.Minute

// startSweep writes the due staging claims abandoned before the server serves, then every
// interval until life ends (compilation §3.5). Every read already treats a due claim as
// abandoned, so a late or failed sweep, at startup too, delays only the clearing of its
// ciphertext: its error is logged and the server starts.
func startSweep(start, life context.Context, db *sql.DB, every time.Duration, logf func(string, ...any)) {
	n, err := staging.Sweep(start, db)
	if err != nil {
		logf("%v", err)
	}
	logSwept(logf, n)
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-life.Done():
				return
			case <-t.C:
				n, err := staging.Sweep(life, db)
				if err != nil && life.Err() == nil {
					logf("%v", err)
				}
				logSwept(logf, n)
			}
		}
	}()
}

func logSwept(logf func(string, ...any), n int) {
	if n > 0 {
		logf("staging: the sweep abandoned %d claims", n)
	}
}
