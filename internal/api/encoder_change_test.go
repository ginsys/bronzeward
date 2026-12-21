package api

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/constants"

	"github.com/ginsys/bronzeward/internal/talos"
)

// What an encoder-only change does to a machine that is Applied (ginsys/bronzeward#1538). The machinery
// renders every machine configuration with go.yaml.in/yaml/v4, and v4.0.0 writes `auto: 'off'` of
// rc.6 as `auto: "off"`. One build holds one module, so the other pin's bytes are never compiled here:
// the rule below is the whole measured difference between the two pins' rendered files
// (internal/compile/testdata/encoder, checked by TestEncoderRuleIsTheMeasuredDifference), and a
// release whose stored digest is the other pin's is what a server built at the other pin publishes
// for the same sources. The report is docs/design/research/20261221-encoder-requote-pending-convergence.md.

const (
	autoSingle = `auto: 'off'`
	autoDouble = `auto: "off"`
)

// otherEncoding is own, the bytes this build's encoder writes, as the other yaml/v4 pin writes them.
func otherEncoding(t *testing.T, own []byte) []byte {
	t.Helper()
	switch {
	case bytes.Contains(own, []byte(autoSingle)) && !bytes.Contains(own, []byte(autoDouble)):
		return bytes.ReplaceAll(own, []byte(autoSingle), []byte(autoDouble))
	case bytes.Contains(own, []byte(autoDouble)) && !bytes.Contains(own, []byte(autoSingle)):
		return bytes.ReplaceAll(own, []byte(autoDouble), []byte(autoSingle))
	}
	t.Fatal("the composed configuration holds no `auto: off` scalar in either quoting, so the change is not exercised")
	return nil
}

