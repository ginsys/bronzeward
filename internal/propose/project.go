package propose

import (
	"slices"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
)

// Applied is the Applied release's composition of one machine, as the check reads it
// (compilation.md §6.2), and where the machine's own selections of each layer start in it.
type Applied struct {
	Side compile.EquivalenceSide
	// Start is, for each layer, the index in Side.Fragments of the first fragment the assignment itself
	// selects in that layer: after the pins of the profiles it selects in the layer, before its own
	// fragments (compilation.md §6 step 1). A layer it selects nothing in still has one.
	Start map[string]int
}

// Insert is one proposed fragment as the machine's assignment would select it.
type Insert struct {
	Layer    string
	Fragment ingest.Sanitized
}

// layerOrder is composition order (compilation.md §6 step 1).
var layerOrder = []string{"global", "site", LayerCluster, LayerRole, "workload", "override"}

// Thinned is the base without the leaves at paths, the root a machine's thinning is derived from
// (persistence-api.md §3.2.2). It takes more paths than a request may: the leaves are the server's own.
func Thinned(base ingest.Sanitized, paths []string) (ingest.Sanitized, error) {
	return ingest.ThinMany(base.Documents(), base.Declarations(), paths)
}

// Projected is the proposed result (compilation.md §6.3): the Applied release's record with the thinned
// base, and each inserted fragment first among the assignment's own selections of its layer. The
// machine's other fragments, its hostname and its keys are as the release recorded them.
func Projected(a Applied, thin ingest.Sanitized, in []Insert) compile.EquivalenceSide {
	side := a.Side
	side.Base = thin
	side.Fragments = slices.Clone(a.Side.Fragments)
	// Later layers first, so that an index of an earlier layer is not moved by an insert after it.
	ordered := slices.Clone(in)
	slices.SortStableFunc(ordered, func(x, y Insert) int { return slices.Index(layerOrder, y.Layer) - slices.Index(layerOrder, x.Layer) })
	for _, ins := range ordered {
		side.Fragments = slices.Insert(side.Fragments, a.Start[ins.Layer], ins.Fragment)
	}
	return side
}
