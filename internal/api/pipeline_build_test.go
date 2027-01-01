package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/siderolabs/crypto/x509"
	"github.com/siderolabs/talos/pkg/machinery/compatibility/talos114"
	talosconfig "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"
	"github.com/siderolabs/talos/pkg/machinery/config/generate"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"

	"github.com/ginsys/bronzeward/internal/classify"
	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// buildHeld is the synthetic registry password, a schema secret, that the network fragment adds at
// a path the base does not set (a fragment overriding a base reference is refused, choice §16.20);
// no record, refusal or log line may quote it. The generated v1.14 base holds the etcd encryption
// secret in its own document, so a v1alpha1 etcd encryption secret is refused there.
const buildHeld = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

// buildFragment is the network fragment's text, with extra, indented lines of the machine
// section, appended after the registry password.
func buildFragment(extra string) string {
	return "machine:\n  registries:\n    config:\n      reg.example.test:\n        auth:\n          password: &secret " + buildHeld + "\n" + extra
}

// heldValues is a stand-in provider holding the values ingestion extracted, by generation path:
// the metadata identity answers each generation retained, created at kvCreated, and the artifact
// key with one version created at transitCreated (with no Date when noDate); the compiler
// identity reads the held value (or fails with readErr) and encrypts an artifact under keyVersion
// (1 when unset) to a digest of it, never to the plaintext (or fails with encryptErr), after slow.
type heldValues struct {
	values     map[string]provider.Value
	caCreated  []time.Time  // the CA key path's versions, oldest first
	onCARead   func()       // run while the compiler reads the CA key
	onKV       func()       // run while a generation is classified
	onEncrypt  func([]byte) // given each artifact's plaintext, as the compiler hands it to the encrypter
	keyVersion int
	readErr    error
	encryptErr error
	noDate     bool
	slow       time.Duration
}

func (h heldValues) KV(_ context.Context, p provider.KVPath) (classify.Answer, error) {
	if h.onKV != nil {
		h.onKV()
	}
	if _, ok := h.values[p.String()]; !ok {
		return classify.Answer{}, errors.New("stand-in: no such generation")
	}
	if _, ca := p.(provider.CAPath); ca {
		return kvAnswer(nil, h.caCreated...), nil
	}
	return kvAnswer(nil, kvCreated), nil
}

func (h heldValues) Transit(context.Context, string) (classify.Answer, error) {
	b, _ := json.Marshal(map[string]any{"data": map[string]any{
		"keys": map[string]int64{"1": transitCreated.Unix()}, "latest_version": 1, "min_available_version": 0,
		"min_decryption_version": 1, "soft_deleted": false,
	}})
	a := classify.Answer{Status: http.StatusOK, Date: pinDate.Format(http.TimeFormat), Body: classify.NewBody(b)}
	if h.noDate {
		a.Date = ""
	}
	return a, nil
}

func (h heldValues) ReadCAKey(_ context.Context, p provider.CAPath, version int64) (provider.Value, time.Time, error) {
	v, _, err := h.read(p)
	if err != nil || version < 1 || int(version) > len(h.caCreated) {
		return provider.Value{}, time.Time{}, errors.Join(err, errors.New("stand-in: no such CA key version"))
	}
	if h.onCARead != nil {
		h.onCARead()
	}
	return v, h.caCreated[version-1], nil
}

func (h heldValues) ReadGeneration(_ context.Context, p provider.GenerationPath, _ int64) (provider.Value, time.Time, error) {
	return h.read(p)
}

func (h heldValues) read(p provider.KVPath) (provider.Value, time.Time, error) {
	if h.readErr != nil {
		return provider.Value{}, time.Time{}, h.readErr
	}
	v, ok := h.values[p.String()]
	if !ok {
		return provider.Value{}, time.Time{}, errors.New("stand-in: no such generation")
	}
	return v, kvCreated, nil
}

func (heldValues) ArtifactKey() string { return "bw-artifact" }

func (h heldValues) EncryptArtifact(_ context.Context, plaintext []byte) (provider.Ciphertext, error) {
	time.Sleep(h.slow)
	if h.encryptErr != nil {
		return "", h.encryptErr
	}
	if h.onEncrypt != nil {
		h.onEncrypt(plaintext)
	}
	sum := sha256.Sum256(plaintext)
	return provider.Ciphertext(fmt.Sprintf("vault:v%d:", max(h.keyVersion, 1)) + base64.StdEncoding.EncodeToString(sum[:])), nil
}

