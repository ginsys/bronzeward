package api

import (
	"context"
	"database/sql"
	"net/http"
)

// releaseOrigin is what a publication commit (T3) reads of the thing a release is made from, and
// writes to it. The commit asks in the order of these methods, and the order of the locks it takes
// is part of that (persistence-api.md §6.2). A draft is the one origin. A saved version
// (ginsys/bronzeward#1733) is to be the second: its draft is the cluster's save draft, which the
// commit names in the release's content, in the search for a release that exists already and in the
// insert of the release row, as it names a publication's draft.
type releaseOrigin interface {
	// heads are the source heads the release changes or uses. A save changes only assignment
	// heads, each at the first save that covers its machine.
	heads(ctx context.Context, tx *sql.Tx, u releaseUnit) ([]sourceHead, error)
	// bases are each machine's import base in use (§3.2), read under the machine state locks. For
	// the machines with a thinned one, thinned lists them, and moved holds the parent and the root
	// now where they differ (§3.2.2). A save takes a waiting import, else the newest version's.
	bases(ctx context.Context, tx *sql.Tx) (bases map[string]string, moved map[string][2]string, thinned []string, err error)
	// pins are the shared revisions a proposed shared profile is checked against (§3.1.1). A save
	// has none.
	pins(ctx context.Context, tx *sql.Tx) ([]sharedPin, error)
	// lock takes the origin's own row locks, after the source locks and before the operation's.
	// admit refuses an origin that no longer is what the release was compiled from; the commit asks
	// it after it has looked for a release of this origin that exists already.
	lock(ctx context.Context, tx *sql.Tx) (admit func() (*refusal, error), err error)
	// checkMoved refuses what the moved heads no longer allow. A save adds no name to a scope.
	checkMoved(ctx context.Context, tx *sql.Tx) (*refusal, error)
	// equalApplied is the Applied digest that release was found equal in content to for m, nil for
	// none (§17.87). It is asked after the release's sources are written.
	equalApplied(ctx context.Context, tx *sql.Tx, release string, m unitMachine) ([]byte, error)
	// write records what the origin keeps of the release's machines, after their rows and before
	// their dependencies.
	write(ctx context.Context, tx *sql.Tx, release string, u releaseUnit) error
	// compositions are, for each machine of the release, the sources that its configuration is
	// composed of: source revision -> is the base. It is asked after write.
	compositions(ctx context.Context, tx *sql.Tx, release string) (map[string]map[string]bool, error)
	// close records on the origin that release was made from it.
	close(ctx context.Context, tx *sql.Tx, release string) error
}

// draftOrigin is the draft a publication bound.
type draftOrigin struct{ j publishJob }

// heads are those the draft's entries name, which it changes (ruling R9), and those the snapshot
// used unchanged. The draft's revision, checked under its lock, holds the entries, since every
// draft update moves it.
func (o draftOrigin) heads(ctx context.Context, tx *sql.Tx, u releaseUnit) ([]sourceHead, error) {
	heads, err := draftHeads(ctx, tx, o.j.draft)
	if err != nil {
		return nil, err
	}
	for _, h := range u.unchanged {
		heads = append(heads, sourceHead{kind: h.kind, key: h.name, head: h.head, revision: h.revision, base: h.headRevision,
			adopted: h.adopted, pinned: h.pinned})
	}
	return heads, nil
}

func (o draftOrigin) bases(ctx context.Context, tx *sql.Tx) (map[string]string, map[string][2]string, []string, error) {
	bases := map[string]string{}
	moved := map[string][2]string{}
	var thinned []string
	rows, err := tx.QueryContext(ctx, `SELECT m.id, coalesce(`+importBaseInUse+`, ''),
			coalesce(eb.parent, ''), coalesce(rb.id, '')
		FROM machine_state st
		JOIN machine m ON m.id = st.machine`+importBaseJoins+`
		WHERE m.cluster = $2 ORDER BY m.id`, o.j.draft, o.j.cluster)
	if err != nil {
		return nil, nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var m, b, parent, root string
		if err := rows.Scan(&m, &b, &parent, &root); err != nil {
			return nil, nil, nil, err
		}
		bases[m] = b
		if parent != "" {
			thinned = append(thinned, m)
		}
		if parent != "" && parent != root {
			moved[m] = [2]string{parent, root}
		}
	}
	return bases, moved, thinned, rows.Err()
}

