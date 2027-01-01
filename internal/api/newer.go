package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/contract"
)

// A release holds its cluster's Talos contract, and its machine may run that minor or a newer listed
// one (compilation.md §10.2). A newer one must not change a Kubernetes version that nobody named, so
// every test of a running minor asks contract.Supported with what the release's configuration names
// and which Kubernetes version it holds.

// runningMinor is the Talos minor of observation o's running version, "v1.15" for "v1.15.0".
const runningMinor = `substring(o.running_version FROM '^v[0-9]+\.[0-9]+')`

// planRelease is what decides which running minors take the release a plan sends to its machine.
type planRelease struct {
	contract, kubernetes string
	unnamed              []string // the components left to Talos's default image
	unread               bool     // the release shows no configuration, so no name is known
}

// readPlanRelease reads plan's release. Its image names are read from the redacted configuration the
// release holds; where there is none, or it does not read, an image counts as unnamed.
func readPlanRelease(ctx context.Context, tx *sql.Tx, plan string) (planRelease, error) {
	var r planRelease
	var redacted string
	if err := tx.QueryRowContext(ctx, `SELECT rl.contract, rl.kubernetes_version, coalesce(rm.redacted, '')
		FROM plan p JOIN release rl ON rl.id = p.release JOIN release_machine rm ON rm.release = p.release AND rm.machine = p.machine
		WHERE p.id = $1`, plan).Scan(&r.contract, &r.kubernetes, &redacted); err != nil {
		return r, err
	}
	n, err := compile.ImageNaming(redacted)
	r.unnamed, r.unread = n.Unnamed, err != nil || redacted == ""
	return r, nil
}

// leftUnnamed reports whether the release leaves an image to its default, or may.
func (r planRelease) leftUnnamed() bool { return r.unread || len(r.unnamed) > 0 }

// takes are the running minors that take the release.
func (r planRelease) takes() []string {
	return contract.Supported.Takes(r.contract, r.kubernetes, r.leftUnnamed())
}

// cause is the refusal of evidence that shows the running minor, "" where it takes the release. It
// says what to do; it holds versions and component names, never a value of the configuration.
func (r planRelease) cause(running string) string {
	machine := "the machine runs Talos " + running
	switch contract.Supported.Judge(running, r.contract, r.kubernetes, r.leftUnnamed()) {
	case "":
		return ""
	case contract.Older:
		return machine + fmt.Sprintf(", older than the release's %s; upgrade it to %s or a newer supported version, then plan again",
			r.contract, r.contract)
	case contract.Unlisted:
		return machine + ", which this Bronzeward does not support; a newer Bronzeward may"
	case contract.Unnamed:
		if r.unread {
			return machine + ", and whether the release names its Kubernetes images cannot be read; publish a new version, then plan again"
		}
		return machine + fmt.Sprintf(" and the release names no image for the %s; publish a version that names Kubernetes %s, "+
			"then plan again", inWords(r.unnamed), r.kubernetes)
	case contract.Kubernetes:
		return machine + fmt.Sprintf(", which does not take the release's Kubernetes %s; upgrade Kubernetes outside Bronzeward, "+
			"import the machine again, publish, then plan again", r.kubernetes)
	default:
		return "the evidence shows no running Talos version"
	}
}

// compiledImages is what a machine's compiled configuration says about Kubernetes, for the test of a
// machine on a newer Talos. The zero value is before the compile, which judges the minor alone.
type compiledImages struct {
	kubernetes string   // the version the machine's configuration comes to
	unnamed    []string // the components left to Talos's default image
	record     string   // the version the release records, which a refusal says to name
}

// versionRefusal is the cause and the sentence of a publication's refusal of a machine that runs the
// minor running, both "" where it takes what is published.
func versionRefusal(machine, running, cluster string, c compiledImages) (cause, detail string) {
	head := fmt.Sprintf("Publication refused: machine %s runs Talos %s", machine, running)
	switch contract.Supported.Judge(running, cluster, c.kubernetes, len(c.unnamed) > 0) {
	case "":
		return "", ""
	case contract.Older:
		return "minor-mismatch", head + fmt.Sprintf(", older than the cluster's %s; upgrade it to %s or a newer supported version.",
			cluster, cluster)
	case contract.Unlisted:
		return "minor-mismatch", head + ", which this Bronzeward does not support; a newer Bronzeward may."
	case contract.Unnamed:
		return "unnamed-image", head + fmt.Sprintf(" and its configuration names no image for the %s; name Kubernetes %s for them first.",
			inWords(c.unnamed), c.record)
	case contract.Kubernetes:
		return "unsupported-kubernetes", head + fmt.Sprintf(", which does not take Kubernetes %s; upgrade Kubernetes outside "+
			"Bronzeward, import the machine again and publish.", c.kubernetes)
	default:
		return "minor-mismatch", "Publication refused by its node evidence check."
	}
}

// inWords is the names as a sentence lists them.
func inWords(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// imageNameRefusal refuses a publication that leaves unnamed an image that the machine's newest
// release names: it would go back to a default that nobody chose. A release with no readable redacted
// configuration names none. The caller holds the machine's lock, which orders the machine's releases.
func imageNameRefusal(ctx context.Context, tx *sql.Tx, m unitMachine) (*refusal, error) {
	if len(m.images.Unnamed) == 0 {
		return nil, nil
	}
	var redacted, name string
	err := tx.QueryRowContext(ctx, `SELECT coalesce(rm.redacted, ''), coalesce(m.name, '') FROM release_machine rm
		JOIN release rl ON rl.id = rm.release JOIN machine m ON m.id = rm.machine
		WHERE rm.machine = $1 ORDER BY rl.published_at DESC LIMIT 1`, m.machine).Scan(&redacted, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	before, err := compile.ImageNaming(redacted)
	if err != nil {
		return nil, nil
	}
	var removed []string
	for _, image := range m.images.Unnamed {
		if slices.Contains(before.Named, image) {
			removed = append(removed, image)
		}
	}
	if len(removed) == 0 {
		return nil, nil
	}
	return refuse(http.StatusUnprocessableEntity, "validation-failed",
		fmt.Sprintf("Publication refused: the newest release of machine %s names an image for the %s and this one does not; "+
			"name it in the machine's own text, a fragment or a profile (the version may change).",
			machineLabel(name, m.machine), inWords(removed))).
		with("machine", m.machine).with("rule", "publication-version").with("cause", "image-name-removed"), nil
}
