package api

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
)

// route is one row of persistence-api.md §9.2.
type route struct {
	method, pattern string // pattern is under prefix, in net/http's syntax
	// roles are the qualifying roles in the route's listed order (§10.3, choice §17.20): from the
	// route's floor up (atLeast). On a route with permissions they are a human's (rolesFor).
	roles []auth.Role
	// cluster is where the route finds the cluster its role is checked on (§10.6); none: installation-wide.
	cluster clusterSource
	// libraryWrite marks a draft entry route that may write or remove a library entry, which needs
	// author installation-wide; libraryPublish marks a publication, which needs publisher
	// installation-wide where the draft holds a library entry (§10.6 "The library").
	libraryWrite, libraryPublish bool
	humanOnly                    bool     // automation is refused whatever its roles (§10.3)
	serviceOnly                  bool     // a human is refused whatever its roles: the caller's own service identity acts (§10.3.1)
	ifMatch                      bool     // If-Match is required
	exclusive                    bool     // the transaction takes the installation state FOR UPDATE (§5)
	normalStartOnly              bool     // a recovery start refuses it after its entry too (ruling X3, §12.2)
	query                        []string // a list's query parameters, limit and cursor first (§9.1), which page refuses any other; a batch read's one
	requiredQuery                []string // the query parameters a request must carry, among query
	action                       string   // the act's action (§10.5)
	// scoped marks a mutating route that takes the scope query (§9.2), and base, a removal, one that
	// takes the baseRevision query, an identifier of this kind; adopted marks an adoption removal or
	// a detachment, which takes the adoptedRevision query, a fragment's or a profile's revision by
	// the path's kind; query lists all three.
	scoped  bool
	base    id.Prefix
	adopted bool
	// permissions are those of which a service needs one beside a role of the route; a human needs
	// the role only (§10.3.1). The five inventory routes name `inventory`; the first-key supply and
	// the talos-access read name the two key rights, and the supply asks for one of them again once
	// it knows whether a key is stored (§3.4).
	permissions []auth.Permission
	// serviceFloor is the lowest role that admits a service where it is not the human's (§3.1.3).
	serviceFloor auth.Role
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
	// replayGuard judges, before a stored answer is returned, the role the route's transaction judges per
	// resource of its body, which clusterCheck cannot (§10.6): a person who lost the role on one of them is
	// refused, not answered the stored 201.
	replayGuard func(ctx context.Context, db rowsQuerier, q *request) error
	effect      effectFunc // a mutating route's transaction body
	read        readFunc   // a read route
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
	subjects       []string   // the act's subject identifiers
	change         *changeAct // what a write of a change that waits records beside them (§10.5)
	operation      string     // a 202's operation, recorded with the idempotency record (§7.1)
	// actAt, when set, is the time the act row records, read after the act-order lock, in place of the
	// transaction's start: a route whose answer carries a time of its own (T5k) has the audit trail agree with it.
	actAt *time.Time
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
	// job is the ingest job the request claims, handed to the runner as afterCommit is. A stopping
	// server claims none: the request is refused and commits nothing (§11 rule 10).
	job *job
}

var anyRole = []auth.Role{auth.Viewer, auth.Author, auth.Publisher, auth.Warden, auth.Admin}

// atLeast lists floor and every role above it. The first of them that a credential's effective
// roles hold is floor, so an act records the lowest role that admits it (§10.3.4, choice §17.60).
func atLeast(floor auth.Role) []auth.Role { return anyRole[slices.Index(anyRole, floor):] }

// rolesFor are the roles that qualify a caller of kind k. On a route with permissions a service,
// which never holds warden, qualifies from author (§10.3.4), and on a route with a serviceFloor
// from that role; the listed roles are a human's.
func (rt *route) rolesFor(k auth.Kind) []auth.Role {
	if k == auth.Service && rt.serviceFloor != "" {
		return atLeast(rt.serviceFloor)
	}
	if k == auth.Service && len(rt.permissions) > 0 {
		return []auth.Role{auth.Author, auth.Publisher}
	}
	return rt.roles
}

