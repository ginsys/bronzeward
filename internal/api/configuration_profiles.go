package api

import (
	"context"
	"database/sql"
)

// configurationProfile is a profile that stands at a machine of the answer (persistence-api.md §3.1.2): the
// revision that the cluster's view holds of its name, what that revision pins and which machines have it.
type configurationProfile struct {
	ID        string                         `json:"id"` // of the head, which attach and detach take
	Name      string                         `json:"name"`
	Revision  string                         `json:"revision"`
	Number    int                            `json:"number"`
	Cluster   *string                        `json:"cluster"` // null for the library's
	Fragments []configurationProfileFragment `json:"fragments"`
	Machines  []string                       `json:"machines"`
}

type configurationProfileFragment struct {
	Fragment string  `json:"fragment"`
	Revision string  `json:"revision"`
	Number   int     `json:"number"`
	Cluster  *string `json:"cluster"`
}

// profilesOf reads the profiles that the machines' assignments select, by name. A selected name that the
// view holds no revision of has no line: it is a fault of each of its machines that has an import base. It
// asks the same statements for one machine as for a hundred.
func profilesOf(ctx context.Context, tx *sql.Tx, machines []standingMachine) ([]configurationProfile, error) {
	out := []configurationProfile{}
	if len(machines) == 0 {
		return out, nil
	}
	r := machines[0].view // one view reads them all
	assignments := make([]string, 0, len(machines))
	for _, m := range machines {
		assignments = append(assignments, m.assignment)
	}
	selected := map[string][]string{} // assignment revision -> profile names
	err := r.query(`SELECT revision, profile FROM assignment_revision_profile WHERE revision = ANY ($1)`,
		func(row *sql.Rows) error {
			var asr, name string
			err := row.Scan(&asr, &name)
			selected[asr] = append(selected[asr], name)
			return err
		}, assignments)
	if err != nil {
		return nil, err
	}
	at := map[string][]string{} // profile revision -> machines
	var revisions []string
	for _, m := range machines {
		for _, name := range selected[m.assignment] {
			prv := r.states["profile"][name].revision
			if prv == "" {
				continue
			}
			if at[prv] == nil {
				revisions = append(revisions, prv)
			}
			at[prv] = append(at[prv], m.machine)
		}
	}
	err = r.query(`SELECT v.id, h.id, v.name, v.number, v.cluster,
			coalesce(f.name, ''), coalesce(f.id, ''), coalesce(f.number, 0), f.cluster
		FROM profile_revision v
		JOIN profile h ON h.owner = v.owner AND h.name = v.name
		LEFT JOIN profile_revision_fragment p ON p.revision = v.id
		LEFT JOIN fragment_revision f ON f.id = p.fragment_revision
		WHERE v.id = ANY ($1) ORDER BY v.name, p.position`, func(row *sql.Rows) error {
		var p configurationProfile
		var f configurationProfileFragment
		if err := row.Scan(&p.Revision, &p.ID, &p.Name, &p.Number, &p.Cluster,
			&f.Fragment, &f.Revision, &f.Number, &f.Cluster); err != nil {
			return err
		}
		if len(out) == 0 || out[len(out)-1].Revision != p.Revision {
			p.Fragments, p.Machines = []configurationProfileFragment{}, at[p.Revision]
			out = append(out, p)
		}
		if f.Revision != "" {
			last := &out[len(out)-1]
			last.Fragments = append(last.Fragments, f)
		}
		return nil
	}, revisions)
	if err != nil {
		return nil, err
	}
	return out, nil
}
