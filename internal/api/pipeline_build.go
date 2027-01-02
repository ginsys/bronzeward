package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"runtime"
	"slices"
	"time"

	"github.com/ginsys/bronzeward/internal/classify"
	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
)

// publishClients are a publication's provider identities (compilation.md §1): the metadata
// identity's classifications, and the compiler identity's pinned reads and artifact encryption.
type publishClients struct {
	meta      compile.MetadataReader
	reader    compile.PinnedReader
	encrypter compile.ArtifactEncrypter
}

// buildRelease is compilation.md §6 and §11 for j up to the hand-off: the draft's snapshot, and
// compileRelease of it.
func (a *API) buildRelease(ctx context.Context, j publishJob, c publishClients) (releaseUnit, *refusal, error) {
	s, ref, err := a.readSnapshot(ctx, j)
	if err != nil || ref != nil {
		return releaseUnit{}, ref, err
	}
	if err := a.step("publish-snapshot"); err != nil {
		return releaseUnit{}, nil, err
	}
	return a.compileRelease(ctx, j, s, c)
}

// compileRelease compiles a snapshot, whatever it was read from: the pins classified and read, each
// covered machine compiled in its platform mode, the renderer record (§10.2), the provenance,
// effective and reproduction records (§8.2, §9), and every artifact encrypted under one artifact
// key. It holds no transaction: T3 re-checks what it read. A refusal is the publication's failure
// (ruling R33); an error is the server's.
func (a *API) compileRelease(ctx context.Context, j publishJob, s snapshot, c publishClients) (releaseUnit, *refusal, error) {
	version, checksum, err := compile.Machinery()
	err = a.fault("machinery", err)
	if err != nil {
		return releaseUnit{}, nil, err
	}
	if ref, err := compileRefusal("", compile.CheckContract(version, s.contract)); ref != nil || err != nil {
		return releaseUnit{}, ref, err
	}
	observations, ref, err := a.publicationObservations(ctx, j, s)
	if err != nil || ref != nil {
		return releaseUnit{}, ref, err
	}
	if err := a.step("publish-observations"); err != nil {
		return releaseUnit{}, nil, err
	}
	pins, ref, err := a.readPinned(ctx, j, s, c.meta, c.reader)
	if err != nil || ref != nil {
		return releaseUnit{}, ref, err
	}
	if err := a.step("publish-pins"); err != nil { // the resolved values held
		return releaseUnit{}, nil, err
	}
	sources, ref, err := a.compileSources(s, pins)
	if err != nil || ref != nil {
		return releaseUnit{}, ref, err
	}

	u := releaseUnit{unchanged: s.unchanged, statuses: pins.statuses}
	var kubernetes, first string // the version of the first machine, and what names that machine
	var firstUnset bool
	var differs *refusal          // the first machine whose version differs, said after the tests of a newer Talos
	var named string              // the version of the first machine that sets a kubelet image
	var versions []compiledImages // of u.machines, in order
	var claims []nodeClaim
	artifacts := make([]compile.Materialized, 0, len(s.machines))
	for _, m := range s.machines {
		compiled, k, ref, err := a.compileMachine(m, s, sources)
		if ref != nil || err != nil {
			return releaseUnit{}, ref, err
		}
		if kubernetes == "" {
			kubernetes, first, firstUnset = k, machineLabel(m.name, m.machine), compiled.KubeletImageUnset()
		} else if k != kubernetes && differs == nil {
			// Both versions are release tags that the redacted configuration or the contract's list holds.
			detail := fmt.Sprintf("Publication refused: the covered machines' configurations come to different Kubernetes versions: "+
				"%s for machine %s and %s for machine %s.", kubernetes, first, k, machineLabel(m.name, m.machine))
			if firstUnset || compiled.KubeletImageUnset() {
				detail += " A configuration that sets no kubelet image counts as its contract's default version."
			}
			differs = refuse(http.StatusUnprocessableEntity, "validation-failed", detail).
				with("machine", m.machine).with("rule", string(compile.RuleKubernetes))
		}
		if named == "" && !compiled.KubeletImageUnset() {
			named = k
		}
		um, err := machineRecords(m, compiled, s, pins)
		err = a.fault("records", err)
		if err != nil {
			return releaseUnit{}, nil, fmt.Errorf("machine %s: %w", m.machine, err)
		}
		if claim, ok := claimOf(um); ok {
			claims = append(claims, claim)
		}
		um.observation = observations[m.machine]
		// Judged on the redacted configuration, as an apply of the release judges it.
		var shown string
		if um.redacted != nil {
			shown = *um.redacted
		}
		um.images, err = compile.ImageNaming(shown)
		if err != nil {
			return releaseUnit{}, nil, fmt.Errorf("machine %s: %w", m.machine, err)
		}
		u.machines = append(u.machines, um)
		versions = append(versions, compiledImages{kubernetes: k, unnamed: um.images.Unnamed})
		artifacts = append(artifacts, compiled.Materialized())
	}
	if named == "" {
		named = kubernetes
	}
	// A machine on a newer Talos is tested before the versions are compared: where it leaves its
	// kubelet unnamed, the version it comes to here is not the one it runs.
	for i, m := range u.machines {
		images := versions[i]
		images.record = named
		ref, err := a.publicationEvidence(ctx, a.db, j, m.machine, m.observation, s.contract, images, false)
		if ref != nil || err != nil {
			return releaseUnit{}, ref, err
		}
	}
	if differs != nil {
		return releaseUnit{}, differs, nil
	}
	if ref := hostnameClash(claims); ref != nil { // the release covers every machine with an import base (choice §17.33)
		return releaseUnit{}, ref, nil
	}
	if err := a.step("publish-compile"); err != nil { // every configuration held in plaintext
		return releaseUnit{}, nil, err
	}
	u.renderer = rendererBody{Contract: s.contract, MachineryVersion: version, MachineryChecksum: checksum, KubernetesVersion: kubernetes}

	var began time.Time
	if err := a.db.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&began); err != nil {
		return releaseUnit{}, nil, err
	}
	encrypted, err := compile.EncryptArtifacts(ctx, c.meta, c.encrypter, artifacts)
	if ref, err := a.dependencyRefusal(j, "", "transit", c.encrypter.ArtifactKey(), 0, err); ref != nil || err != nil {
		return releaseUnit{}, ref, err
	}
	seen := map[int64]bool{}
	for i, e := range encrypted {
		u.machines[i].ciphertext = e.Ciphertext
		u.machines[i].encryption = unitDependency{object: e.Key, version: e.Version, created: e.Status.Created}
		if !seen[e.Version] {
			seen[e.Version] = true
			u.statuses = append(u.statuses, unitStatus{provider: classify.Transit, object: e.Key, version: e.Version, result: e.Status, began: began})
		}
	}
	// The ciphertexts, the plaintexts still held: kept reachable past the point, since their last
	// use was the encryption and a collection could free them before a stop there.
	err = a.step("publish-encrypt")
	runtime.KeepAlive(artifacts)
	if err != nil {
		return releaseUnit{}, nil, err
	}
	return u, nil, nil
}