// buildEnv is a publishEnv whose import base is a generated Talos configuration and whose
// changed network fragment adds a secret the base lacks and copies it by alias, both ingested as
// bronzeward ingests them, with the extracted values held by a stand-in provider.
type buildEnv struct {
	*publishEnv
	held    heldValues
	network string // the overriding fragment revision
	// requests, when set, counts the provider requests; equivalence fails a call that adds one.
	requests *atomic.Int64
	// serves, when set, answers an equivalence check in place of b.a.
	serves http.Handler
}

// sanitizedSource is a document ingested as bronzeward ingests it: its stored text, embedded
// identifications, and each reference with the generation path its value is held at.
type sanitizedSource struct {
	document string
	embedded []byte
	refs     map[string]ingest.Reference
	gens     map[string]string
}

func (b *buildEnv) ingested(text string, marks ...ingest.Path) sanitizedSource {
	b.t.Helper()
	u, err := ingest.Read(strings.NewReader(text), 1<<20)
	if err != nil {
		b.t.Fatal(err)
	}
	c, err := ingest.Extract(ingest.Request{Input: u, Marks: marks})
	if err != nil {
		b.t.Fatal(err)
	}
	claim := id.New(id.Ingestion)
	gens := map[string]string{}
	s, err := c.Commit(context.Background(), func(_ context.Context, name string, v provider.Value) error {
		gen := "gen/" + b.cluster + "/" + claim + "/" + provider.NewValueID()
		gens[name], b.held.values[gen] = gen, v
		return nil
	})
	if err != nil {
		b.t.Fatal(err)
	}
	decl := s.Declarations()
	if decl.Embedded == nil {
		decl.Embedded = []ingest.Embedded{}
	}
	emb, err := json.Marshal(decl.Embedded)
	if err != nil {
		b.t.Fatal(err)
	}
	return sanitizedSource{document: string(s.Documents()), embedded: emb, refs: decl.References, gens: gens}
}

// store writes a revision and its reference rows in one transaction, as its writer does.
func (b *buildEnv) store(revision, references string, src sanitizedSource, args ...any) {
	b.t.Helper()
	tx, err := b.db.Begin()
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(b.t, tx, revision, args...)
	for name, r := range src.refs {
		mustExec(b.t, tx, `INSERT INTO `+references+` (revision, name, kind, version, encoding, generation)
			VALUES ($1, $2, $3, $4, nullif($5, ''), $6)`, args[0], name, string(r.Kind), r.Version, r.Encoding, src.gens[name])
	}
	if err := tx.Commit(); err != nil {
		b.t.Fatal(err)
	}
}

// serviceAccountKey is one RSA 4096 key for the test process. Talos makes a new one for each secrets
// bundle of a contract after v1.6, which was 45% of the processor time of the package's tests
// (ginsys/bronzeward#1843).
var serviceAccountKey = sync.OnceValues(func() (*x509.RSAKey, error) { return x509.NewRSAKey() })

