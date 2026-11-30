package auth

import (
	"slices"
	"testing"
)

// §10.6 "A request's roles": the mapped roles and the stored ones together, each with every role
// below it, in ladder order; neither source removes what the other grants.
func TestWithStored(t *testing.T) {
	publisher := []Role{Viewer, Author, Publisher}
	for _, c := range []struct {
		name   string
		mapped []Role
		stored string
		want   []Role
	}{
		{"neither", nil, "", nil},
		{"mapped alone", publisher, "", publisher},
		{"stored alone", nil, "publisher", publisher},
		{"stored above mapped", []Role{Viewer}, "author,publisher", publisher},
		{"mapped above stored", publisher, "viewer", publisher},
		{"stored admin", []Role{Viewer}, "admin,viewer", allRoles},
	} {
		if got := WithStored(c.mapped, c.stored); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v; want %v", c.name, got, c.want)
		}
	}
}