// compileSources is each composed source revision of s as the compiler takes it, with its pinned values.
// A source over the size or nesting bound is a refusal.
func (a *API) compileSources(s snapshot, pins pinned) (map[string]compile.Source, *refusal, error) {
	sources := map[string]compile.Source{}
	for _, rev := range slices.Sorted(maps.Keys(s.sources)) { // the refusal names the first
		st := s.sources[rev]
		text, err := ingest.Stored(st.document, st.declarations)
		if over, ok := ingest.OverBounds(err); ok {
			return nil, sourceRefusal(s, rev, over, pins), nil
		}
		err = a.fault("stored-source", err)
		if err != nil {
			return nil, nil, fmt.Errorf("source %s: %w", rev, err)
		}
		sum := sha256.Sum256([]byte(st.document))
		sources[rev] = compile.Source{Revision: rev, Digest: hex.EncodeToString(sum[:]), Text: text, Values: pins.values[rev], Name: st.name}
	}
	return sources, nil, nil
}

// isOverBounds says whether err is a text over its size or nesting bound.
func isOverBounds(err error) bool {
	_, ok := ingest.OverBounds(err)
	return ok
}

// sourceRefusal is a publication's refusal of the stored source rev, naming the machine whose import
// base it is or was, or whose own text it is, or else the fragment. Its line is one of the document that a read of the source
// shows. The fragment's name is redacted against every pinned value, as namingFragment's is.
func sourceRefusal(s snapshot, rev string, over *ingest.Refusal, pins pinned) *refusal {
	ref := refuse(http.StatusUnprocessableEntity, "validation-failed",
		fmt.Sprintf("Publication refused: a stored source was refused (%s).", over.Rule)).
		with("rule", string(over.Rule)).with("source", rev).with("paths", over.Paths)
	for _, m := range s.machines {
		if m.importBase == rev || m.root == rev || m.text == rev {
			return ref.with("machine", m.machine)
		}
	}
	var in compile.Input
	for _, values := range pins.values {
		in.Fragments = append(in.Fragments, compile.Source{Values: values})
	}
	return ref.with("fragment", compile.SaidName(in, s.sources[rev].name)).with("layer", s.sources[rev].layer)
}