// routes returns §9.2's table in its order. A route with neither effect nor read answers
// 501 not-implemented until the issue that owns it lands (overview decision 1).
func routes() []*route {
	g := func(p string) *route { return &route{method: http.MethodGet, pattern: p, roles: anyRole} }
	m := func(method, p string, floor auth.Role) *route {
		return &route{method: method, pattern: p, roles: atLeast(floor)}
	}
	human := func(rt *route) *route { rt.humanOnly = true; return rt }
	// services sets a floor of their own for services.
	services := func(floor auth.Role, rt *route) *route { rt.serviceFloor = floor; return rt }
	// floored raises a read's floor above viewer.
	floored := func(floor auth.Role, rt *route) *route { rt.roles = atLeast(floor); return rt }
	// inventory admits a service only with the inventory permission beside a role of rolesFor (§10.3.1).
	inventory := func(rt *route) *route { rt.permissions = []auth.Permission{auth.Inventory}; return rt }
	// keyRight admits a service with either key right beside a role of rolesFor (§10.3.1).
	keyRight := func(rt *route) *route {
		rt.permissions = []auth.Permission{auth.FirstKey, auth.KeyReplacement}
		return rt
	}
	ifm := func(rt *route) *route { rt.ifMatch = true; return rt }
	readOnlyPost := func(rt *route, in func() input) *route { rt.readOnly, rt.input = true, in; return rt }
	library := func(rt *route) *route { rt.libraryWrite = true; return rt }
	publishing := func(rt *route) *route { rt.libraryPublish = true; return rt }
	exclusive := func(rt *route) *route { rt.exclusive = true; return rt }
	normal := func(rt *route) *route { rt.normalStartOnly = true; return rt }
	const post, put, del = http.MethodPost, http.MethodPut, http.MethodDelete
	author, publisher, warden, admin := auth.Author, auth.Publisher, auth.Warden, auth.Admin

	read := func(rt *route, fn readFunc) *route { rt.read = fn; return rt }
	// list is a paged read: limit, cursor and its filters (§9.1).
	list := func(p string, fn readFunc, filters ...string) *route {
		rt := read(g(p), fn)
		rt.query = append([]string{"limit", "cursor"}, filters...)
		return rt
	}
	// batch is an unpaged read with one required parameter (§9.2): the identifiers it names, repeated,
	// or the one machine of a comparison.
	batch := func(p string, fn readFunc, param string) *route {
		rt := read(g(p), fn)
		rt.query, rt.requiredQuery = []string{param}, []string{param}
		return rt
	}
	// eitherOf is an unpaged read with parameters of which the read itself checks what stands together.
	eitherOf := func(p string, fn readFunc, params ...string) *route {
		rt := read(g(p), fn)
		rt.query = params
		return rt
	}

	// An item read, and a list under one resource, judges viewer on the resource's cluster (§10.6
	// "Reads and lists"). A list of rows of several clusters admits a role on any cluster and holds
	// the rows of the clusters its reader may read (readable). The dependency reads, GET /acts and
	// GET /recovery keep the installation-wide role.
	rows := func(rt *route) *route { return scopedTo(fromRows, rt) }
	rs := []*route{
		rows(list("/clusters", listClusters)), scopedTo(fromCluster, read(g("/clusters/{id}"), getCluster)),
		scopedTo(fromCluster, read(g("/clusters/{id}/document-kinds"), getDocumentKinds)),
		scopedTo(fromCluster, read(g("/clusters/{id}/unnamed-images"), getUnnamedImages)),
		scopedTo(fromCluster, eitherOf("/clusters/{id}/configuration", getConfiguration, "machine", "place", "cards")),
		rows(list("/machines", listMachines, "cluster")), scopedTo(fromMachine, read(g("/machines/{id}"), getMachine)),
		scopedTo(fromMachine, read(g("/machines/{id}/position"), getPosition)),
		scopedTo(fromMachine, list("/machines/{id}/observations", listObservations)),
		scopedTo(fromMachine, list("/machines/{id}/timeline", listTimeline, "order")),
	}
	// A shared fragment or profile belongs to no cluster: a role on any cluster reads it (clusterOf).
	for _, kind := range []struct {
		name           string
		head, revision clusterSource
	}{{"fragment", fromFragment, fromFragmentRevision}, {"profile", fromProfile, fromProfileRevision},
		{"assignment", fromAssignment, fromAssignmentRevision}} {
		p := "/" + kind.name
		rs = append(rs, rows(list(p+"s", sourceReads[p+"s"])), scopedTo(kind.head, read(g(p+"s/{id}"), sourceReads[p+"s/{id}"])),
			scopedTo(kind.head, list(p+"s/{id}/revisions", sourceReads[p+"s/{id}/revisions"])),
			scopedTo(kind.revision, read(g(p+"-revisions/{id}"), sourceReads[p+"-revisions/{id}"])))
	}
	rs = append(rs,
		scopedTo(fromFragment, list("/fragments/{id}/adoptions", adoptionsRead("fragment"), "behind")),
		scopedTo(fromProfile, list("/profiles/{id}/adoptions", adoptionsRead("profile"), "behind")),
		scopedTo(fromDraft, read(g("/drafts/{id}/impact"), getImpact)),
		rows(list("/drafts", listDrafts)), scopedTo(fromDraft, read(g("/drafts/{id}"), getDraft)),
		rows(list("/ingestions", listIngestions, "state", "machine")), scopedTo(fromIngestion, read(g("/ingestions/{id}"), getIngestion)),
		rows(list("/releases", listReleases)),
		scopedTo(fromRelease, read(g("/releases/{id}"), getRelease)),
		scopedTo(fromRelease, read(g("/releases/{id}/machines/{m}/review"), getReview)),
		// A POST that only reads (§3.2.3): any role of the cluster, then each import base's own read.
		read(scopedTo(fromRelease, human(readOnlyPost(m(http.MethodPost, "/releases/{id}/machines/{m}/equivalence-checks", auth.Viewer), nil))), postEquivalenceCheck),
		rows(list("/plans", listPlans, "state", "machine")), scopedTo(fromPlan, read(g("/plans/{id}"), getPlan)),
		scopedTo(fromApproval, read(g("/approvals/{id}"), getApproval)),
		rows(list("/approval-rules", listRules, "cluster", "state")), scopedTo(fromRule, read(g("/approval-rules/{id}"), getRule)),
		list("/grants", listGrants, "principal", "state"), read(g("/grants/{id}"), getGrant),
		// The record of a past deletion is installation-wide, as the deletion was (§3.6).
		list("/cluster-deletions", listClusterDeletions), read(g("/cluster-deletions/{id}"), getClusterDeletionRecord),
		rows(list("/operations", listOperations, "plan", "machine", "state", "kind")),
		scopedTo(fromOperation, read(g("/operations/{id}"), getOperation)),
		scopedTo(fromOperation, list("/operations/{id}/events", getOperationEvents)),
		list("/acts", listActs), read(g("/recovery"), getRecovery),
		list("/dependencies", listDependencies, "class"), read(g("/dependencies/{id}"), getDependency),
		list("/dependencies/{id}/releases", dependencyReleases), list("/dependencies/{id}/alerts", listAlerts(true)),
		list("/dependency-alerts", listAlerts(false)), read(&route{method: http.MethodGet, pattern: identityPattern}, getIdentity),
		// A role on any cluster reads the principals' names and the server (§10.6, owner decision).
		scopedTo(onAnyCluster, batch("/principals", getPrincipals, "id")),
		// Every identity, for choosing the one to revoke: only an admin revokes, a person (choice §17.88).
		human(floored(admin, list("/identities", listIdentities))),
		scopedTo(onAnyCluster, read(g("/server"), getServer)),
		ingestionStart().on(scopedTo(fromBodyMachine, ifm(human(m(post, "/ingestions", warden))))),
		read(scopedTo(fromIngestion, human(m(http.MethodGet, "/ingestions/{id}/review", warden))), getIngestionReview),
		read(scopedTo(fromCluster, keyRight(m(http.MethodGet, "/clusters/{id}/talos-access", warden))), getTalosAccess),
		read(scopedTo(fromCluster, human(m(http.MethodGet, "/clusters/{id}/proposals", author))), getProposals),
		read(scopedTo(fromImportBase, human(m(http.MethodGet, "/import-base-revisions/{id}", author))), getImportBase),
		read(scopedTo(fromImportBase, human(m(http.MethodGet, "/import-base-revisions/{id}/document", author))), getImportBaseDocument),
		copyHide().on(scopedTo(fromImportBase, human(m(post, "/import-base-revisions/{id}/hides", warden)))),
		ingestionMark().on(scopedTo(fromIngestion, human(m(post, "/ingestions/{id}/marks", warden)))),
		ingestionContinuation().on(scopedTo(fromIngestion, human(m(post, "/ingestions/{id}/continuations", warden)))),
		ingestionTakeover().on(scopedTo(fromIngestion, human(m(post, "/ingestions/{id}/takeovers", warden)))),
		ingestionAbandonment().on(scopedTo(fromIngestion, human(m(post, "/ingestions/{id}/abandonments", warden)))),
		clusterCreation().on(inventory(m(post, "/clusters", warden))),
		machineInventory().on(scopedTo(fromBodyCluster, inventory(m(post, "/machines", warden)))),
		endpointReplacement().on(scopedTo(fromMachine, inventory(m(post, "/machines/{id}/talos-endpoints", warden)))),
		nameReplacement().on(scopedTo(fromMachine, inventory(m(post, "/machines/{id}/names", warden)))),
		firstKeySupply().on(scopedTo(fromCluster, keyRight(m(post, "/clusters/{id}/first-keys", warden)))),
		talosconfigHandout().on(scopedTo(fromCluster, human(m(post, "/clusters/{id}/talosconfigs", warden)))),
		kubeconfigHandout().on(scopedTo(fromCluster, human(m(post, "/clusters/{id}/kubeconfigs", warden)))),
		read(inventory(readOnlyPost(m(post, "/discoveries", warden), func() input { return &discoveryInput{} })), postDiscovery),
		draftCreation().on(scopedTo(fromBodyCluster, m(post, "/drafts", author))),
		scopedTo(fromCluster, list("/clusters/{id}/versions", listVersions)),
		scopedTo(fromCluster, read(g("/clusters/{id}/versions/{release}"), getVersion)),
		scopedTo(fromCluster, list("/clusters/{id}/changes", listChanges)),
		scopedTo(fromCluster, batch("/clusters/{id}/changes/comparison", getComparison, "machine")),
		changeWrite().on(scopedTo(fromCluster, m(post, "/clusters/{id}/changes", author))),
		changeUndo().on(scopedTo(fromCluster, m(del, "/clusters/{id}/changes/{change}", author))),
		// A deletion is installation-wide and a person's (§3.6). It takes the installation state FOR
		// UPDATE, so no request or job writes a record of the cluster while it runs.
		read(human(m(http.MethodGet, "/clusters/{id}/deletion", admin)), getClusterDeletion),
		clusterDeletion().on(exclusive(human(m(post, "/clusters/{id}/deletions", admin)))),
	)
	rs = append(rs,
		fragmentUpdate().on(library(ifm(scopedTo(fromDraft, m(put, "/drafts/{id}/fragments/{name}", author))))),
		fragmentRemoval().on(library(ifm(scopedTo(fromDraft, m(del, "/drafts/{id}/fragments/{name}", author))))),
		profileUpdate().on(library(ifm(scopedTo(fromDraft, m(put, "/drafts/{id}/profiles/{name}", author))))),
		profileRemoval().on(library(ifm(scopedTo(fromDraft, m(del, "/drafts/{id}/profiles/{name}", author))))),
		assignmentUpdate().on(ifm(scopedTo(fromDraft, m(put, "/drafts/{id}/assignments/{machine}", author)))),
		assignmentRemoval().on(ifm(scopedTo(fromDraft, m(del, "/drafts/{id}/assignments/{machine}", author)))),
		importBaseThinning().on(ifm(scopedTo(fromDraft, human(m(put, "/drafts/{id}/import-bases/{machine}", warden))))),
		proposalAcceptance().on(ifm(scopedTo(fromDraft, human(m(post, "/drafts/{id}/proposal-acceptances", warden))))),
		adoptionUpdateRoute().on(ifm(scopedTo(fromDraft, m(put, "/drafts/{id}/adoptions/{kind}/{name}", author)))),
		adoptionRemovalRoute().on(ifm(scopedTo(fromDraft, m(del, "/drafts/{id}/adoptions/{kind}/{name}", author)))),
		detachmentRoute().on(ifm(scopedTo(fromDraft, m(post, "/drafts/{id}/adoptions/{kind}/{name}/detachments", author)))),
		// Saving in the library (§3.1.3): installation-wide, a person's from author and a service's
		// from publisher.
		librarySave().on(services(publisher, m(put, "/library/fragments/{name}", author))),
		libraryRemoval().on(services(publisher, m(del, "/library/fragments/{name}", author))),
		libraryProfileSave().on(services(publisher, m(put, "/library/profiles/{name}", author))),
		libraryProfileRemoval().on(services(publisher, m(del, "/library/profiles/{name}", author))),
	)
	rs = append(rs,
		draftDiscard().on(ifm(scopedTo(fromDraft, m(post, "/drafts/{id}/discard", author)))),
		publicationRequest().on(publishing(ifm(scopedTo(fromDraft, m(post, "/drafts/{id}/publications", publisher))))),
		normal(planCreation().on(scopedTo(fromBodyMachine, m(post, "/plans", publisher)))),
		// The creator is a publisher (choice §17.22); whether this one created the plan is the
		// handler's check, in its transaction (§10.3).
		planCancellation().on(scopedTo(fromPlan, m(post, "/plans/{id}/cancellations", publisher))),
		normal(planApproval().on(scopedTo(fromPlan, human(m(post, "/plans/{id}/approvals", warden))))),
		// The person's warden role on each plan's cluster is judged in the handler, as the cluster of each plan is read
		// there; the route admits a warden of any cluster (§10.6).
		normal(planApprovalsTogether().on(scopedTo(onAnyCluster, human(m(post, "/approvals", warden))))),
		normal(planApplyStart().on(scopedTo(fromPlan, human(m(post, "/plans/{id}/apply-starts", warden))))),
		approvalRevocation().on(scopedTo(fromApproval, m(post, "/approvals/{id}/revocations", warden))),
		normal(ruleWriting().on(scopedTo(fromBodyCluster, human(m(post, "/approval-rules", warden))))),
		ruleRevocation().on(scopedTo(fromRule, human(m(post, "/approval-rules/{id}/revocations", warden)))),
		machineFreeze().on(scopedTo(fromMachine, m(post, "/machines/{id}/freezes", author))),
		normal(machineUnfreeze().on(scopedTo(fromMachine, m(post, "/machines/{id}/unfreezes", warden)))),
		recoveryEntry(), exclusive(exitRoute().on(human(m(post, exitPattern, admin)))),
		scopeMarkRoute().on(human(m(post, "/recovery/scopes/{machine}/marks", admin))),
		scopeReleaseRoute().on(human(m(post, "/recovery/scopes/{machine}/releases", admin))),
		scopeAccountingRoute().on(human(m(post, "/recovery/accountings", admin))),
		accountingDecisionRoute().on(human(m(post, "/operations/{id}/attempts/{attempt}/accountings", admin))),
		operationTakeover().on(human(m(post, "/operations/{id}/takeovers", admin))),
		operationResolution().on(human(m(post, "/operations/{id}/resolutions", admin))),
		identityRevocations(),
		tokenRenewals(),
		grantCreation().on(human(m(post, "/grants", admin))),
		grantRevocation().on(human(m(post, "/grants/{id}/revocations", admin))),
	)
	return rs
}
