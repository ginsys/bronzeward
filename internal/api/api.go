// Package api serves /api/v1 (persistence-api.md §9): it authenticates every request (§10),
// checks each route's roles and the human-only rule (§10.3), records idempotency (§7) and acts
// (§10.5), and answers problem documents (§9.4).
package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"log"
	"maps"
	"net/http"
	"os"
	pathpkg "path" // the tests declare path
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/classify"
	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/staging"
	"github.com/ginsys/bronzeward/internal/talos"
	"github.com/ginsys/bronzeward/internal/talos/discover"
)

const prefix = "/api/v1"

// Authenticator is what the API needs of *auth.Verifier.
type Authenticator interface {
	Authenticate(ctx context.Context, authorization string) (auth.Principal, error)
}

// Ingester is what ingestion needs of *provider.Ingestion (compilation.md §1, §2.3).
type Ingester interface {
	Digest(ctx context.Context, input []byte, version int) (provider.Digest, error)
	CreateGeneration(ctx context.Context, p provider.GenerationPath, v provider.Value) (provider.Generation, error)
	EncryptBaseline(ctx context.Context, plaintext []byte) (provider.Ciphertext, error)
	EncryptStaging(ctx context.Context, envelope []byte) (provider.Ciphertext, error)
	DecryptStaging(ctx context.Context, ct provider.Ciphertext) ([]byte, error)
}

// Executor is what dispatch needs of *provider.Executor (execution-recovery.md §3.1): the executor
// identity's decryption of a bound artifact under the artifact key. A cluster's Talos access is a
// certificate the Signer signs per use (persistence-api.md §3.3), never read from the provider here.
type Executor interface {
	DecryptArtifact(ctx context.Context, ct provider.Ciphertext, keyVersion int) (provider.Artifact, error)
	ArtifactKey() string
}

// Signer is what first keys and certificates need of *provider.Signer (persistence-api.md §3.4): the
// signer identity's read and check-and-set write of a cluster's Talos CA key, its read of one named
// version, from which a use's certificate is signed, the write of the cluster's secrets set and the
// read of its Kubernetes CA, from which a handed-out kubeconfig is signed.
type Signer interface {
	ReadKubernetesCA(ctx context.Context, cluster string, version int) (provider.KubernetesCA, error)
	ReadCAKey(ctx context.Context, cluster string) (provider.CAKey, error)
	ReadCAKeyVersion(ctx context.Context, cluster string, version int) (provider.CAKey, error)
	WriteCAKey(ctx context.Context, cluster string, k provider.CAKey, cas int) (provider.CAKeyVersion, error)
	ReadSecretsSetVersion(ctx context.Context, cluster string) (int, error)
	WriteSecretsSet(ctx context.Context, cluster string, set provider.SecretsSet, cas int) (provider.SecretsSetVersion, error)
}

// Presence is what the Talos access presence read needs of *provider.Presence (persistence-api.md
// §3.3): the access-presence identity's one read of the metadata of a cluster's CA key, as the
// provider answered. It cannot read the key.
type Presence interface {
	CAKeyMetadata(ctx context.Context, cluster string) (classify.Answer, error)
}

// Publishers are publication's provider identities (compilation.md §1): the metadata identity's
// reads by name, and the compiler identity's pinned reads and encryption under the artifact key.
type Publishers struct {
	Meta     compile.MetadataReader
	Compiler interface {
		compile.PinnedReader
		compile.ArtifactEncrypter
	}
}

type API struct {
	db     *sql.DB
	authn  Authenticator
	denied auth.Denied
	tokens *auth.Store // the one place that issues a token: a renewal runs in the request's transaction (§10.3.1)
	issuer string
	// lifetime is the longest a human's token may live (auth.oidc.maxTokenLifetime), which the
	// verifier enforces and GET /server serves.
	lifetime time.Duration
	mux      *http.ServeMux
	d        deps
	o        options
	lapses   atomic.Int64 // how often a renewal found this process's registration lapsed
}