// testSecrets is the secrets bundle of a generated test configuration, for generate.WithSecretsBundle:
// every secret is new, except the Kubernetes service account key where the contract makes it an RSA
// one. A test that needs two clusters with different service account keys takes no bundle from here.
func testSecrets(t testing.TB, vc *talosconfig.VersionContract) *secrets.Bundle {
	t.Helper()
	var opts []secrets.Option
	if vc.UseRSAServiceAccountKey() {
		opts = append(opts, secrets.WithECDSAServiceAccountKey()) // cheap, and replaced below
	}
	b, err := secrets.NewBundle(secrets.NewFixedClock(time.Now()), vc, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if vc.UseRSAServiceAccountKey() {
		k, err := serviceAccountKey()
		if err != nil {
			t.Fatal(err)
		}
		b.Certs.K8sServiceAccount = &x509.PEMEncodedKey{Key: slices.Clone(k.KeyPEM)}
	}
	return b
}

func generatedConfig(t *testing.T, kubernetes string) string {
	t.Helper()
	vc := talosconfig.TalosVersion1_14
	in, err := generate.NewInput("build-test", "https://192.0.2.20:6443", kubernetes, generate.WithInstallDisk("/dev/sda"), generate.WithVersionContract(vc), generate.WithSecretsBundle(testSecrets(t, vc)))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := in.Config(machine.TypeControlPlane)
	if err != nil {
		t.Fatal(err)
	}
	out, err := cfg.EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// importBase stores text ingested as machine's import base and makes it the draft's entry.
func (b *buildEnv) importBase(machine, text string, marks ...ingest.Path) string {
	b.t.Helper()
	ibr := id.New(id.ImportBase)
	src := b.ingested(text, marks...)
	b.store(`INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest,
		baseline_digest_key, configuration_digest, created_at, author) VALUES ($1, $2, $3, $4, '\x01', $5, 'transit/baseline-digest:1', $5, now(),
		(SELECT min(id) FROM principal))`,
		"import_base_reference", src, ibr, machine, src.document, src.embedded, make([]byte, 32))
	mustExec(b.t, b.db, `DELETE FROM draft_entry WHERE draft = $1 AND machine = $2`, b.draft, machine)
	mustExec(b.t, b.db, `INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision)
		VALUES ($1, $2, 'import-base', $3, $4)`, b.draft, b.cluster, machine, ibr)
	return ibr
}

// fragment stores text ingested as a revision of the named fragment and makes it the draft's entry.
func (b *buildEnv) fragment(name, layer, text string) string {
	b.t.Helper()
	return b.fragmentOf(name, layer, b.ingested(text))
}

// fragmentOf is fragment for a source already built, one ingestion would not produce.
func (b *buildEnv) fragmentOf(name, layer string, src sanitizedSource) string {
	b.t.Helper()
	frv := id.New(id.FragmentRevision)
	b.store(`INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now())`, "fragment_reference", src, frv, b.cluster, name, layer, src.document, b.seed, src.embedded)
	b.entry("fragment", name, frv)
	mustExec(b.t, b.db, `UPDATE draft_source_entry SET base = (SELECT head_revision FROM fragment WHERE cluster = $2 AND name = $3)
		WHERE draft = $1 AND kind = 'fragment' AND name = $3`, b.draft, b.cluster, name)
	return frv
}

func newBuildEnv(t *testing.T) *buildEnv {
	t.Helper()
	return buildOn(t, newDraftEnv(t))
}

// buildOn is newBuildEnv on d's cluster, machine and draft, the draft at revision 1.
func buildOn(t *testing.T, d *draftEnv) *buildEnv {
	t.Helper()
	b := &buildEnv{publishEnv: publishFixture(t, d), held: heldValues{values: map[string]provider.Value{}}}
	b.ibr = b.importBase(b.machine, generatedConfig(t, "1.37.1"))
	b.defaultPublicationReader(b.a)
	// The alias places the one reference at two outputs: one effective dependency, not two.
	b.network = b.fragment("network", "site", buildFragment("  env:\n    BW_COPY: *secret\n"))
	return b
}

// secondMachine registers another machine of the cluster whose import base names kubernetes.
func (b *buildEnv) secondMachine(kubernetes string) string {
	b.t.Helper()
	rec := b.do(b.api, machineCall(b.human("h-importer"), "k-machine-two-0123456", b.cluster, "1c6b7d2f-3e4a-4f60-9b0c-1d2e3f4a5b6c"))
	second := decode[machineBody](b.t, rec, http.StatusCreated).ID
	mustExec(b.t, b.db, `UPDATE machine SET talos_endpoint = '10.55.0.4:50000' WHERE id = $1`, second)
	b.importBase(second, generatedConfig(b.t, kubernetes))
	return second
}

// Machines of one release must name one Kubernetes version (compilation.md §10.2). The refusal names
// both machines, each by its name or else its identifier, with its version, and says what an unset
// image counts as only where one of the two sets none.
func TestBuildReleaseKubernetesVersionsDiffer(t *testing.T) {
	const unsetSays = " A configuration that sets no kubelet image counts as its contract's default version."
	for _, c := range []struct {
		label         string
		first, second string // the Kubernetes version of each import base, in machine order, "" for no kubelet image
		versions      [2]string
		unset         bool
	}{
		{"both set", "1.37.1", "1.36.2", [2]string{"v1.37.1", "v1.36.2"}, false},
		{"the first sets none", "", "1.36.2", [2]string{"v1.37.1", "v1.36.2"}, true},
		{"the second sets none", "1.36.2", "", [2]string{"v1.36.2", "v1.37.1"}, true},
	} {
		t.Run(c.label, func(t *testing.T) {
			b := newBuildEnv(t)
			ids := []string{b.machine, b.secondMachine("1.37.1")}
			slices.Sort(ids) // machine order, in which the release reads them
			mustExec(t, b.db, `UPDATE machine SET name = NULL WHERE id = $1`, ids[0])
			mustExec(t, b.db, `UPDATE machine SET name = 'w1' WHERE id = $1`, ids[1])
			for machine, v := range map[string]string{ids[0]: c.first, ids[1]: c.second} {
				text := generatedConfig(t, "1.37.1")
				if v != "" {
					text = generatedConfig(t, v)
				} else {
					docs := strings.Split(text, "---\n")
					docs = slices.DeleteFunc(docs, func(d string) bool { return strings.Contains(d, "kind: KubeletConfig") })
					text = strings.Join(docs, "---\n")
				}
				b.importBase(machine, text)
			}
			_, ref := b.build()
			if ref == nil || ref.status != http.StatusUnprocessableEntity || ref.extra["rule"] != "kubernetes" {
				t.Fatalf("got %+v, want a kubernetes refusal", ref)
			}
			want := "Publication refused: the covered machines' configurations come to different Kubernetes versions: " +
				c.versions[0] + " for machine " + ids[0] + " and " + c.versions[1] + " for machine w1."
			if c.unset {
				want += unsetSays
			}
			if ref.detail != want {
				t.Errorf("detail %q, want %q", ref.detail, want)
			}
			if m := ref.extra["machine"]; m != ids[1] {
				t.Errorf("machine %v, want %s, whose version differs", m, ids[1])
			}
		})
	}
}

func (b *buildEnv) build() (releaseUnit, *refusal) {
	b.t.Helper()
	u, ref, err := b.a.buildRelease(b.t.Context(), b.job, publishClients{meta: b.held, reader: b.held, encrypter: b.held})
	if err != nil {
		b.t.Fatalf("buildRelease: %v", err)
	}
	return u, ref
}

// held values that are text: what no record, refusal or log line may hold.
func (b *buildEnv) secrets() []string {
	out := []string{buildHeld}
	for _, v := range b.held.values {
		if s, err := v.Decode(); err == nil {
			if text, ok := s.(string); ok && len(text) >= 8 {
				out = append(out, text)
			}
		}
	}
	return out
}

// noSecretIn fails if any held text value appears in the release's rows or the server's log.
func (b *buildEnv) noSecretIn(rendered string) {
	b.t.Helper()
	for _, s := range b.secrets() {
		if strings.Contains(rendered, s) || b.logged(s) {
			b.t.Fatalf("a held value (%d bytes) is shown", len(s))
		}
	}
}

// compilation.md §6 and §11: the built unit is one T3 commits; its renderer is the build's, each
// machine's records name the generations its sources declare, the overridden base occurrence names
// the fragment that overrode it, and no held value reaches the release.
func TestBuildReleaseCommits(t *testing.T) {
	b := newBuildEnv(t)
	u, ref := b.build()
	if ref != nil {
		t.Fatalf("buildRelease refused: %v %v", ref, ref.extra)
	}
	version, checksum, err := compile.Machinery()
	if err != nil {
		t.Fatal(err)
	}
	if r := u.renderer; r.Contract != "v1.14" || r.MachineryVersion != version || r.MachineryChecksum != checksum ||
		r.KubernetesVersion != "v1.37.1" {
		t.Fatalf("renderer %+v", r)
	}
	if len(u.machines) != 1 {
		t.Fatalf("%d machines", len(u.machines))
	}
	m := u.machines[0]
	if m.machine != b.machine || m.importBase != b.ibr || m.assignment != b.asr || m.mode != "container" || m.redacted == nil ||
		m.encryption.object != "bw-artifact" || m.encryption.version != 1 || !m.encryption.created.Equal(transitCreated) {
		t.Fatalf("machine %s base %s assignment %s mode %s encryption %+v", m.machine, m.importBase, m.assignment, m.mode, m.encryption)
	}
	placed := false
	for _, r := range m.provenance {
		placed = placed || r.Source.Revision == b.network && r.Output != ""
	}
	if !placed {
		t.Fatal("no output is attributed to the network fragment's reference")
	}
	distinct := map[unitDependency]bool{}
	for _, d := range m.effective {
		distinct[d] = true
	}
	if len(m.effective) == 0 || len(m.reproduction) < len(m.effective) || len(distinct) != len(m.effective) {
		t.Fatalf("%d effective, %d reproduction dependencies", len(m.effective), len(m.reproduction))
	}
	for _, d := range append(m.effective, m.reproduction...) {
		if _, ok := b.held.values[d.object]; !ok || !d.created.Equal(kvCreated) {
			t.Fatalf("dependency %s %s version %d created %v", d.reference, d.object, d.version, d.created)
		}
	}
	b.unit = u
	rel, ref := b.commit()
	if ref != nil {
		t.Fatalf("commit refused: %v %v", ref, ref.extra)
	}
	var rows string
	if err := b.db.QueryRow(`SELECT concat_ws(E'\n',
		(SELECT string_agg(t::text, E'\n') FROM release t WHERE id = $1),
		(SELECT string_agg(t::text, E'\n') FROM release_machine t WHERE release = $1),
		(SELECT string_agg(t::text, E'\n') FROM release_source t WHERE release = $1),
		(SELECT string_agg(t::text, E'\n') FROM dependency t WHERE release = $1),
		(SELECT string_agg(t::text, E'\n') FROM dependency_status t))`, rel).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rows, b.network) {
		t.Fatal("the release's rows do not name the overriding fragment")
	}
	b.noSecretIn(rows + fmt.Sprint(u.machines[0].redacted))
}

// kindMismatch makes the network fragment, the second composed after the fixture's base-layer one,
// resolve a reference to a value of another kind than it declares.
func kindMismatch(b *buildEnv) {
	before := maps.Clone(b.held.values)
	b.fragment("network", "site", buildFragment(""))
	for gen := range b.held.values {
		if _, ok := before[gen]; !ok {
			v, err := provider.NewValue(provider.KindMapping, map[string]string{"member": "other"})
			if err != nil {
				b.t.Fatal(err)
			}
			b.held.values[gen] = v
		}
	}
}

// A refusal that names a fragment by position names it by name and layer too (persistence and API, Refusals), so a
// person need not count; a refusal that names no fragment names none, as before.
func TestBuildReleaseRefusalNamesFragment(t *testing.T) {
	b := newBuildEnv(t)
	kindMismatch(b)
	_, ref := b.build()
	if ref == nil || ref.extra["input"] != "fragment[1]" {
		t.Fatalf("buildRelease: %v; want a refusal naming fragment[1]", ref)
	}
	if ref.extra["fragment"] != "network" || ref.extra["layer"] != "site" {
		t.Fatalf("refusal names fragment %v in layer %v; want network in site", ref.extra["fragment"], ref.extra["layer"])
	}
	b.noSecretIn(fmt.Sprint(ref.extra) + ref.detail)

	t.Run("a cluster-level refusal", func(t *testing.T) {
		b := newBuildEnv(t)
		mustExec(b.t, b.db, `UPDATE cluster SET contract = 'v1.12' WHERE id = $1`, b.cluster)
		_, ref := b.build()
		if ref == nil {
			t.Fatal("buildRelease: no refusal")
		}
		if _, ok := ref.extra["input"]; ok {
			t.Fatalf("refusal %v names an input; the case is meant to name none", ref.extra)
		}
		for _, k := range []string{"fragment", "layer"} {
			if _, ok := ref.extra[k]; ok {
				t.Fatalf("refusal %v names %s though it names no fragment", ref.extra, k)
			}
		}
	})
}

// namingFragment names a fragment only for an input that is one of the machine's fragments, with a name.
func TestNamingFragment(t *testing.T) {
	m := snapshotMachine{importBase: "ibr_a", fragments: []string{"frv_a", "frv_b"}}
	s := snapshot{sources: map[string]storedSource{
		"ibr_a": {}, // an import base has no name and no layer
		"frv_a": {name: "global-net", layer: "global"},
		"frv_b": {name: "network", layer: "site"},
		"frv_c": {name: "elsewhere", layer: "node"}, // not one of m's fragments
	}}
	for _, c := range []struct {
		input, fragment, layer string
	}{
		{"fragment[0]", "global-net", "global"},
		{"fragment[1]", "network", "site"},
		{"base", "", ""},
		{"", "", ""},
		{"fragment[2]", "", ""},
		{"fragment[-1]", "", ""},
		{"fragment[x]", "", ""},
	} {
		t.Run("input "+c.input, func(t *testing.T) {
			ref := refuse(http.StatusUnprocessableEntity, "validation-failed", "refused")
			if c.input != "" {
				ref = ref.with("input", c.input)
			}
			got := namingFragment(ref, m, s, compile.Input{})
			fragment, hasFragment := got.extra["fragment"]
			layer, hasLayer := got.extra["layer"]
			if c.fragment == "" {
				if hasFragment || hasLayer {
					t.Fatalf("refusal %v names a fragment for input %q", got.extra, c.input)
				}
				return
			}
			if fragment != c.fragment || layer != c.layer {
				t.Fatalf("refusal names fragment %v in layer %v; want %s in %s", fragment, layer, c.fragment, c.layer)
			}
		})
	}
	if namingFragment(nil, m, s, compile.Input{}) != nil {
		t.Fatal("namingFragment(nil) is not nil")
	}
}

// A refused compilation fails the publication 422 naming the machine and rule (ruling R33), and
// names no value.
func TestBuildReleaseRefuses(t *testing.T) {
	// The lowest Kubernetes version of the window of the cluster's contract, v1.14 (talos114). The
	// second machine of "machines disagree" runs it, so the case fails for the disagreement with the
	// first machine, which runs the default version. A version below the window fails for the
	// window, with the same rule.
	minimum := fmt.Sprintf("%d.%d.%d", talos114.MinimumKubernetesVersion.Major, talos114.MinimumKubernetesVersion.Minor,
		talos114.MinimumKubernetesVersion.Patch)
	cases := []struct {
		name    string
		prepare func(b *buildEnv)
		rule    string
		machine bool
		input   string // the input named, when the case checks one
	}{
		{"invalid configuration", func(b *buildEnv) {
			b.fragment("network", "site", buildFragment("  type: bogus\n"))
		}, "invalid", true, ""},
		// The machinery's own message quotes the held value; only §8.3's redaction keeps it out.
		{"invalid configuration quoting a value", func(b *buildEnv) {
			b.fragment("network", "site", buildFragment("  type: *secret\n"))
		}, "", true, ""},
		// Ingestion's rules applied while composing name the input they refused (PA §6.1): the
		// network fragment, after the publish fixture's base-layer fragment.
		{"value of another kind", kindMismatch, "kind-mismatch", true, "fragment[1]"},
		{"Kubernetes outside the window", func(b *buildEnv) {
			// The image is set in the KubeletConfig document. The v1.14.5 base holds that document, and
			// validation refuses the v1alpha1 field machine.kubelet beside it, with rule "invalid".
			b.fragment("network", "site", "apiVersion: v1alpha1\nkind: KubeletConfig\nimage: ghcr.io/siderolabs/kubelet:v1.20.0\n")
		}, "kubernetes", true, ""},
		{"contract not the renderer's", func(b *buildEnv) {
			mustExec(b.t, b.db, `UPDATE cluster SET contract = 'v1.12' WHERE id = $1`, b.cluster)
		}, "contract", false, ""},
		// A cluster registered before the move to v1.14 keeps its row, and only publish refuses it.
		{"contract of the previous minor", func(b *buildEnv) {
			mustExec(b.t, b.db, `UPDATE cluster SET contract = 'v1.13' WHERE id = $1`, b.cluster)
		}, "contract", false, ""},
		{"machines disagree on Kubernetes", func(b *buildEnv) {
			b.secondMachine(minimum)
		}, "kubernetes", true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newBuildEnv(t)
			c.prepare(b)
			_, ref := b.build()
			if ref == nil || ref.status != 422 || ref.code != "validation-failed" {
				t.Fatalf("buildRelease: %v; want 422 validation-failed", ref)
			}
			if c.rule != "" && ref.extra["rule"] != c.rule {
				t.Fatalf("rule %v, want %s", ref.extra["rule"], c.rule)
			}
			if c.input != "" && ref.extra["input"] != c.input {
				t.Fatalf("input %v, want %s", ref.extra["input"], c.input)
			}
			if _, ok := ref.extra["machine"]; ok != c.machine {
				t.Fatalf("refusal %v names a machine: %v", ref.extra, ok)
			}
			b.noSecretIn(fmt.Sprint(ref.extra) + ref.detail)
		})
	}
}