// compileMachine compiles m in its platform mode and reads the Kubernetes version its output names. A
// refusal names the machine, and the fragment where its input is one.
func (a *API) compileMachine(m snapshotMachine, s snapshot, sources map[string]compile.Source) (compile.Compiled, string, *refusal, error) {
	mode, err := compile.ParseMode(m.mode)
	err = a.fault("mode", err)
	if err != nil {
		return compile.Compiled{}, "", nil, fmt.Errorf("machine %s: %w", m.machine, err)
	}
	in := compile.Input{Base: sources[m.base()], Mode: mode, Name: m.name, Imported: s.sources[m.base()].filled, Contract: s.contract}
	for _, frv := range m.fragments {
		in.Fragments = append(in.Fragments, sources[frv])
	}
	var kubernetes string
	compiled, err := compile.Compile(in)
	if err == nil {
		kubernetes, err = compiled.KubernetesVersion(s.contract)
	}
	ref, err := compileRefusal(m.machine, err)
	return compiled, kubernetes, namingFragment(ref, m, s, in), err
}

// machineRecords is m's artifact without its ciphertext: the configuration digest, the redacted
// configuration (nil when it cannot be redacted) and the §8.2 and §9 records, each dependency
// object the generation its source declares and each identity the one step 3 classified.
func machineRecords(m snapshotMachine, c compile.Compiled, s snapshot, pins pinned) (unitMachine, error) {
	um := unitMachine{machine: m.machine, importBase: m.importBase, assignment: m.assignment, mode: m.mode, provenance: c.Provenance(),
		// A thinned base is never form only (§3.2.2), nor a finished text, which is not the import.
		formOnly: c.FormOnly() && !m.thinned && m.text == "",
		name:     m.name, hostname: c.Hostname(), role: c.MachineRole()}
	var err error
	if um.configuration, err = c.Materialized().Digest(); err != nil {
		return unitMachine{}, err
	}
	if r, err := c.Redacted(); err == nil {
		um.redacted = &r
	}
	node, known, err := c.RecordedNodeName(um.redacted)
	if err != nil {
		return unitMachine{}, err
	}
	if known {
		um.nodeName = &node
	}
	declared := func(rev, reference string, version int64) (unitDependency, error) {
		obj, ok := s.sources[rev].generations[reference]
		if !ok {
			return unitDependency{}, fmt.Errorf("source %s declares no reference %q", rev, reference)
		}
		created, ok := pins.created[pinKey{obj, version}]
		if !ok {
			return unitDependency{}, fmt.Errorf("reference %q (%s version %d) was not classified", reference, obj, version)
		}
		return unitDependency{reference: reference, object: obj, version: version, created: created}, nil
	}
	// Effective (ruling R35): a name can repeat across sources, so each object is the generation
	// of the source whose occurrence reached the output; the set must be Effective()'s.
	type refVersion struct {
		reference string
		version   int64
	}
	reached := map[refVersion]bool{}
	for _, r := range um.provenance {
		if r.Output == "" {
			continue
		}
		d, err := declared(r.Source.Revision, r.Reference, r.Version)
		if err != nil {
			return unitMachine{}, err
		}
		if !slices.Contains(um.effective, d) {
			um.effective = append(um.effective, d)
		}
		reached[refVersion{r.Reference, r.Version}] = true
	}
	effective := c.Effective()
	if len(reached) != len(effective) {
		return unitMachine{}, errors.New("the provenance records' outputs are not the effective dependencies")
	}
	for _, d := range effective {
		if !reached[refVersion{d.Reference, d.Version}] {
			return unitMachine{}, errors.New("the provenance records' outputs are not the effective dependencies")
		}
	}
	for _, o := range c.Reproduction() {
		d, err := declared(o.Source.Revision, o.Reference, o.Version)
		if err != nil {
			return unitMachine{}, err
		}
		digest, err := hex.DecodeString(o.Source.Digest)
		if err != nil || len(digest) != sha256.Size {
			return unitMachine{}, fmt.Errorf("source %s: a digest that is not a SHA-256", o.Source.Revision)
		}
		d.source, d.digest, d.path, d.occurrence = o.Source.Revision, [32]byte(digest), o.Path, o.Occurrence
		um.reproduction = append(um.reproduction, d)
	}
	return um, nil
}