func (o draftOrigin) pins(ctx context.Context, tx *sql.Tx) ([]sharedPin, error) {
	return sharedPins(ctx, tx, o.j.draft)
}

// lock takes the draft's row. A saved cluster is read after the machine states are locked, so a save
// that held them is seen (§11.1).
func (o draftOrigin) lock(ctx context.Context, tx *sql.Tx) (func() (*refusal, error), error) {
	var state string
	var revision int
	if err := tx.QueryRowContext(ctx, `SELECT state, revision FROM draft WHERE id = $1 FOR UPDATE`, o.j.draft).
		Scan(&state, &revision); err != nil {
		return nil, err
	}
	return func() (*refusal, error) {
		if ref, err := savedCluster(ctx, tx, o.j.cluster); ref != nil || err != nil {
			return ref, err
		}
		switch {
		case state != "open":
			return refuse(http.StatusConflict, "conflict", "the draft is no longer open").with("draft", o.j.draft), nil
		case revision != o.j.draftRev:
			return refuse(http.StatusConflict, "conflict", "the draft moved after the publication bound it").
				with("draft", o.j.draft), nil
		}
		return nil, nil
	}, nil
}

func (o draftOrigin) checkMoved(ctx context.Context, tx *sql.Tx) (*refusal, error) {
	return checkOneScope(ctx, tx, o.j.draft)
}

func (o draftOrigin) equalApplied(ctx context.Context, tx *sql.Tx, release string, m unitMachine) ([]byte, error) {
	return contentEqualApplied(ctx, tx, release, m)
}

// write is nothing: a draft's release has its sources and its machines, which the commit writes.
func (o draftOrigin) write(context.Context, *sql.Tx, string, releaseUnit) error { return nil }

// compositions are, for each machine, its import base, the fragments its assignment's profiles pin
// and those its assignment selects, read from the release's rows that this transaction wrote (ruling
// R20).
func (o draftOrigin) compositions(ctx context.Context, tx *sql.Tx, release string) (map[string]map[string]bool, error) {
	compositions := map[string]map[string]bool{}
	err := eachQueried(ctx, tx, `SELECT m.machine, m.import_base_revision, true FROM release_machine m WHERE m.release = $1
		UNION SELECT m.machine, p.fragment_revision, false FROM release_machine m
			JOIN assignment_revision_profile a ON a.revision = m.assignment_revision
			JOIN release_source s ON s.release = m.release AND s.kind = 'profile' AND s.name = a.profile
			JOIN profile_revision_fragment p ON p.revision = s.profile_revision
			WHERE m.release = $1
		UNION SELECT m.machine, s.fragment_revision, false FROM release_machine m
			JOIN assignment_revision_fragment a ON a.revision = m.assignment_revision
			JOIN release_source s ON s.release = m.release AND s.kind = 'fragment' AND s.name = a.fragment
			WHERE m.release = $1 AND s.fragment_revision IS NOT NULL
				AND (s.scope = 'cluster' OR s.adoption_revision IS NOT NULL)`, release, func(row *sql.Rows) error {
		var machine, revision string
		var base bool
		if err := row.Scan(&machine, &revision, &base); err != nil {
			return err
		}
		if compositions[machine] == nil {
			compositions[machine] = map[string]bool{}
		}
		compositions[machine][revision] = base
		return nil
	})
	return compositions, err
}

// close publishes the draft.
func (o draftOrigin) close(ctx context.Context, tx *sql.Tx, release string) error {
	_, err := tx.ExecContext(ctx, `UPDATE draft SET state = 'published', release = $2, revision = revision + 1,
		etag_token = $3 WHERE id = $1`, o.j.draft, release, etagToken())
	return err
}