// deps are what ingestion, publication and observations need: the provider clients, the claim
// timers and this process as the owner of the claims and jobs it takes. With no provider
// configured, ing, pub and exe are nil and the ingestion and publication routes answer 503. The runners and the publish worker
// live for life, the server's lifetime, and runs counts them; wake tells the worker a job was
// queued, and adopt tells the adoption loop a plan was approved.
type deps struct {
	ing      Ingester
	pub      *publishClients
	exe      Executor
	sg       Signer        // first keys' and certificates' provider identity; nil without a provider
	presence Presence      // the Talos access presence read's provider identity; nil without a provider or a presenceTokenFile
	maxCert  time.Duration // the most a certificate's span may be (talos.maxCertLifetime); the default when zero
	// handoutMax is the longest a handed-out certificate lasts (handouts.maxLifetime); the default
	// when zero.
	handoutMax time.Duration
	timers     config.Ingestion
	owner      staging.Owner
	life       context.Context
	runs       *sync.WaitGroup
	wake       chan struct{}
	adopt      chan struct{}
	dispatch   chan struct{}    // tells the executor loop a plan was approved
	exec       config.Execution // the plan defaults and the transport maximum (execution-recovery.md §5.2)
	// preEntry is true while a process started with the recovery-start flag has not committed its
	// entry: every route but the entry is refused (§12.2).
	preEntry *atomic.Bool
	// recoveryStart marks a process started with the flag, the only one that serves the entry;
	// start is the epoch it read at its start, which its entry compares (§12.2 T9 step 1); onEntry
	// runs once its entry has committed; entry is the epoch its entry minted.
	recoveryStart bool
	start         string
	onEntry       func()
	entry         *entryState
}