// namingFragment adds the name and layer of the fragment a refusal's input is ("fragment[N]" is
// the Nth of m's fragments, compile.inputName) so a person reads the word they chose, not a
// position. The name is said as the refusal's message says it: redacted where it holds or spells a
// resolved value of the composition, in. A refusal of the base, of the cluster, or with no input is
// returned as it was.
func namingFragment(ref *refusal, m snapshotMachine, s snapshot, in compile.Input) *refusal {
	if ref == nil {
		return nil
	}
	var n int
	input, _ := ref.extra["input"].(string)
	if _, err := fmt.Sscanf(input, "fragment[%d]", &n); err != nil || n < 0 || n >= len(m.fragments) {
		return ref
	}
	src, ok := s.sources[m.fragments[n]]
	if !ok || src.name == "" {
		return ref
	}
	return ref.with("fragment", compile.SaidName(in, src.name)).with("layer", src.layer)
}

// compileRefusal is ruling R33 for a compilation's failure on machine ("" for the cluster): a
// refused composition, validation, contract or Kubernetes version, and an input ingestion's
// rules refuse, are 422 naming the rule, the input and the paths (redacted, §8.3) and the
// message (§8.3's redacted text, or a fixed one); anything else is an error.
func compileRefusal(machine string, err error) (*refusal, error) {
	if err == nil {
		return nil, nil
	}
	var rule, input, message string
	var paths []string
	var ce *compile.Error
	var ie *ingest.Refusal
	switch {
	case errors.As(err, &ce):
		rule, input, paths, message = string(ce.Rule), ce.Input, ce.Paths, ce.Message
	case errors.As(err, &ie):
		rule, paths = string(ie.Rule), ie.Paths
		if at := (*compile.InputError)(nil); errors.As(err, &at) {
			input = at.Input
		}
	default:
		return nil, err
	}
	ref := refuse(http.StatusUnprocessableEntity, "validation-failed",
		fmt.Sprintf("Publication refused: the configuration was refused (%s).", rule)).with("rule", rule)
	if machine != "" {
		ref = ref.with("machine", machine)
	}
	if input != "" {
		ref = ref.with("input", input)
	}
	if len(paths) > 0 {
		ref = ref.with("paths", paths)
	}
	if message != "" {
		ref = ref.with("message", message)
	}
	return ref, nil
}
