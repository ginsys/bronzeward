package api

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