// options are nil or false in production; tests set them.
type options struct {
	logf               func(format string, args ...any)                                                     // the server log; log.Printf by default
	extra              []*route                                                                             // routes beyond §9.2
	noKeyLock          bool                                                                                 // the key-lock control (§7.2, §16)
	noRevokerCheck     bool                                                                                 // T5c's revoking-human lock control
	shareExit          bool                                                                                 // the exit's installation-lock control: FOR SHARE in place of FOR UPDATE (T11, §16)
	shareRevoke        bool                                                                                 // the identity revocation's installation-lock control: FOR SHARE in place of FOR UPDATE (T5c, §16)
	shareDelete        bool                                                                                 // the cluster deletion's installation-lock control: FOR SHARE in place of FOR UPDATE (§3.6 test 6)
	noActOrder         bool                                                                                 // the act-order lock control (GET /acts)
	noDraftLock        bool                                                                                 // the draft read-lock control (GET /drafts)
	noProcessEpoch     bool                                                                                 // the process-epoch control: drops `$my_epoch = $current_epoch` at a job claim, a takeover, an ingestion start, a commitment and an attempt (§5.1, §16)
	noEpochTerm        bool                                                                                 // the epoch-term control at an attempt: drops the owner token's epoch from its fence (§5.1, DB row 027)
	noScopeGate        bool                                                                                 // the scope-gate control at commitment (execution-recovery.md §3.2 comparison 6, §7.5)
	noMachineLock      bool                                                                                 // the machine-lock control at commitment (choice §10.24, §3.2 comparison 2)
	noReadLock         string                                                                               // the named lock's control at commitment and attempt (§3.2, §9.2): "installation state", "assignment head", "plan state", "rollout", "other machines" (the share locks of the cluster's other machine rows, §3.2 comparison 6a) or, at an attempt, "machine"
	readThenWrite      bool                                                                                 // the owner-token control at an attempt (§3.3 comparison 7, DS row 018)
	noPlanCheck        bool                                                                                 // the in-transaction plan-check control at an attempt (§3.3 comparison 1, DS row 006)
	recordOrder        bool                                                                                 // the ordering control at settlement: an observation ordered by its recorded revision, not its basis (ER §4.1, DS §7)
	dispatchRoute      bool                                                                                 // the route control: a plan's observation dials the machine's current endpoint, resolved at dispatch, not the plan's route (PA §3.3, §16)
	afterPrepare       func()                                                                               // runs once a route's preparation returned, before its transaction
	afterEffect        func()                                                                               // runs in the transaction, after the effect, act and record
	deletionRead       func()                                                                               // runs in a cluster's deletion, after its refusals are read and before its deletes
	beforeRead         func()                                                                               // runs when a read route starts, after routing
	beforeCommit       func(attempt int) error                                                              // fails an attempt before COMMIT
	beforeLostRole     func() error                                                                         // runs in a lost role's transaction, before its locks (rules.go); an error fails it
	inSnapshot         func(attempt int) error                                                              // fails a snapshot read's attempt after its first statement
	inEquivalence      func(attempt int) error                                                              // runs in an equivalence check's attempt once the caller passed both document reads; an error fails it
	equivalenceFor     time.Duration                                                                        // the equivalence check's deadline, 60 s when zero
	proposalsFor       time.Duration                                                                        // the proposals read's and the acceptance's deadline, 20 s when zero (§3.2.4)
	afterProposalReads func()                                                                               // runs in a proposals read once its stored reads are done, before its verdicts are projected
	inProposalRead     func()                                                                               // runs in a proposals read once the grants are read again, before the request is checked
	afterNameChecks    func()                                                                               // runs in an acceptance once its names are checked free, before its entries are written
	commit             func(*sql.Tx) error                                                                  // replaces (*sql.Tx).Commit
	onRunner           func(job)                                                                            // takes each job instead of the runner
	onPublish          func()                                                                               // runs instead of waking the publish worker
	onIdle             func()                                                                               // runs when the publish worker found no job, before it waits
	onAdoptIdle        func()                                                                               // runs after each pass of the adoption loop, before it waits
	candidatesRead     func()                                                                               // runs in the drift, adoption and executor passes, after the rows they work on are read and before the work
	onDriftIdle        func()                                                                               // runs after each pass of the drift loop, before it waits
	onExecIdle         func()                                                                               // runs after each pass of the executor loop, before it waits
	takeoversRead      func()                                                                               // runs after the executor loop reads the operations it may take over
	renewalLocked      func()                                                                               // runs in a renewal once it holds its registration's lock
	takeoverLocked     func()                                                                               // runs in an automatic takeover once its tests passed, its locks held
	instanceLease      time.Duration                                                                        // a registration's lease, timers.Lease if zero: that is also the loops' retry wait, a millisecond in most tests
	dialApply          applyDialer                                                                          // talos.DialApplier by default (sender.go)
	afterStage         func()                                                                               // runs when a job is staged, before T1
	beforeT1           func()                                                                               // runs before T1 begins
	stopAt             func(step string) bool                                                               // a draft update's ingestion stops at step, as a killed process would
	fault              func(site string) error                                                              // a test's error at a publication build's typed site (a.fault); nil in production
	dial               func(ctx context.Context, talosconfig []byte, endpoint string) (talos.Reader, error) // talos.Dial by default
	resolve            func(ctx context.Context, endpoint string) (addr, name string, err error)            // discover.ResolveEndpoint by default: a discovery's endpoint name, resolved once
	nodeTimeout        time.Duration                                                                        // bounds each node request; nodeTimeout by default
	discoverWithin     time.Duration                                                                        // bounds a whole discovery (POST /discoveries); discoverDeadline by default
	quoteErrors        bool                                                                                 // the pass-through control (§16): a node read's failure logs its error text
	keepAlive          func(time.Duration) idleTimer                                                        // an event stream's keep-alive timer, newIdleTimer if nil (§8.3)
}

// request is one API request as it passes the checks.
type request struct {
	id           string // req_ identifier: the problem instance, the act's request id
	r            *http.Request
	route        *route
	principal    auth.Principal
	mapped       []auth.Role            // principal's roles without its stored grants: what its token maps to
	mappedOn     map[string][]auth.Role // the roles its token maps to on each cluster, beyond mapped (§10.6 "The mapping")
	role         auth.Role              // the first qualifying role (choice §17.20)
	cluster      string                 // the cluster the route's role was judged on; "" for the installation (§10.6)
	anywhere     bool                   // the route's role was judged on any cluster: a read of the shared library, the server or the principals (§10.6)
	epoch        string
	recovery     bool
	key, ifMatch string
	expected     string // the Bronzeward-Expected-Epoch header, or empty (§7.2)
	input        input
	material     []byte // the length-prefixed request without a keyed member (§7.1)
	fingerprint  []byte
	fpKey        string         // the digest key that computed fingerprint, "transit/<key>@v<N>"; empty for SHA-256
	actID        string         // the act the mutating request records, named before prepare
	ingest       *draftIngest   // a draft update's ingestion, from its prepare to its end
	mark         *markEvidence  // a scope mark's observation and dependency check, from its prepare
	stored       *storedKey     // a first key's stored CA key, from its prepare
	handout      *signedHandout // a handout's signed file, from its prepare
}

