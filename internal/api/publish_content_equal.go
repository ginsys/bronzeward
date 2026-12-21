package api

import (
	"bytes"
	"context"
	"database/sql"
	"errors"

	"github.com/ginsys/bronzeward/internal/compile"
)

// contentEqualApplied decides, for one machine of the release rel being published, whether the release
// equals in content the release the machine has Applied (persistence-api.md §17.87, ginsys/bronzeward#1557).
// It answers the Applied digest the release was found equal to, or nil.
//
// Publication cannot decrypt the Applied artifact, so it compares what both releases keep: their redacted
// configurations, by the form-only comparison, and the sources they were built from. Every condition must
// hold, and a doubt is nil:
//   - the machine's Applied was set by an operation, and its digest is its Applied release's own (an adoption
//     is neither, even where the import base happens to hold the release's bytes),
//   - both releases hold a redacted configuration, and the digests differ,
//   - both hold the same import base and the same assignment revision, and recorded the same hostname (its
//     source and the name the compiler filled),
//   - every profile and fragment the assignment selects is the same revision in both. A source no selection
//     names does not enter, so a change to a fragment another machine selects leaves this machine equal.
//
// It reads the new release's stored sources, so it runs after they are written, in the publish transaction,
// under the machine_state lock that keeps Applied from moving.
func contentEqualApplied(ctx context.Context, tx *sql.Tx, rel string, m unitMachine) ([]byte, error) {
	var releaseDigest, appliedDigest []byte
	var appliedRelease, appliedImport, appliedAssignment string
	var appliedRedacted, appliedHostName sql.NullString
	var appliedHostSource string
	// A thinned import base records no verdict (§3.2.2): no node was read to make it.
	err := tx.QueryRowContext(ctx, `SELECT s.applied_release, s.applied_digest, rm.configuration_digest, rm.import_base_revision,
			coalesce(rm.assignment_revision, ''), rm.redacted, rm.hostname_source, rm.hostname_name
		FROM machine_state s
		JOIN release_machine rm ON rm.release = s.applied_release AND rm.machine = s.machine
		WHERE s.machine = $1 AND s.applied_digest IS NOT NULL AND s.applied_source = 'operation'
		  AND NOT EXISTS (SELECT FROM import_base_revision b WHERE b.id = $2 AND b.parent IS NOT NULL)`, m.machine, m.importBase).
		Scan(&appliedRelease, &appliedDigest, &releaseDigest, &appliedImport, &appliedAssignment, &appliedRedacted, &appliedHostSource, &appliedHostName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(appliedDigest, releaseDigest) || bytes.Equal(appliedDigest, m.configuration[:]) {
		return nil, nil
	}
	// A machine with no assignment (both empty) composes its import base alone: no source enters.
	if m.redacted == nil || !appliedRedacted.Valid || appliedImport != m.importBase || appliedAssignment != m.assignment {
		return nil, nil
	}
	// The filled hostname is masked in the redacted text where it equals the value of a secret reference, so two
	// names can read as one token: the hostname each release recorded tells a rename.
	if appliedHostSource != string(m.hostname.Source) || appliedHostName.String != m.hostname.Name {
		return nil, nil
	}
	if !compile.SameContent([]byte(appliedRedacted.String), []byte(*m.redacted)) {
		return nil, nil
	}
	var same bool
	if err := tx.QueryRowContext(ctx, `SELECT
		NOT EXISTS (SELECT FROM assignment_revision_profile a WHERE a.revision = $3 AND NOT EXISTS (
			SELECT FROM release_source x JOIN release_source y ON y.profile_revision = x.profile_revision
			WHERE x.release = $1 AND x.kind = 'profile' AND x.name = a.profile
			  AND y.release = $2 AND y.kind = 'profile' AND y.name = a.profile))
		AND NOT EXISTS (SELECT FROM assignment_revision_fragment a WHERE a.revision = $3 AND NOT EXISTS (
			SELECT FROM release_source x JOIN fragment_revision f ON f.id = x.fragment_revision
			JOIN release_source y ON y.fragment_revision = x.fragment_revision
			WHERE x.release = $1 AND x.name = a.fragment AND f.layer = a.layer
			  AND (x.scope = 'cluster' OR x.adoption_revision IS NOT NULL)
			  AND y.release = $2 AND (y.scope = 'cluster' OR y.adoption_revision IS NOT NULL)))`,
		appliedRelease, rel, m.assignment).Scan(&same); err != nil {
		return nil, err
	}
	if !same {
		return nil, nil
	}
	return appliedDigest, nil
}