// The rule is exactly what the two pins' rendered goldens differ by, in both directions, and nothing
// else: it is a model of the other encoder only as far as these files measure it.
func TestEncoderRuleIsTheMeasuredDifference(t *testing.T) {
	dir := filepath.Join("..", "compile", "testdata", "encoder")
	files, err := filepath.Glob(filepath.Join(dir, "v4.0.0-rc.6", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no rc.6 files in %s: %v", dir, err)
	}
	changed := 0
	for _, f := range files {
		old, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		next, err := os.ReadFile(filepath.Join(dir, "v4.0.0", filepath.Base(f)))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(old, next) {
			if bytes.Contains(old, []byte(autoSingle)) {
				t.Errorf("%s: v4.0.0 writes the same bytes though they hold %s", filepath.Base(f), autoSingle)
			}
			continue
		}
		changed++
		if got := otherEncoding(t, old); !bytes.Equal(got, next) {
			t.Errorf("%s: the rule gives other bytes than v4.0.0 wrote", filepath.Base(f))
		}
		if got := otherEncoding(t, next); !bytes.Equal(got, old) {
			t.Errorf("%s: the rule, reversed, gives other bytes than rc.6 wrote", filepath.Base(f))
		}
	}
	if changed == 0 {
		t.Fatal("the two pins wrote the same bytes for every golden: the change this test models is gone")
	}
}

type encoderPlan struct {
	Evidence struct {
		Diff *struct {
			Withheld       bool   `json:"withheld"`
			WithheldReason string `json:"withheldReason"`
			Unified        string `json:"unified"`
			FromFormOnly   bool   `json:"fromFormOnly"`
		} `json:"diff"`
	} `json:"evidence"`
}

// A machine whose Applied release was compiled by one encoder, and whose Desired release is the same
// sources compiled by the other, reads pending convergence and gets an apply-config plan, though not a
// byte of content differs, and the equivalence check says the two are the same (it composes both sides
// with this build's encoder, and the encoder is no part of the renderer identity). The control is the same
// two releases under one encoder: the digests are equal and the machine is not pending.
func TestEncoderChangeOnAnAppliedMachine(t *testing.T) {
	b := newBuildEnv(t)
	// The scalar the pins write differently is `auto: off` of a HostnameConfig that sets a name; the
	// generated base holds `auto: stable`, so the machine's import base is the same document with a name.
	const generated = "kind: HostnameConfig\nauto: stable\n"
	text := generatedConfig(t, constants.DefaultKubernetesVersion)
	if !strings.Contains(text, generated) {
		t.Fatal("the generated configuration holds no HostnameConfig with auto: stable")
	}
	b.ibr = b.importBase(b.machine, strings.Replace(text, generated, "kind: HostnameConfig\nauto: \"off\"\nhostname: synthetic-w217\n", 1))
	b.emptyAssignment()
	var plaintexts [][]byte
	b.held.onEncrypt = func(p []byte) { plaintexts = append(plaintexts, bytes.Clone(p)) }
	shared, sharedBase := b.published()
	b.adopted(shared, sharedBase)
	b.readableBase(b.ibr)
	same := func() { b.fragment("network", "site", "machine:\n  env:\n    BW_PLAIN: kj3Qz8\n") }
	appliedRel := b.republish("k-encoder-applied-0001", same)
	var appliedDigest []byte
	read := func(rel string) []byte {
		var d []byte
		if err := b.db.QueryRow(`SELECT configuration_digest FROM release_machine WHERE release = $1 AND machine = $2`, rel, b.machine).Scan(&d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	appliedDigest = read(appliedRel)
	own := plaintexts[len(plaintexts)-1]
	if want := talos.ConfigurationDigest(own); !bytes.Equal(appliedDigest[:], want[:]) {
		t.Fatal("control: the stored digest is not the digest of the bytes the encrypter was given")
	}
	// The control: the same sources compiled again under the same encoder store the same digest.
	control := b.republish("k-encoder-control-0001", same)
	if !bytes.Equal(read(control), appliedDigest) {
		t.Fatal("control: the same sources under one encoder store two digests")
	}
	// The change: the same sources, as the other encoder renders them.
	other := otherEncoding(t, own)
	otherDigest := talos.ConfigurationDigest(other)
	// The release's redacted text is what a review and a plan's diff show. It is written from the composed
	// bytes, so it holds the scalar in the quoting of the encoder too (the stored text of this build does).
	rel := b.republish("k-encoder-other-0001", same, func(u *releaseUnit) {
		m := &u.machines[0]
		m.configuration = otherDigest
		if m.redacted == nil {
			t.Fatal("the release has no redacted text")
		}
		r := string(otherEncoding(t, []byte(*m.redacted)))
		m.redacted = &r
	})
	if bytes.Equal(read(rel), appliedDigest) {
		t.Fatal("the seeded digest is the Applied one")
	}
	mustExec(t, b.db, `UPDATE machine_state SET applied_release = $2, applied_digest = $3, applied_source = 'operation',
		baseline_revision = 1, desired = $4 WHERE machine = $1`, b.machine, appliedRel, appliedDigest, control)
	if m := b.machineRead(); m.PendingConvergence || m.FormOnly {
		t.Fatalf("control: Desired is the same bytes as Applied and the machine reads pending %t, formOnly %t", m.PendingConvergence, m.FormOnly)
	}
	mustExec(t, b.db, `UPDATE machine_state SET desired = $2 WHERE machine = $1`, b.machine, rel)
	if m := b.machineRead(); !m.PendingConvergence || m.FormOnly {
		t.Fatalf("the same content in another encoding: pendingConvergence %t (want true), formOnly %t (want false: it holds only while Applied carries the import base's own digest)",
			m.PendingConvergence, m.FormOnly)
	}

	got := decode[encoderPlan](t, b.plan(b.robot, "k-encoder-plan-0123456789", applyBody(rel, b.machine, "")), http.StatusCreated)
	d := got.Evidence.Diff
	if d == nil || d.Withheld || d.FromFormOnly {
		t.Fatalf("the apply-config plan's diff %+v: want shown", d)
	}
	// What the operator reads is one changed line, the scalar's quoting, and nothing of content.
	oldLine, newLine := autoSingle, autoDouble
	if bytes.Contains(own, []byte(autoDouble)) {
		oldLine, newLine = autoDouble, autoSingle
	}
	var changed []string
	for _, l := range strings.Split(d.Unified, "\n") {
		if strings.HasPrefix(l, "-") || strings.HasPrefix(l, "+") {
			changed = append(changed, l)
		}
	}
	if want := []string{"-" + oldLine, "+" + newLine}; !slices.Equal(changed, want) {
		t.Fatalf("the plan's diff changes %q, want %q:\n%s", changed, want, d.Unified)
	}

	code, eq, raw := b.equivalence(b.human("h-author"), rel)
	t.Logf("the equivalence check: %d %s", code, raw)
	if code != http.StatusOK || eq.Verdict != "same" || eq.Reason == reasonRenderer {
		t.Fatalf("the equivalence check of the release against Applied: %d %s", code, raw)
	}
}