type ctxKey struct{}

func requestOf(r *http.Request) *request { return r.Context().Value(ctxKey{}).(*request) }

// New returns the /api/v1 handler. ing, pub, exe, sg and ic are nil without a provider, and pr
// without a provider or a presenceTokenFile. epoch is the
// one this process read at its start: it owns claims and jobs under it, and under no later one
// (§5.1). With a provider, it starts the publish worker and the adoption and drift loops; with an
// executor it returns only once this process's registration exists, or life has ended. The
// ingest runners, the worker and the loops stop when life ends. A recovery start (recovery is
// true) starts none of them and serves only the entry until its entry commits (§12.2); the loops
// start at the normal restart that entry allows (execution-recovery.md §7.2). onEntry runs once a
// recovery start's entry has committed, after it owns under the new epoch.
func New(life context.Context, db *sql.DB, a Authenticator, cfg config.Auth, ex config.Execution, ing Ingester, pub *Publishers,
	exe Executor, sg Signer, pr Presence, maxCert, handoutMax time.Duration, ic *config.Ingestion, epoch string, recovery bool, onEntry func()) http.Handler {
	d := deps{ing: ing, exe: exe, sg: sg, presence: pr, maxCert: maxCert, handoutMax: handoutMax, life: life, exec: ex, preEntry: new(atomic.Bool), recoveryStart: recovery, start: epoch,
		onEntry: onEntry, entry: new(entryState)}
	d.preEntry.Store(recovery)
	if pub != nil {
		d.pub = &publishClients{meta: pub.Meta, reader: pub.Compiler, encrypter: pub.Compiler}
	}
	if ic != nil {
		d.timers = *ic
		d.owner = staging.Owner{ID: ic.Instance + "/" + strconv.Itoa(os.Getpid()) + "/" + rand.Text(), Epoch: epoch}
	}
	api := newAPI(db, a, cfg, d, options{})
	if recovery {
		return api
	}
	api.startPublisher()
	api.startAdopter()
	api.startDrifter()
	registered := api.startExecutor()
	api.startRecoveryReads()
	if registered != nil {
		// Nothing is served before the registration exists: a takeover a request asked for could
		// otherwise give this process an operation that another instance takes at once, for an owner
		// with no registration.
		select {
		case <-registered:
		case <-life.Done():
		}
	}
	return api
}

func newAPI(db *sql.DB, a Authenticator, cfg config.Auth, d deps, o options) *API {
	if o.logf == nil {
		o.logf = log.Printf
	}
	if o.dial == nil {
		o.dial = func(ctx context.Context, talosconfig []byte, endpoint string) (talos.Reader, error) {
			return talos.Dial(ctx, talosconfig, endpoint)
		}
	}
	if o.resolve == nil {
		o.resolve = discover.ResolveEndpoint
	}
	if o.nodeTimeout == 0 {
		o.nodeTimeout = nodeTimeout
	}
	if o.discoverWithin == 0 {
		o.discoverWithin = discoverDeadline
	}
	if d.life == nil {
		d.life = context.Background()
	}
	if d.maxCert == 0 {
		d.maxCert = config.DefaultMaxCertLifetime
	}
	if d.handoutMax == 0 {
		d.handoutMax = config.DefaultHandoutLifetime
	}
	if d.runs == nil {
		d.runs = &sync.WaitGroup{}
	}
	if d.wake == nil {
		d.wake = make(chan struct{}, 1)
	}
	if d.adopt == nil {
		d.adopt = make(chan struct{}, 1)
	}
	if d.dispatch == nil {
		d.dispatch = make(chan struct{}, 1)
	}
	if d.preEntry == nil {
		d.preEntry = new(atomic.Bool)
	}
	api := &API{db: db, authn: a, denied: auth.NewDenied(cfg.DeniedSubjects), tokens: auth.NewStore(db, cfg), issuer: cfg.OIDC.Issuer, lifetime: cfg.OIDC.MaxTokenLifetime,
		mux: http.NewServeMux(), d: d, o: o}
	for _, rt := range append(routes(), o.extra...) {
		api.mux.Handle(rt.method+" "+prefix+rt.pattern, api.handle(rt))
	}
	api.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		api.problem(w, requestOf(r), api.unrouted(refuse(http.StatusNotFound, "not-found", "no route")))
	})
	return api
}

