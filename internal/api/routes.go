package api

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/ginsys/bronzeward/internal/auth"
)

// route is one row of persistence-api.md §9.2.
type route struct {
	method, pattern string      // pattern is under prefix, in net/http's syntax
	roles           []auth.Role // the qualifying roles, in the route's listed order (§10.3, choice §17.20)
	humanOnly       bool        // automation is refused whatever its roles (§10.3)
	serviceOnly     bool        // a human is refused whatever its roles: the caller's own service identity acts (§10.3.1)
	ifMatch         bool        // If-Match is required
	exclusive       bool        // the transaction takes the installation state FOR UPDATE (§5)
	normalStartOnly bool        // a recovery start refuses it after its entry too (ruling X3, §12.2)
	query           []string    // a list's query parameters, limit and cursor first (§9.1), which page refuses any other; a batch read's one
	requiredQuery   []string    // the query parameters a request must carry, among query: a batch read's
	action          string      // the act's action (§10.5)
	// scoped marks a mutating route that takes the scope query (§9.2), which query lists.
	scoped bool
	// permissions are those of which a service needs one beside a role of the route; a human needs
	// the role only (§10.3.1). The five inventory routes name `inventory`; the first-key supply and
	// the talos-access read name the two key rights, and the supply asks for one of them again once
	// it knows whether a key is stored (§3.4).
	permissions []auth.Permission
	// keyed names the body member that carries unextracted input: the request is fingerprinted
	// with the digest key (§7.1), its input implements keyedInput, and that member is left out
	// of the canonical body the rest of the fingerprint covers. Empty for SHA-256.
	keyed string
	// readOnly marks a POST that only reads, because what it reads from is a body: it takes no
	// Idempotency-Key and no expected epoch, records no act and no idempotency record, and has no
	// replay (§9.2, POST /discoveries). It is a read route, so it needs read and no effect.
	readOnly bool
	input    func() input
	// prepare runs after the key's lookup and before the transaction; it may write its own
	// short transaction, as §10's first-use insert does.
	prepare func(ctx context.Context, a *API, q *request) error
	effect  effectFunc // a mutating route's transaction body
	read    readFunc   // a read route
}

func (rt *route) mutating() bool { return rt.method != http.MethodGet && !rt.readOnly }

// entryPattern is recovery-mode entry's route, the one a recovery start serves before its entry
// commits (§12.2).
const entryPattern = "/recovery/entries"

// effectFunc is a mutating route's work inside its transaction (§5): after the key lock and the
// installation state, before the act and the record.
type effectFunc func(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error)

type readFunc func(a *API, w http.ResponseWriter, q *request)

// result is what an effect commits and answers.
type result struct {
	status         int
	location, etag string
	body           any
	subjects       []string // the act's subject identifiers
	operation      string   // a 202's operation, recorded with the idempotency record (§7.1)
	// stored, when set, is the status and body the idempotency record keeps and a repeat answers,
	// in place of status and body: for an answer that carries a secret, which no record may hold
	// (§15 item 10). Only the committing request answers with status and body.
	stored *storedResult
	// atActOrder runs once the act-order lock, the transaction's last (§5 rule 5), is held, before
	// body is encoded: the writes whose recorded time must follow every lock wait (rule 4). It may
	// complete body, and writes only rows whose references the effect already holds locked.
	atActOrder func(ctx context.Context, tx *sql.Tx) error
	// afterCommit runs once, after this request's own COMMIT is confirmed, outside the
	// transaction; never for a rolled-back attempt or a replay.
	afterCommit func()
}

var anyRole = []auth.Role{auth.Viewer, auth.Author, auth.Publisher, auth.Approver, auth.RecoveryAdmin}

