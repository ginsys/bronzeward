package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"strings"

	"github.com/ginsys/bronzeward/internal/compile"
)

// LibraryCheck counts what CheckLibrary found: the configurations judged, those of them refused, and the
// states or machines it could not judge.
type LibraryCheck struct{ Checked, Refused, NotChecked, Noted int }

// checkedState is one state of a cluster a publication could compile: the cluster as it stands
// (draft "") or one of its open drafts.
type checkedState struct {
	cluster, name, draft string
	revision             int
}

// CheckLibrary compiles, with this binary's Talos library, what the next publication of every cluster
// would: the cluster as it stands, and after each open draft; and what each adopted machine with no apply
// since was imported with (persistence-api.md §11). It takes a publication's own steps, its snapshot, its
// pinned reads and its compiler, and goes on where a publication stops, each machine on its own: a line of
// out names each configuration refused and each one it could not judge. It writes nothing to the database
// or to a secret's path, reads no node, and no line holds a secret value. An error is one that ends the
// check, the database's or ctx's.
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
		a.checkState(ctx, st, version, pub, out, &n)
		if err := ctx.Err(); err != nil {
			return n, err
		}
	}
	if without > 0 {
		fmt.Fprintf(out, "%d machine(s) have no applied configuration: only an open draft's import of one is checked\n", without)
	}
	fmt.Fprintln(out, "not covered: a machine changed outside Bronzeward since its import, and what a machine runs from an applied release that is not the newest")
	_, err = fmt.Fprintf(out, "%d checked, %d refused, %d not checked, %d to know before the update\n",
		n.Checked, n.Refused, n.NotChecked, n.Noted)
	return n, err
}

// checkedStates is every state of every cluster, a cluster's own before its drafts'.
func checkedStates(ctx context.Context, db *sql.DB) ([]checkedState, error) {
	rows, err := db.QueryContext(ctx, `SELECT c.id, c.name, '' AS draft, 0 FROM cluster c
		UNION ALL SELECT c.id, c.name, d.id, d.revision FROM draft d JOIN cluster c ON c.id = d.cluster WHERE d.state = 'open'
		ORDER BY 2, 1, 3`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []checkedState
	for rows.Next() {
		var s checkedState
		if err := rows.Scan(&s.cluster, &s.name, &s.draft, &s.revision); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (a *API) checkState(ctx context.Context, st checkedState, version string, pub *Publishers, out io.Writer, n *LibraryCheck) {
	at := fmt.Sprintf("cluster %s (%q), ", st.cluster, st.name)
	if st.draft == "" {
		at += "as it stands"
	} else {
		at += "draft " + st.draft
	}
	// refused and notChecked write one line each. An error's text is one the server would log.
	refused := func(at string, ref *refusal) {
		n.Refused++
		fmt.Fprintf(out, "refused: %s: %s\n", at, refusalLine(at, ref))
	}
	notChecked := func(at string, ref *refusal, err error) {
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
		return // there is no configuration to check
	}
	if ref != nil || err != nil {
		notChecked(at, ref, err)
		return
	}
	// A publication stops where one machine's secret or source cannot be read. Here each machine reads
	// its own, so the others are still judged.
	for _, m := range s.machines {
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
		m.importBase, m.fragments = m.root, nil
		judge(at+", as imported", m)
	}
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