// preEntryRefusal is §12.2's refusal of every request but liveness and the entry before a
// recovery start's entry commits.
func preEntryRefusal() *refusal {
	return refuse(http.StatusConflict, "recovery-mode-active",
		"this process started with the recovery-start flag serves only the recovery entry until it commits")
}

// unrouted is the refusal of a request no route takes: ref, or before a recovery start's entry
// commits, preEntryRefusal (§12.2: every request but liveness and the entry).
func (a *API) unrouted(ref *refusal) *refusal {
	if a.d.preEntry.Load() {
		return preEntryRefusal()
	}
	return ref
}

// requestIDHeader names the request on every answer (§9.1): the instance of every problem the
// request answers itself, and the identifier its log lines start with.
const requestIDHeader = "Bronzeward-Request-ID"

// ServeHTTP authenticates first, then reads the installation state for the epoch headers, then
// routes (§10: every request authenticates, an unknown path included). Every answer, a refusal of
// authentication included, carries the request's identifier and is kept out of caches (§9.1).
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := &request{id: id.New(id.Request), r: r}
	w.Header().Set(requestIDHeader, q.id)
	w.Header().Set("Cache-Control", "no-store")
	p, err := a.authn.Authenticate(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		a.o.logf("%s %s %s: %v", q.id, r.Method, r.URL.EscapedPath(), err)
		a.problem(w, q, authRefusal(err))
		return
	}
	q.principal, q.mapped = p, p.Roles
	// A mapping may name a cluster that no row holds, which covers nothing (§10.6 "The mapping"): only
	// the clusters that exist give a role, here and in every re-read. No cluster is deleted (§3), so a
	// grant needs no such check after it was written.
	if q.mappedOn, err = a.existingMapped(r.Context(), p.ClusterRoles); err != nil {
		a.o.logf("%s: the mapped clusters: %v", q.id, err)
		a.problem(w, q, refuse(http.StatusServiceUnavailable, "dependency-unavailable", "the database could not be read; nothing was committed"))
		return
	}
	// A human's stored roles are read in the statement that reads the epoch, so that the grants are
	// those of the epoch the request runs in (§10.6).
	var human, stored, onClusters string
	if p.Kind == auth.Human {
		human = p.ID
	}
	if err := a.db.QueryRowContext(r.Context(), `SELECT i.epoch, i.recovery_mode, `+auth.StoredRolesSQL+`, `+auth.StoredClusterRolesSQL+
		` FROM installation_state i`, human).Scan(&q.epoch, &q.recovery, &stored, &onClusters); err != nil {
		a.o.logf("%s: installation state: %v", q.id, err)
		a.problem(w, q, refuse(http.StatusServiceUnavailable, "dependency-unavailable", "the database could not be read; nothing was committed"))
		return
	}
	if stored != "" {
		q.principal.Roles = auth.WithStored(p.Roles, stored)
	}
	q.principal.ClusterRoles = auth.MergeClusterRoles(q.mappedOn, auth.ClusterRoles(onClusters))
	if ref := staleToken(q); ref != nil {
		a.problem(w, q, ref)
		return
	}
	setEpoch(w, q)
	// §10.3.3: a request without warden ends its human's active rules, whatever it asks.
	if ref := a.lostRole(r.Context(), q); ref != nil {
		a.problem(w, q, ref)
		return
	}
	// ServeMux would answer an unclean path with a redirect, skipping the problem document, its
	// log line and the route's role check: no route answers one.
	if p := r.URL.Path; p != cleanPath(p) {
		a.problem(w, q, a.unrouted(refuse(http.StatusNotFound, "not-found", "the path is not in clean form")))
		return
	}
	a.mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, q)))
}