// A configuration whose review cannot be produced (a token naming a reference whose name equals a
// value form, compilation.md §8.3) fails the publication 422 with rule kubernetes and text that
// names the review, not the image: no release carries a withheld review. Ingestion mints each name
// at random, so the fragment is built by hand, a reference named "abcde" holding "abcde". The
// control holds a longer value under the same name and builds.
func TestBuildReleaseRefusesWithheldReview(t *testing.T) {
	const review = "the configuration review could not be produced, so the kubelet image cannot be checked"
	withheld := func(b *buildEnv, secret string) {
		b.t.Helper()
		v, err := provider.NewValue(provider.KindString, secret)
		if err != nil {
			b.t.Fatal(err)
		}
		gen := "gen/" + b.cluster + "/" + id.New(id.Ingestion) + "/" + provider.NewValueID()
		b.held.values[gen] = v
		b.fragmentOf("network", "site", sanitizedSource{
			document: "machine:\n  registries:\n    config:\n      reg.example.test:\n        auth:\n          password: !bwref abcde\n",
			embedded: []byte("[]"),
			refs:     map[string]ingest.Reference{"abcde": {Kind: provider.KindString, Version: 1}},
			gens:     map[string]string{"abcde": gen},
		})
	}
	t.Run("a reference named as its value", func(t *testing.T) {
		b := newBuildEnv(t)
		withheld(b, "abcde")
		_, ref := b.build()
		if ref == nil || ref.status != http.StatusUnprocessableEntity || ref.code != "validation-failed" {
			t.Fatalf("buildRelease: %v; want 422 validation-failed", ref)
		}
		if ref.extra["rule"] != "kubernetes" || ref.extra["message"] != review || ref.extra["machine"] != b.machine {
			t.Fatalf("refusal %v; want rule kubernetes, machine %s and the review text", ref.extra, b.machine)
		}
		b.noSecretIn(fmt.Sprint(ref.extra) + ref.detail)
	})
	t.Run("a longer value under the same name (control)", func(t *testing.T) {
		b := newBuildEnv(t)
		withheld(b, "abcde-long-value")
		if _, ref := b.build(); ref != nil {
			t.Fatalf("buildRelease refused: %v %v", ref, ref.extra)
		}
	})
}

