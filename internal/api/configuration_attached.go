package api

import (
	"context"
	"database/sql"
	"maps"
	"slices"
)

// configurationAttached is a fragment that machines of the answer have attached by itself (persistence-api.md
// §3.1.2): their assignments name it, whether or not a profile of theirs brings it too.
type configurationAttached struct {
	Fragment string   `json:"fragment"` // the name, as a profile's pins and a line's source give it
	Revision string   `json:"revision"`
	Machines []string `json:"machines"`
}

// attachedOf reads the fragments that the machines' assignments name, by name. A name that the view holds no
// revision of has no line, as a profile's has none. It asks one statement for one machine as for a hundred.
func attachedOf(ctx context.Context, tx *sql.Tx, machines []standingMachine) ([]configurationAttached, error) {
	out := []configurationAttached{}
	if len(machines) == 0 {
		return out, nil
	}
	r := machines[0].view // one view reads them all
	assignments := make([]string, 0, len(machines))
	for _, m := range machines {
		assignments = append(assignments, m.assignment)
	}
	named := map[string][]string{} // assignment revision -> fragment names
	err := r.query(`SELECT DISTINCT revision, fragment FROM assignment_revision_fragment WHERE revision = ANY ($1)`,
		func(row *sql.Rows) error {
			var asr, name string
			err := row.Scan(&asr, &name)
			named[asr] = append(named[asr], name)
			return err
		}, assignments)
	if err != nil {
		return nil, err
	}
	at := map[string][]string{} // fragment name -> machines
	for _, m := range machines {
		for _, name := range named[m.assignment] {
			at[name] = append(at[name], m.machine)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(at)) {
		if revision := r.states["fragment"][name].revision; revision != "" {
			out = append(out, configurationAttached{Fragment: name, Revision: revision, Machines: at[name]})
		}
	}
	return out, nil
}