// existingMapped is on without the clusters that no row holds, nil for none. A request whose token
// maps no cluster reads nothing.
func (a *API) existingMapped(ctx context.Context, on map[string][]auth.Role) (map[string][]auth.Role, error) {
	if len(on) == 0 {
		return nil, nil
	}
	rows, err := a.db.QueryContext(ctx, `SELECT id FROM cluster WHERE id = ANY($1::text[])`, slices.Collect(maps.Keys(on)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out map[string][]auth.Role
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		if out == nil {
			out = make(map[string][]auth.Role, len(on))
		}
		out[c] = on[c]
	}
	return out, rows.Err()
}

// cleanPath is ServeMux's: p with no empty, "." or ".." element, keeping a trailing slash.
func cleanPath(p string) string {
	if p == "" || p[0] != '/' {
		p = "/" + p
	}
	c := pathpkg.Clean(p)
	if strings.HasSuffix(p, "/") && c != "/" {
		c += "/"
	}
	return c
}

// staleToken refuses a service principal whose token is from an epoch other than q's (§10.2): an
// entry can commit between the token's verification and a later read of the installation state.
func staleToken(q *request) *refusal {
	if q.principal.Kind == auth.Service && q.principal.Epoch != q.epoch {
		return refuse(http.StatusUnauthorized, "unauthenticated", "")
	}
	return nil
}

func authRefusal(err error) *refusal {
	switch {
	case errors.Is(err, auth.ErrIdentityRevoked):
		return refuse(http.StatusForbidden, "identity-revoked", "")
	case errors.Is(err, auth.ErrUnavailable):
		return refuse(http.StatusServiceUnavailable, "dependency-unavailable", "authentication could not reach the identity provider or the database; nothing was committed")
	default:
		return refuse(http.StatusUnauthorized, "unauthenticated", "")
	}
}

// setEpoch writes §9.1's headers, for responses to authenticated requests only.
func setEpoch(w http.ResponseWriter, q *request) {
	w.Header().Set("Bronzeward-Epoch", q.epoch)
	if q.recovery {
		w.Header().Set("Bronzeward-Recovery-Mode", "true")
	} else {
		w.Header().Del("Bronzeward-Recovery-Mode")
	}
}

func (a *API) handle(rt *route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := requestOf(r)
		q.r, q.route = r, rt
		if ref := authorize(q); ref != nil && rt.pattern != identityPattern { // the caller's own identity needs no role (§10.3)
			a.problem(w, q, ref)
			return
		}
		// §10.6: a route that reads its cluster from the path judges its role there before it does
		// anything else; one that reads it from the body does so once the body is read (mutate).
		if rt.cluster != installationWide && !rt.cluster.fromBody() && rt.pattern != identityPattern {
			if ref := a.clusterCheck(r.Context(), q); ref != nil {
				a.problem(w, q, ref)
				return
			}
		}
		// Before its entry commits, a recovery start serves the entry only: the restored epoch is
		// still current, so nothing else is recorded or disclosed (§12.2).
		if a.d.preEntry.Load() && rt.pattern != entryPattern {
			a.problem(w, q, preEntryRefusal())
			return
		}
		// After it, the acts a recovery start does not serve wait for the normal restart (§12.2).
		if a.d.recoveryStart && rt.normalStartOnly {
			a.problem(w, q, normalStartRefusal())
			return
		}
		// A process started without the flag refuses the entry before it records anything, its
		// principal included, and replays no entry record (§12.2, §12.4).
		if rt.pattern == entryPattern && !a.d.recoveryStart {
			a.problem(w, q, notRecoveryStart())
			return
		}
		if rt.mutating() {
			if ref := preconditions(q); ref != nil {
				a.problem(w, q, ref)
				return
			}
		}
		switch {
		case rt.effect != nil:
			a.mutate(w, q)
		case rt.read != nil:
			rt.read(a, w, q)
		default:
			a.problem(w, q, refuse(http.StatusNotImplemented, "not-implemented",
				rt.method+" "+prefix+rt.pattern+" is routed and role-checked; its handler lands with the issue that owns it"))
		}
	}
}