// Machines that agree are compiled into one release, each artifact encrypted under the same key
// version, which seeds one status (dependency monitor §5.2: one row per identity).
func TestBuildReleaseMachines(t *testing.T) {
	b := newBuildEnv(t)
	second := b.secondMachine("1.37.1")
	u, ref := b.build()
	if ref != nil {
		t.Fatalf("buildRelease refused: %v %v", ref, ref.extra)
	}
	got := map[string]bool{}
	for _, m := range u.machines {
		got[m.machine] = len(m.ciphertext) > 0 && m.encryption.version == 1
	}
	if len(got) != 2 || !got[b.machine] || !got[second] {
		t.Fatalf("machines %v", got)
	}
	transit := 0
	for _, s := range u.statuses {
		if s.provider == classify.Transit {
			transit++
		}
	}
	if transit != 1 {
		t.Fatalf("%d Transit statuses, want 1", transit)
	}
	b.unit = u
	if _, ref := b.commit(); ref != nil {
		t.Fatalf("commit refused: %v %v", ref, ref.extra)
	}
}

// An assignment that selects nothing compiles to the configuration of the same machine with no
// assignment (ginsys/bronzeward#1068): the release holds its revision, and the configuration digest, which
// is of the compiled content alone, is the same. The ciphertext is not compared: each is encrypted on its own.
func TestBuildReleaseEmptyAssignment(t *testing.T) {
	b := newBuildEnv(t)
	empty := id.New(id.AssignmentRevision)
	tx, err := b.db.Begin() // a revision's rows are written in its own transaction (refuse_late_revision_row)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(t, tx, `INSERT INTO assignment_revision (id, cluster, machine, author, created_at) VALUES ($1, $2, $3, $4, now())`,
		empty, b.cluster, b.machine, b.seed)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	mustExec(t, b.db, `UPDATE draft_source_entry SET assignment_revision = $2 WHERE draft = $1 AND kind = 'assignment'`, b.draft, empty)
	with, ref := b.build()
	if ref != nil {
		t.Fatalf("buildRelease refused an empty assignment: %v %v", ref, ref.extra)
	}
	if got := with.machines[0].assignment; got != empty {
		t.Fatalf("the unit's assignment revision %q; want %q", got, empty)
	}
	mustExec(t, b.db, `DELETE FROM draft_source_entry WHERE draft = $1 AND kind = 'assignment'`, b.draft)
	without, ref := b.build()
	if ref != nil {
		t.Fatalf("buildRelease refused no assignment: %v %v", ref, ref.extra)
	}
	if got := without.machines[0].assignment; got != "" {
		t.Fatalf("the unit's assignment revision %q with no assignment; want none", got)
	}
	if with.machines[0].configuration != without.machines[0].configuration {
		t.Fatalf("configuration digest %x with an empty assignment, %x with none", with.machines[0].configuration, without.machines[0].configuration)
	}
	// The release of the empty assignment commits and holds its revision.
	mustExec(t, b.db, `INSERT INTO draft_source_entry (draft, cluster, kind, machine, assignment_revision, base)
		VALUES ($1, $2, 'assignment', $3, $4, NULL)`, b.draft, b.cluster, b.machine, empty)
	b.unit = with
	rel, ref := b.commit()
	if ref != nil {
		t.Fatalf("commit refused an empty assignment: %v %v", ref, ref.extra)
	}
	if n := count(t, b.db, `SELECT count(*) FROM release_machine WHERE release = '`+rel+`' AND assignment_revision = '`+empty+`'`); n != 1 {
		t.Fatalf("%d release machines hold the empty assignment revision", n)
	}
}

