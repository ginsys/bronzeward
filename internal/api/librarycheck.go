package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"

	"github.com/ginsys/bronzeward/internal/compile"
)

// LibraryCheck counts what CheckLibrary found: the configurations judged, those of them refused, the
// states or machines it could not judge, and the things to know before the update, which fail nothing.
type LibraryCheck struct{ Checked, Refused, NotChecked, Noted int }

// checkedState is one state of a cluster a publication could compile: the cluster as it stands
// (draft "") or one of its open drafts.
type checkedState struct {
	cluster, name, draft, title string
	revision                    int
}

// CheckLibrary compiles, with this binary's Talos library, what the next publication of every cluster
// would: the cluster as it stands, and after each open draft; and what each adopted machine with no apply
// since was imported with (persistence-api.md §11). It takes a publication's own steps, its snapshot, its
// pinned reads and its compiler, and goes on where a publication stops, each machine on its own: a line of
// out names each configuration refused and each one it could not judge. A "note:" line names what the
// update to saved versions (§3.8) changes: an open draft, and a machine of which a save with no change
// would give another configuration or whose imported text cannot be read as settings. It writes nothing to
// the database or to a secret's path, reads no node, and no line holds a secret value. An error is one
// that ends the check, the database's or ctx's.
func CheckLibrary(ctx context.Context, db *sql.DB, pub *Publishers, out io.Writer, logf func(string, ...any)) (LibraryCheck, error) {
	var n LibraryCheck
	a := &API{db: db, o: options{logf: logf}}
	version, _, err := compile.Machinery()
	if err != nil {
		return n, err
	}
	states, err := checkedStates(ctx, db)
	if err != nil {
		return n, err
	}
	var without int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM machine m LEFT JOIN machine_state st ON st.machine = m.id
		LEFT JOIN release_machine rm ON rm.release = st.applied_release AND rm.machine = m.id
		WHERE rm.import_base_revision IS NULL`).Scan(&without); err != nil {
		return n, err
	}
	fmt.Fprintf(out, "checking the stored configurations with Talos library %s\n", version)
	for _, st := range states {
		if st.draft != "" {
			// True for the update to saved versions: the step that ends publishing from a draft
			// (ginsys/bronzeward#1733, the last one) changes it to "discard it".
			n.Noted++
			fmt.Fprintf(out, "note: cluster %s (%q), draft %s (%q): an open draft. After the update it can only be read and discarded: publish it or discard it before the update\n",
				st.cluster, st.name, st.draft, st.title)
		}
		failed := a.checkState(ctx, st, version, pub, out, &n)
		if st.draft == "" && ctx.Err() == nil {
			a.checkRelease(ctx, st, version, pub, out, &n, failed)
		}
		if err := ctx.Err(); err != nil {
			return n, err
		}
	}
	if without > 0 {
		fmt.Fprintf(out, "%d machine(s) have no applied configuration: only what their newest release and an open draft hold of them is checked\n", without)
	}
	fmt.Fprintln(out, "not covered: a machine changed outside Bronzeward since its import, and what a machine runs from an applied release that is not the newest")
	_, err = fmt.Fprintf(out, "%d checked, %d refused, %d not checked, %d to know before the update\n",
		n.Checked, n.Refused, n.NotChecked, n.Noted)
	return n, err
}

// checkedStates is every state of every cluster, a cluster's own before its drafts'.
func checkedStates(ctx context.Context, db *sql.DB) ([]checkedState, error) {
	rows, err := db.QueryContext(ctx, `SELECT c.id, c.name, '' AS draft, 0, '' FROM cluster c
		UNION ALL SELECT c.id, c.name, d.id, d.revision, d.title FROM draft d JOIN cluster c ON c.id = d.cluster WHERE d.state = 'open'
		ORDER BY 2, 1, 3`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []checkedState
	for rows.Next() {
		var s checkedState
		if err := rows.Scan(&s.cluster, &s.name, &s.draft, &s.revision, &s.title); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// It returns the machines that a line about them as they stand names as refused or not checked, "" for a
// line about the whole state.
func (a *API) checkState(ctx context.Context, st checkedState, version string, pub *Publishers, out io.Writer, n *LibraryCheck) map[string]bool {
	at := fmt.Sprintf("cluster %s (%q), ", st.cluster, st.name)
	if st.draft == "" {
		at += "as it stands"
	} else {
		at += "draft " + st.draft
	}
	// refused and notChecked write one line each. An error's text is one the server would log.
	failed, machine := map[string]bool{}, ""
	refused := func(at string, ref *refusal) {
		failed[machine] = true
		n.Refused++
		fmt.Fprintf(out, "refused: %s: %s\n", at, refusalLine(at, ref))
	}
	notChecked := func(at string, ref *refusal, err error) {
		failed[machine] = true
		n.NotChecked++
		cause := fmt.Sprint(err)
		if err == nil {
			cause = refusalLine(at, ref)
		}
		fmt.Fprintf(out, "not checked: %s: %s\n", at, cause)
	}

	j := publishJob{op: "check-library", draft: st.draft, cluster: st.cluster, draftRev: st.revision}
	s, ref, err := a.readSnapshot(ctx, j)
	if ref != nil && ref.detail == noImportBase {
		return failed // there is no configuration to check
	}
	if ref != nil || err != nil {
		notChecked(at, ref, err)
		return failed
	}
	// A publication stops where one machine's secret or source cannot be read. Here each machine reads
	// its own, so the others are still judged.
	for _, m := range s.machines {
		machine = m.machine
		at := at + ", machine " + m.machine
		if m.name != "" {
			at += fmt.Sprintf(" (%q)", m.name)
		}
		// An adopted machine runs what it was imported with until an apply. A fragment can replace a value of
		// it that this library refuses, so it is judged on its own too, unless m composes just that. A line
		// about both says so.
		adopted, all := st.draft == "" && m.adopted, at
		if adopted {
			all += ", also as imported"
		}
		if ref, _ := compileRefusal(m.machine, compile.CheckContract(version, s.contract)); ref != nil {
			n.Checked++
			refused(all, ref)
			continue
		}
		one := s
		one.machines, one.sources = []snapshotMachine{m}, map[string]storedSource{m.importBase: s.sources[m.importBase]}
		for _, frv := range m.fragments {
			one.sources[frv] = s.sources[frv]
		}
		if adopted {
			one.sources[m.root] = s.sources[m.root]
		}
		pins, ref, err := a.readPinned(ctx, j, one, pub.Meta, pub.Compiler)
		if ref != nil || err != nil {
			notChecked(all, ref, err)
			continue
		}
		judge := func(at string, m snapshotMachine) {
			// Only the texts that m composes: a fragment over a bound leaves the import alone judged.
			own := one
			own.sources = map[string]storedSource{m.importBase: one.sources[m.importBase]}
			for _, frv := range m.fragments {
				own.sources[frv] = one.sources[frv]
			}
			sources, ref, err := a.compileSources(own, pins)
			if ref == nil && err == nil {
				_, _, ref, err = a.compileMachine(m, own, sources)
			}
			if err != nil {
				notChecked(at, nil, err)
				return
			}
			n.Checked++
			if ref != nil {
				refused(at, ref)
			}
		}
		if !adopted || m.root == m.importBase && len(m.fragments) == 0 {
			judge(all, m)
			continue
		}
		judge(at, m)
		// What stops the import alone says nothing of the machine as it stands: its release keeps its line.
		standing := failed[machine]
		m.importBase, m.fragments = m.root, nil
		judge(at+", as imported", m)
		failed[machine] = standing
	}
	return failed
}

// checkRelease judges the cluster's newest release, the version that a save starts from (§3.8): each
// machine's imported text alone, and whether the release's own texts still give the configuration that it
// holds. A release that does not compose is refused or not checked, where no line of failed says so.
func (a *API) checkRelease(ctx context.Context, st checkedState, version string, pub *Publishers, out io.Writer,
	n *LibraryCheck, failed map[string]bool) {
	cluster := fmt.Sprintf("cluster %s (%q)", st.cluster, st.name)
	const composing = ", as its newest release composes it"
	s, digests, ref, err := a.newestRelease(ctx, st.cluster)
	if ref != nil || err != nil {
		if !failed[""] {
			n.NotChecked++
			cause := fmt.Sprint(err)
			if err == nil {
				cause = refusalLine(cluster, ref)
			}
			fmt.Fprintf(out, "not checked: %s%s: %s\n", cluster, composing, cause)
		}
		return
	}
	j := publishJob{op: "check-library", cluster: st.cluster}
	for _, m := range s.machines {
		if ctx.Err() != nil {
			return
		}
		at := cluster + ", machine " + m.machine
		if m.name != "" {
			at += fmt.Sprintf(" (%q)", m.name)
		}
		silent := failed[""] || failed[m.machine]
		notChecked := func(ref *refusal, err error) {
			if silent {
				return
			}
			n.NotChecked++
			cause := fmt.Sprint(err)
			if err == nil {
				cause = refusalLine(at, ref)
			}
			fmt.Fprintf(out, "not checked: %s%s: %s\n", at, composing, cause)
		}
		refused := func(ref *refusal) {
			if silent {
				return
			}
			n.Refused++
			fmt.Fprintf(out, "refused: %s%s (publish the cluster once with the previous release's servers, with this machine in the release, and check again): %s\n",
				at, composing, refusalLine(at, ref))
		}

		unread, err := importUnreadable(m, s.sources[m.importBase])
		if err != nil {
			notChecked(nil, err)
			continue
		}
		if unread {
			n.Noted++
			fmt.Fprintf(out, "note: %s: its imported text cannot be read as settings, or is over a size or nesting bound: after the update a change that reaches this machine is refused. The only way is to change the node outside Bronzeward and import it again\n", at)
		}

		if ref, _ := compileRefusal(m.machine, compile.CheckContract(version, s.contract)); ref != nil {
			n.Checked++
			refused(ref)
			continue
		}
		one := s
		one.machines, one.sources = []snapshotMachine{m}, map[string]storedSource{m.importBase: s.sources[m.importBase]}
		for _, frv := range m.fragments {
			one.sources[frv] = s.sources[frv]
		}
		pins, ref, err := a.readPinned(ctx, j, one, pub.Meta, pub.Compiler)
		if ref != nil || err != nil {
			notChecked(ref, err)
			continue
		}
		var digest [32]byte
		var compiled compile.Compiled
		sources, ref, err := a.compileSources(one, pins)
		if ref == nil && err == nil {
			compiled, _, ref, err = a.compileMachine(m, one, sources)
		}
		if ref == nil && err == nil {
			digest, err = compiled.Materialized().Digest()
		}
		if err != nil {
			notChecked(nil, err)
			continue
		}
		n.Checked++
		switch {
		case ref != nil:
			refused(ref)
		case !bytes.Equal(digest[:], digests[m.machine]):
			n.Noted++
			fmt.Fprintf(out, "note: %s: a version saved with no change gives this machine another configuration than its newest release: read its first plan after the update before you approve it\n", at)
		}
	}
}

// newestRelease reads the cluster's newest release as a snapshot of the machines and texts it composes,
// under their present names, with the digest of each configuration it holds. A cluster with no release
// has no machine here.
func (a *API) newestRelease(ctx context.Context, cluster string) (snapshot, map[string][]byte, *refusal, error) {
	var s snapshot
	digests := map[string][]byte{}
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return s, nil, nil, err
	}
	defer func() { _ = tx.Rollback() }() // it writes nothing
	r := &snapshotReader{ctx: ctx, tx: tx, j: publishJob{cluster: cluster}}
	// A saved cluster is left out: its releases also hold own texts (release_own_text), which this does not
	// read. The step that builds the save must add them here.
	var release string
	err = tx.QueryRowContext(ctx, `SELECT r.id, r.contract FROM release r JOIN cluster c ON c.id = r.cluster
		WHERE r.cluster = $1 AND NOT c.saved ORDER BY r.published_at DESC LIMIT 1`, cluster).Scan(&release, &s.contract)
	if errors.Is(err, sql.ErrNoRows) {
		return s, digests, nil, nil
	} else if err != nil {
		return s, nil, nil, err
	}
	err = r.query(`SELECT m.id, rm.mode, coalesce(m.name, ''), rm.import_base_revision, coalesce(rm.assignment_revision, ''),
			coalesce(i.machine_role, ''), rm.configuration_digest
		FROM release_machine rm JOIN machine m ON m.id = rm.machine
			JOIN import_base_revision i ON i.id = rm.import_base_revision
		WHERE rm.release = $1 ORDER BY m.id`, func(row *sql.Rows) error {
		var m snapshotMachine
		var digest []byte
		err := row.Scan(&m.machine, &m.mode, &m.name, &m.importBase, &m.assignment, &m.role, &digest)
		s.machines, digests[m.machine] = append(s.machines, m), digest
		return err
	}, release)
	if err != nil {
		return s, nil, nil, err
	}
	for i := range s.machines {
		m := &s.machines[i]
		if m.fragments, err = releaseFragments(ctx, tx, releaseRecord{release: release, assignment: m.assignment}, m.machine); err != nil {
			return s, nil, nil, err
		}
	}
	if s.sources, err = r.readSources(s.machines); err != nil {
		return s, nil, nil, err
	}
	var ref *refusal
	if s.caKey, ref, err = r.pinCAKey(s.sources); err != nil || ref != nil {
		return s, nil, ref, err
	}
	s.recorded, err = r.readRecorded(s.sources)
	return s, digests, nil, err
}

// importUnreadable says whether m's imported text alone cannot be read as settings (compilation.md §6.4,
// not-settings), or is over a bound. It reads the text as the comparison does.
func importUnreadable(m snapshotMachine, source storedSource) (bool, error) {
	at, texts, err := storedTexts(standingMachine{
		snapshotMachine: snapshotMachine{machine: m.machine, importBase: m.importBase, role: m.role},
		sources:         map[string]storedSource{m.importBase: source}})
	if isOverBounds(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	answer := placedAnswer{texts: texts}
	if !answer.mark(0) {
		return true, nil
	}
	read, err := readAsPlaces(at, texts)
	return read.unread == unreadText, err
}

// refusalLine is a publication's refusal on the line that at begins: its detail, then its members by
// name, the message last and with its line breaks as spaces.
func refusalLine(at string, ref *refusal) string {
	members := maps.Clone(ref.extra)
	if m, ok := members["machine"].(string); ok && strings.Contains(at, m) {
		delete(members, "machine")
	}
	message, _ := members["message"].(string)
	delete(members, "message")
	line := strings.TrimPrefix(ref.detail, "Publication refused: ")
	if len(members) > 0 {
		if b, err := json.Marshal(members); err == nil {
			line += " " + string(b)
		}
	}
	if message != "" {
		line += " " + strings.Join(strings.Fields(message), " ")
	}
	return line
}