// authorize is §10.3's check before any transaction. It records the act's role: the first
// qualifying one in the route's listed order (choice §17.20). A route that names permissions
// admits a service only if it also holds one of them (§10.3.1): they are checked after the role,
// so they never change which role the act is recorded under, and none stands in for one.
//
// authorize admits: a route that reads a cluster (§10.6) admits a role held installation-wide or on
// some cluster, and a route with none only the installation-wide one. Judging a cluster's role is
// judge, once the route has read the cluster.
func authorize(q *request) *refusal { return judge(q, "", true) }

// judge is authorize's check against the roles q's principal holds on cluster ("" for the
// installation), or, with anywhere, on any cluster too where the route reads one.
func judge(q *request, cluster string, anywhere bool) *refusal {
	rt := q.route
	if rt.humanOnly && q.principal.Kind != auth.Human {
		return refuse(http.StatusForbidden, "forbidden", "this route is for humans only").with("roles", rt.roles).with("humanOnly", true)
	}
	if rt.serviceOnly && q.principal.Kind != auth.Service {
		return refuse(http.StatusForbidden, "forbidden", "this route is for service identities only").with("roles", rt.roles).with("serviceOnly", true)
	}
	holds := func(want auth.Role) bool {
		if anywhere && rt.cluster != installationWide {
			return q.principal.HoldsAnywhere(want)
		}
		return slices.Contains(q.principal.RolesOn(cluster), want)
	}
	roles := rt.rolesFor(q.principal.Kind)
	for _, want := range roles {
		if !holds(want) {
			continue
		}
		if len(rt.permissions) > 0 && q.principal.Kind == auth.Service &&
			!slices.ContainsFunc(rt.permissions, func(p auth.Permission) bool { return slices.Contains(q.principal.Permissions, p) }) {
			return lacksPermission(rt, "this credential lacks the permission this route needs", rt.permissions...)
		}
		q.role = want
		return nil
	}
	return refuse(http.StatusForbidden, "forbidden", "no role of this credential qualifies").with("roles", roles)
}

// lacksPermission is the 403 of a service that holds a role of the route and not the permission it
// needs. One missing permission is the member `permission`; where any one of several would do,
// they are the member `permissions` (§9.4).
func lacksPermission(rt *route, detail string, missing ...auth.Permission) *refusal {
	r := refuse(http.StatusForbidden, "forbidden", detail).with("roles", rt.rolesFor(auth.Service))
	if len(missing) == 1 {
		return r.with("permission", missing[0])
	}
	return r.with("permissions", missing)
}

var keyShape = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

// expectedEpochHeader names the epoch a mutation's client expects; the lookup that finds no record
// for its key refuses any other (§7.2).
const expectedEpochHeader = "Bronzeward-Expected-Epoch"

// preconditions checks a mutating request's headers (§7.1, §9.2); none needs a transaction.
func preconditions(q *request) *refusal {
	h := q.r.Header
	switch keys := h.Values("Idempotency-Key"); {
	case len(keys) == 0 || (len(keys) == 1 && keys[0] == ""):
		return refuse(http.StatusPreconditionRequired, "idempotency-key-required", "")
	case len(keys) > 1 || !keyShape.MatchString(keys[0]):
		return refuse(http.StatusBadRequest, "invalid-request", "Idempotency-Key must be one header of 16 to 128 characters of [A-Za-z0-9_-]")
	default:
		q.key = keys[0]
	}
	if q.route.ifMatch {
		switch ms := h.Values("If-Match"); {
		case len(ms) == 0 || (len(ms) == 1 && ms[0] == ""):
			return refuse(http.StatusPreconditionRequired, "precondition-required", "")
		case len(ms) > 1:
			return refuse(http.StatusBadRequest, "invalid-request", "If-Match must be one header")
		default:
			q.ifMatch = ms[0]
		}
	}
	switch es := h.Values(expectedEpochHeader); {
	case len(es) > 1:
		return refuse(http.StatusBadRequest, "invalid-request", expectedEpochHeader+" must be one header")
	case len(es) == 1 && es[0] == "":
		return refuse(http.StatusBadRequest, "invalid-request", expectedEpochHeader+" must name an epoch")
	case len(es) == 1:
		q.expected = es[0]
	}
	return nil
}