// Ruling R33 for the artifact key: an encryption under a key version the first metadata read did
// not show refuses 422 naming the key and the version the ciphertext names, in the detail too.
func TestBuildReleaseEncryptionRefused(t *testing.T) {
	b := newBuildEnv(t)
	b.held.keyVersion = 2
	_, ref := b.build()
	if ref == nil || ref.status != 422 || ref.code != "validation-failed" {
		t.Fatalf("buildRelease: %v; want 422 validation-failed", ref)
	}
	d, _ := ref.extra["dependency"].(map[string]any)
	if d == nil || d["provider"] != "transit" || d["object"] != "bw-artifact" || d["version"] != int64(2) ||
		!strings.Contains(ref.detail, "bw-artifact version 2") {
		t.Fatalf("refusal %q names %v", ref.detail, ref.extra["dependency"])
	}
	b.noSecretIn(fmt.Sprint(ref.extra) + ref.detail)
}

// Ruling R33's 503: a value read refused or not understood after its classification found it
// retained, and an artifact key's first read with no readable Date, leave the dependency unknown;
// the refusal names it, logs the provider's error and holds no value.
func TestBuildReleaseDependencyUnknown(t *testing.T) {
	for _, c := range []struct {
		name     string
		prepare  func(h *heldValues)
		provider string
	}{
		{"value read absent", func(h *heldValues) { h.readErr = fmt.Errorf("provider: GET: %w", provider.ErrAbsent) }, "kv"},
		{"value read denied", func(h *heldValues) { h.readErr = fmt.Errorf("provider: GET: %w", provider.ErrDenied) }, "kv"},
		{"value read not understood", func(h *heldValues) { h.readErr = fmt.Errorf("provider: GET: %w", provider.ErrProtocol) }, "kv"},
		{"value read refused by status", func(h *heldValues) { h.readErr = fmt.Errorf("provider: GET: %w", provider.ErrStatus) }, "kv"},
		{"encryption refused by status", func(h *heldValues) { h.encryptErr = fmt.Errorf("provider: POST: %w", provider.ErrStatus) }, "transit"},
		{"encryption denied", func(h *heldValues) { h.encryptErr = fmt.Errorf("provider: POST: %w", provider.ErrDenied) }, "transit"},
		{"artifact key read without a Date", func(h *heldValues) { h.noDate = true }, "transit"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBuildEnv(t)
			c.prepare(&b.held)
			_, ref := b.build()
			if ref == nil || ref.status != http.StatusServiceUnavailable || ref.code != "dependency-unavailable" {
				t.Fatalf("buildRelease: %v; want 503 dependency-unavailable", ref)
			}
			d, _ := ref.extra["dependency"].(map[string]any)
			if d == nil || d["provider"] != c.provider || d["class"] != string(classify.Unknown) || (c.provider == "kv") != (d["reference"] != nil) {
				t.Fatalf("refusal names %v", ref.extra["dependency"])
			}
			wantDetail(t, ref, "Publication refused: the provider's answer leaves a dependency undecided; no release or Desired change was committed.")
			b.noSecretIn(fmt.Sprint(ref.extra) + ref.detail)
		})
	}
}