// routes returns §9.2's table in its order. A route with neither effect nor read answers
// 501 not-implemented until the issue that owns it lands (overview decision 1).
func routes() []*route {
	g := func(p string) *route { return &route{method: http.MethodGet, pattern: p, roles: anyRole} }
	m := func(method, p string, roles ...auth.Role) *route {
		return &route{method: method, pattern: p, roles: roles}
	}
	human := func(rt *route) *route { rt.humanOnly = true; return rt }
	// inventory admits a service only with the inventory permission beside a role of the route (§10.3.1).
	inventory := func(rt *route) *route { rt.permissions = []auth.Permission{auth.Inventory}; return rt }
	// keyRight admits a service with either key right beside a role of the route (§10.3.1).
	keyRight := func(rt *route) *route {
		rt.permissions = []auth.Permission{auth.FirstKey, auth.KeyReplacement}
		return rt
	}
	ifm := func(rt *route) *route { rt.ifMatch = true; return rt }
	readOnlyPost := func(rt *route, in func() input) *route { rt.readOnly, rt.input = true, in; return rt }
	exclusive := func(rt *route) *route { rt.exclusive = true; return rt }
	normal := func(rt *route) *route { rt.normalStartOnly = true; return rt }
	const post, put, del = http.MethodPost, http.MethodPut, http.MethodDelete
	author, publisher, approver, recovery := auth.Author, auth.Publisher, auth.Approver, auth.RecoveryAdmin

	read := func(rt *route, fn readFunc) *route { rt.read = fn; return rt }
	// list is a paged read: limit, cursor and its filters (§9.1).
	list := func(p string, fn readFunc, filters ...string) *route {
		rt := read(g(p), fn)
		rt.query = append([]string{"limit", "cursor"}, filters...)
		return rt
	}
	// batch is an unpaged read of the identifiers its one parameter names, required and repeated
	// (§9.2).
	batch := func(p string, fn readFunc, param string) *route {
		rt := read(g(p), fn)
		rt.query, rt.requiredQuery = []string{param}, []string{param}
		return rt
	}

	rs := []*route{
		list("/clusters", listClusters), read(g("/clusters/{id}"), getCluster),
		list("/machines", listMachines, "cluster"), read(g("/machines/{id}"), getMachine),
		read(g("/machines/{id}/position"), getPosition),
		list("/machines/{id}/observations", listObservations), list("/machines/{id}/timeline", listTimeline, "order"),
	}
	for _, kind := range []string{"fragment", "profile", "assignment"} {
		rs = append(rs, list("/"+kind+"s", sourceReads["/"+kind+"s"]), read(g("/"+kind+"s/{id}"), sourceReads["/"+kind+"s/{id}"]),
			list("/"+kind+"s/{id}/revisions", sourceReads["/"+kind+"s/{id}/revisions"]),
			read(g("/"+kind+"-revisions/{id}"), sourceReads["/"+kind+"-revisions/{id}"]))
	}
	rs = append(rs,
		list("/fragments/{id}/adoptions", adoptionsRead("fragment"), "behind"),
		list("/profiles/{id}/adoptions", adoptionsRead("profile"), "behind"),
		read(g("/drafts/{id}/impact"), getImpact),
		list("/drafts", listDrafts), read(g("/drafts/{id}"), getDraft),
		list("/ingestions", listIngestions, "state", "machine"), read(g("/ingestions/{id}"), getIngestion), list("/releases", listReleases),
		read(g("/releases/{id}"), getRelease), read(g("/releases/{id}/machines/{m}/review"), getReview),
		list("/plans", listPlans, "state", "machine"), read(g("/plans/{id}"), getPlan), read(g("/approvals/{id}"), getApproval),
		list("/approval-rules", listRules, "cluster", "state"), read(g("/approval-rules/{id}"), getRule),
		list("/operations", listOperations, "plan", "machine", "state", "kind"),
		read(g("/operations/{id}"), getOperation), list("/operations/{id}/events", getOperationEvents),
		list("/acts", listActs), read(g("/recovery"), getRecovery),
		list("/dependencies", listDependencies, "class"), read(g("/dependencies/{id}"), getDependency),
		list("/dependencies/{id}/releases", dependencyReleases), list("/dependencies/{id}/alerts", listAlerts(true)),
		list("/dependency-alerts", listAlerts(false)), read(&route{method: http.MethodGet, pattern: identityPattern}, getIdentity),
		batch("/principals", getPrincipals, "id"), read(g("/server"), getServer),
		ingestionStart().on(ifm(human(m(post, "/ingestions", author)))),
		read(human(m(http.MethodGet, "/ingestions/{id}/review", author)), getIngestionReview),
		read(keyRight(m(http.MethodGet, "/clusters/{id}/talos-access", author)), getTalosAccess),
		read(human(m(http.MethodGet, "/import-base-revisions/{id}", author)), getImportBase),
		read(human(m(http.MethodGet, "/import-base-revisions/{id}/document", author)), getImportBaseDocument),
		ingestionMark().on(human(m(post, "/ingestions/{id}/marks", author))),
		ingestionContinuation().on(human(m(post, "/ingestions/{id}/continuations", author))),
		ingestionTakeover().on(human(m(post, "/ingestions/{id}/takeovers", author))),
		ingestionAbandonment().on(human(m(post, "/ingestions/{id}/abandonments", author))),
		clusterCreation().on(inventory(m(post, "/clusters", author))),
		machineInventory().on(inventory(m(post, "/machines", author))),
		endpointReplacement().on(inventory(m(post, "/machines/{id}/talos-endpoints", author))),
		nameReplacement().on(inventory(m(post, "/machines/{id}/names", author))),
		firstKeySupply().on(keyRight(m(post, "/clusters/{id}/first-keys", author))),
		read(inventory(readOnlyPost(m(post, "/discoveries", author), func() input { return &discoveryInput{} })), postDiscovery),
		draftCreation().on(m(post, "/drafts", author)),
	)
	rs = append(rs,
		fragmentUpdate().on(ifm(m(put, "/drafts/{id}/fragments/{name}", author))),
		fragmentRemoval().on(ifm(m(del, "/drafts/{id}/fragments/{name}", author))),
		profileUpdate().on(ifm(m(put, "/drafts/{id}/profiles/{name}", author))),
		profileRemoval().on(ifm(m(del, "/drafts/{id}/profiles/{name}", author))),
		assignmentUpdate().on(ifm(m(put, "/drafts/{id}/assignments/{machine}", author))),
		assignmentRemoval().on(ifm(m(del, "/drafts/{id}/assignments/{machine}", author))),
		adoptionUpdateRoute().on(ifm(m(put, "/drafts/{id}/adoptions/{kind}/{name}", author))),
		adoptionRemovalRoute().on(ifm(m(del, "/drafts/{id}/adoptions/{kind}/{name}", author))),
		detachmentRoute().on(ifm(m(post, "/drafts/{id}/adoptions/{kind}/{name}/detachments", author))),
	)
	rs = append(rs,
		draftDiscard().on(ifm(m(post, "/drafts/{id}/discard", author))),
		publicationRequest().on(ifm(m(post, "/drafts/{id}/publications", publisher))),
		normal(planCreation().on(m(post, "/plans", publisher))),
		// The creator is a publisher (choice §17.22); whether this one created the plan is the
		// handler's check, in its transaction (§10.3).
		planCancellation().on(m(post, "/plans/{id}/cancellations", publisher, approver, recovery)),
		normal(planApproval().on(human(m(post, "/plans/{id}/approvals", approver)))),
		approvalRevocation().on(m(post, "/approvals/{id}/revocations", approver, recovery)),
		normal(ruleWriting().on(human(m(post, "/approval-rules", approver)))),
		ruleRevocation().on(human(m(post, "/approval-rules/{id}/revocations", approver))),
		machineFreeze().on(m(post, "/machines/{id}/freezes", author, publisher, approver, recovery)),
		normal(machineUnfreeze().on(m(post, "/machines/{id}/unfreezes", approver))),
		recoveryEntry(), exclusive(exitRoute().on(human(m(post, exitPattern, recovery)))),
		scopeMarkRoute().on(human(m(post, "/recovery/scopes/{machine}/marks", recovery))),
		scopeReleaseRoute().on(human(m(post, "/recovery/scopes/{machine}/releases", recovery))),
		scopeAccountingRoute().on(human(m(post, "/recovery/accountings", recovery))),
		accountingDecisionRoute().on(human(m(post, "/operations/{id}/attempts/{attempt}/accountings", recovery))),
		operationTakeover().on(human(m(post, "/operations/{id}/takeovers", recovery))),
		operationResolution().on(human(m(post, "/operations/{id}/resolutions", recovery))),
		identityRevocations(),
		tokenRenewals(),
	)
	return rs
}
