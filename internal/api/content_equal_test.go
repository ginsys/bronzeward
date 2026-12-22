package api

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/constants"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
)

// What the content-equal verdict does to a machine read (persistence-api.md §9.3, choice §17.87;
// ginsys/bronzeward#1557). The encoder is pinned at one release candidate, so the second release's
// redacted text is built here, as the other yaml/v4 pin writes it (`auto: 'off'` against `auto: "off"`,
// see encoder_change_test.go); its digest is another digest, as the bytes it stands for would give.

// contentEqualMachine is the part of a machine read the verdict decides.
type contentEqualMachine struct {
	PendingConvergence bool `json:"pendingConvergence"`
	ContentEqual       bool `json:"contentEqual"`
	OpenDrift          *struct {
		Revision int64 `json:"revision"`
	} `json:"openDrift"`
}

type contentEqualEnv struct {
	*buildEnv
	noise int
}

const contentEqualHostname = "synthetic-w222"

// newContentEqualEnv is a build environment whose import base sets a HostnameConfig with `auto: "off"`, the
// scalar the two encoders quote differently, and whose assignment selects the network fragment.
func newContentEqualEnv(t *testing.T) *contentEqualEnv {
	t.Helper()
	b := newBuildEnv(t)
	const generated = "kind: HostnameConfig\nauto: stable\n"
	text := generatedConfig(t, constants.DefaultKubernetesVersion)
	if !strings.Contains(text, generated) {
		t.Fatal("the generated configuration holds no HostnameConfig with auto: stable")
	}
	b.ibr = b.importBase(b.machine, strings.Replace(text, generated, "kind: HostnameConfig\nauto: \"off\"\nhostname: "+contentEqualHostname+"\n", 1))
	e := &contentEqualEnv{buildEnv: b}
	e.plainNetwork() // plain text: ingesting it again mints a new revision and no new secret reference
	return e
}

// plainNetwork makes a new revision of the network fragment holding the same plain text, so a release made with
// it reads the same redacted configuration from another source revision.
func (e *contentEqualEnv) plainNetwork() {
	e.fragment("network", "site", "machine:\n  env:\n    BW_PLAIN: kj3Qz8\n")
}

func (e *contentEqualEnv) read(machine string) contentEqualMachine {
	e.t.Helper()
	return decode[contentEqualMachine](e.t, e.do(e.api, call{method: "GET", path: prefix + "/machines/" + machine, token: e.robot}), http.StatusOK)
}

func (e *contentEqualEnv) digest(rel, machine string) []byte {
	e.t.Helper()
	var d []byte
	if err := e.db.QueryRow(`SELECT configuration_digest FROM release_machine WHERE release = $1 AND machine = $2`, rel, machine).Scan(&d); err != nil {
		e.t.Fatal(err)
	}
	return d
}

// noVerdict fails where publication stored a content-equal verdict for the machine. The machine read checks the
// Applied source itself, so it cannot tell.
func (e *contentEqualEnv) noVerdict(rel, machine string) {
	e.t.Helper()
	var d []byte
	if err := e.db.QueryRow(`SELECT content_equal_applied FROM release_machine WHERE release = $1 AND machine = $2`, rel, machine).Scan(&d); err != nil {
		e.t.Fatal(err)
	}
	if d != nil {
		e.t.Fatalf("a release published for an adopted machine records %x", d)
	}
}

// applied records rel as the machine's Applied release, by an operation: its digest is the release's own.
func (e *contentEqualEnv) applied(machine, rel string) {
	e.t.Helper()
	mustExec(e.t, e.db, `UPDATE machine_state SET applied_release = $2, applied_digest = $3, applied_source = 'operation',
		baseline_revision = 1 WHERE machine = $1`, machine, rel, e.digest(rel, machine))
}

// first publishes the draft's release, with alter applied to its unit.
func (e *contentEqualEnv) first(alter ...func(*releaseUnit)) string {
	e.t.Helper()
	u, ref := e.build()
	if ref != nil {
		e.t.Fatal(ref, ref.extra)
	}
	for _, f := range alter {
		f(&u)
	}
	e.unit = u
	rel, ref := e.commit()
	if ref != nil {
		e.t.Fatal(ref, ref.extra)
	}
	return rel
}

// second publishes a further release of the same sources, but for what change adds (nothing a machine selects,
// where change is nil), with alter applied to its unit.
func (e *contentEqualEnv) second(tag string, change func(), alter ...func(*releaseUnit)) string {
	e.t.Helper()
	return e.republish("k-ce-"+tag+"-0123456789ab", func() {
		// A release needs a change; a fragment no assignment selects is one no machine reads.
		e.noise++
		e.fragment("unrelated", "site", "machine:\n  env:\n    BW_NOISE_"+strconv.Itoa(e.noise)+": kj3Qz8\n")
		if change != nil {
			change()
		}
	}, alter...)
}

// of applies f to the unit of machine.
func of(machine string, f func(*unitMachine)) func(*releaseUnit) {
	return func(u *releaseUnit) {
		for i := range u.machines {
			if u.machines[i].machine == machine {
				f(&u.machines[i])
			}
		}
	}
}

// moved gives the unit the digest of other bytes.
func moved(m *unitMachine) {
	d := m.configuration
	d[0] ^= 0xff
	m.configuration = d
}

// requoted gives the unit the redacted text written by the other encoder, and other bytes.
func requoted(t *testing.T) func(*unitMachine) {
	return func(m *unitMachine) {
		moved(m)
		if m.redacted == nil {
			t.Fatal("the release has no redacted text")
		}
		// Only the scalar the two encoders quote differently counts: any other requoting would not be the encoder's.
		if !strings.Contains(*m.redacted, autoSingle) && !strings.Contains(*m.redacted, autoDouble) {
			t.Fatal("the redacted text holds neither spelling of the quoted `auto: off` scalar")
		}
		r := string(otherEncoding(t, []byte(*m.redacted)))
		if r == *m.redacted {
			t.Fatal("the other encoding left the redacted text as it was")
		}
		m.redacted = &r
	}
}

// quotedKind gives the unit of a machine whose configuration holds no scalar the two encoders quote differently
// (the second machine's) another spelling of the same text and other bytes: the HostnameConfig kind, quoted.
func quotedKind(t *testing.T) func(*unitMachine) {
	return func(m *unitMachine) {
		moved(m)
		if m.redacted == nil {
			t.Fatal("the release has no redacted text")
		}
		r := strings.Replace(*m.redacted, "kind: HostnameConfig", "kind: 'HostnameConfig'", 1)
		if r == *m.redacted {
			t.Fatal("the redacted text holds no HostnameConfig to quote")
		}
		m.redacted = &r
	}
}

// edited gives the unit a redacted text with one substring replaced, and other bytes.
func edited(t *testing.T, from, to string) func(*unitMachine) {
	return func(m *unitMachine) {
		moved(m)
		if m.redacted == nil || !strings.Contains(*m.redacted, from) {
			t.Fatalf("the redacted text does not hold %q", from)
		}
		r := strings.Replace(*m.redacted, from, to, 1)
		m.redacted = &r
	}
}

func (e *contentEqualEnv) want(machine string, pending, equal bool, why string) contentEqualMachine {
	e.t.Helper()
	m := e.read(machine)
	if m.PendingConvergence != pending || m.ContentEqual != equal {
		e.t.Fatalf("%s: pendingConvergence %t, contentEqual %t; want %t and %t", why, m.PendingConvergence, m.ContentEqual, pending, equal)
	}
	return m
}

// (a) A release that differs from Applied in encoding only is not pending, and says it equals it in content.
func TestContentEqualEncodingOnly(t *testing.T) {
	e := newContentEqualEnv(t)
	rel1 := e.first()
	e.applied(e.machine, rel1)
	e.want(e.machine, false, false, "control: Desired is Applied")
	rel2 := e.second("a", nil, of(e.machine, requoted(t)))
	if bytes.Equal(e.digest(rel2, e.machine), e.digest(rel1, e.machine)) {
		t.Fatal("the second release holds the Applied digest")
	}
	e.want(e.machine, false, true, "the same content in another encoding")
	var recorded []byte
	if err := e.db.QueryRow(`SELECT content_equal_applied FROM release_machine WHERE release = $1 AND machine = $2`, rel2, e.machine).Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(recorded, e.digest(rel1, e.machine)) {
		t.Fatalf("the release records %x, want the Applied digest %x", recorded, e.digest(rel1, e.machine))
	}
}

// (b) A release that differs in content is pending, and its digest is the byte digest it was.
func TestContentEqualContentDiffers(t *testing.T) {
	e := newContentEqualEnv(t)
	rel1 := e.first()
	e.applied(e.machine, rel1)
	rel2 := e.second("b", nil, of(e.machine, edited(t, contentEqualHostname, "synthetic-other")))
	e.want(e.machine, true, false, "a changed value")
	want := e.digest(rel1, e.machine)
	want[0] ^= 0xff // what moved() gave the unit
	if got := e.digest(rel2, e.machine); !bytes.Equal(got, want) {
		t.Fatalf("the release stores digest %x, want the one its unit carried, %x", got, want)
	}
	var recorded []byte
	if err := e.db.QueryRow(`SELECT content_equal_applied FROM release_machine WHERE release = $1 AND machine = $2`, rel2, e.machine).Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if recorded != nil {
		t.Fatalf("a release that differs in content records %x", recorded)
	}
}

// (c) A Desired release without a redacted configuration is pending, and so is one whose Applied has none.
func TestContentEqualNeedsBothRedactedTexts(t *testing.T) {
	t.Run("Desired", func(t *testing.T) {
		e := newContentEqualEnv(t)
		e.applied(e.machine, e.first())
		e.second("c1", nil, of(e.machine, func(m *unitMachine) { moved(m); m.redacted = nil }))
		e.want(e.machine, true, false, "no redacted text of Desired")
	})
	t.Run("Applied", func(t *testing.T) {
		e := newContentEqualEnv(t)
		e.applied(e.machine, e.first(of(e.machine, func(m *unitMachine) { m.redacted = nil })))
		e.second("c2", nil, of(e.machine, requoted(t)))
		e.want(e.machine, true, false, "no redacted text of Applied")
	})
}

// (d) An open drift stays what it was: it shows beside the verdict, and a revert plan is made as before.
func TestContentEqualWithOpenDrift(t *testing.T) {
	e := newContentEqualEnv(t)
	e.applied(e.machine, e.first())
	opened := openDriftOn(t, e.db, e.machine)
	rel2 := e.second("d", nil, of(e.machine, requoted(t)))
	e.readableBase(e.ibr)
	m := e.want(e.machine, false, true, "an open drift")
	if m.OpenDrift == nil || m.OpenDrift.Revision != opened {
		t.Fatalf("the drift opened at revision %d reads %+v after the publication", opened, m.OpenDrift)
	}
	got := decode[struct {
		ID          string `json:"id"`
		DriftRecord *int64 `json:"driftRecord"`
	}](t, e.plan(e.robot, "k-ce-d-plan-0123456789", applyBody(rel2, e.machine, "")), http.StatusCreated)
	if got.DriftRecord == nil || *got.DriftRecord != opened {
		t.Fatalf("the plan made on a drifted machine binds drift record %v, want %d: it is no revert", got.DriftRecord, opened)
	}
	var expected []byte
	if err := e.db.QueryRow(`SELECT expected_digest FROM plan WHERE id = $1`, got.ID).Scan(&expected); err != nil {
		t.Fatal(err)
	}
	if want := bytes.Repeat([]byte{9}, 32); !bytes.Equal(expected, want) {
		t.Fatalf("the revert expects %x, want the drifted digest %x", expected, want)
	}
}

// (e) A release that records nothing, as one published before the column does, reads pending once Applied is
// the release it would have equalled. Here the release is published while Applied holds a digest other than its
// release's own (what an adoption leaves), so no verdict is recorded.
func TestContentEqualNoRecordedVerdict(t *testing.T) {
	e := newContentEqualEnv(t)
	rel1 := e.first()
	e.applied(e.machine, rel1)
	mustExec(t, e.db, `UPDATE machine_state SET applied_digest = $2 WHERE machine = $1`, e.machine, bytes.Repeat([]byte{7}, 32))
	rel2 := e.second("e", nil, of(e.machine, requoted(t)))
	e.applied(e.machine, rel1)
	e.want(e.machine, true, false, "a release with no record")
	var recorded []byte
	if err := e.db.QueryRow(`SELECT content_equal_applied FROM release_machine WHERE release = $1 AND machine = $2`, rel2, e.machine).Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if recorded != nil {
		t.Fatalf("a release published against another Applied digest records %x", recorded)
	}
}

// (f) A source the machine's assignment selects, moved between the two releases, reads pending for that machine,
// although the two redacted configurations are equal: only the source comparison tells.
func TestContentEqualSelectedSourceMoved(t *testing.T) {
	e := newContentEqualEnv(t)
	e.applied(e.machine, e.first())
	e.second("f", e.plainNetwork, of(e.machine, requoted(t)))
	e.want(e.machine, true, false, "the network fragment, which the assignment selects, has a new revision")
}

// (f2) A fragment changed for one machine leaves every other machine, whose assignment does not select it, not
// pending: both machines are covered, and only the one that selects the fragment reads pending.
func TestContentEqualOtherMachinesStayEqual(t *testing.T) {
	e := newContentEqualEnv(t)
	other := e.secondMachine(constants.DefaultKubernetesVersion)
	rel1 := e.first()
	e.applied(e.machine, rel1)
	e.applied(other, rel1)
	rel2 := e.second("f2", e.plainNetwork, of(e.machine, requoted(t)), of(other, quotedKind(t)))
	if bytes.Equal(e.digest(rel2, other), e.digest(rel1, other)) {
		t.Fatal("the second release holds the Applied digest of the other machine")
	}
	e.want(e.machine, true, false, "the machine that selects the moved fragment")
	e.want(other, false, true, "the machine that does not")
}

// (g) When an apply moves Applied, the machine reads pending again, from the digests.
func TestContentEqualAppliedMoves(t *testing.T) {
	e := newContentEqualEnv(t)
	e.applied(e.machine, e.first())
	e.second("g", nil, of(e.machine, requoted(t)))
	e.want(e.machine, false, true, "before Applied moves")
	mustExec(t, e.db, `UPDATE machine_state SET applied_digest = $2 WHERE machine = $1`, e.machine, bytes.Repeat([]byte{9}, 32))
	e.want(e.machine, true, false, "Applied is another digest")
}

// (h) A change of quoting that changes a scalar's type reads pending: "false" is no false.
func TestContentEqualScalarTypeChange(t *testing.T) {
	e := newContentEqualEnv(t)
	e.applied(e.machine, e.first())
	e.second("h", nil, of(e.machine, edited(t, ": false\n", ": \"false\"\n")))
	e.want(e.machine, true, false, "a bool written as a string")
}

// (i) A machinery bump that adds or changes a generated value reads pending, because the redacted configurations
// differ: a token names another value.
func TestContentEqualChangedGeneratedValue(t *testing.T) {
	e := newContentEqualEnv(t)
	e.applied(e.machine, e.first())
	e.second("i", nil, of(e.machine, edited(t, "<redacted:", "<redacted:x")))
	e.want(e.machine, true, false, "another token")
}

// A release compiled on a thinned import base records no content-equal verdict (persistence-api.md §3.2.2): no
// node was read to make the base. The thinned release is Applied, and the next release inherits its base, so
// both name the same thinned base and only that rule keeps the machine pending.
func TestContentEqualNotForAThinnedBase(t *testing.T) {
	e := newContentEqualEnv(t)
	e.applied(e.machine, e.first())
	thin := func() {
		rev := id.New(id.ImportBase)
		tx, err := e.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, tx, `INSERT INTO import_base_revision (id, machine, parent, document, embedded, machine_role, created_at, author)
			SELECT $1, machine, id, document, embedded, machine_role, now(), author FROM import_base_revision WHERE id = $2`, rev, e.ibr)
		mustExec(t, tx, `INSERT INTO import_base_reference (revision, name, kind, version, encoding, generation)
			SELECT $1, name, kind, version, encoding, generation FROM import_base_reference WHERE revision = $2`, rev, e.ibr)
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		mustExec(t, e.db, `DELETE FROM draft_entry WHERE draft = $1 AND machine = $2`, e.draft, e.machine)
		mustExec(t, e.db, `INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision)
			VALUES ($1, $2, 'import-base', $3, $4)`, e.draft, e.cluster, e.machine, rev)
	}
	e.applied(e.machine, e.second("thin1", thin))
	e.second("thin2", nil, of(e.machine, requoted(t)))
	e.want(e.machine, true, false, "a release on a thinned import base")
}

// named gives the unit the hostname the compiler filled from the machine's name. The redacted text is left as it
// is: where the name equals the value of a secret reference, the text masks it, and two names then read the same.
func named(name string) func(*unitMachine) {
	return func(m *unitMachine) {
		m.hostname = compile.Hostname{Source: compile.HostnameMachineName, Name: name}
	}
}

// A rename between two releases changes the hostname the machine takes, whatever the redacted texts show: where
// both names equal values of secret references the texts mask both to one token, so only the hostname each
// release recorded tells the rename (Codex review of ginsys/bronzeward#1575).
func TestContentEqualNotForAMaskedRename(t *testing.T) {
	e := newContentEqualEnv(t)
	e.applied(e.machine, e.first(of(e.machine, named("old-name"))))
	e.second("rename", nil, of(e.machine, func(m *unitMachine) {
		requoted(t)(m)
		named("new-name")(m)
	}))
	e.want(e.machine, true, false, "a rename whose redacted text does not show it")
}

// The control of the case above: the same filled hostname in both releases leaves the machine equal in content.
func TestContentEqualSameFilledHostname(t *testing.T) {
	e := newContentEqualEnv(t)
	e.applied(e.machine, e.first(of(e.machine, named("same-name"))))
	e.second("same-name", nil, of(e.machine, func(m *unitMachine) {
		requoted(t)(m)
		named("same-name")(m)
	}))
	e.want(e.machine, false, true, "the same filled hostname")
}

// A machine whose Applied is an adoption records nothing here (choice §17.48), even where the adopted digest is
// the Applied release's own, as it is when the import base held the release's bytes: only the source tells.
func TestContentEqualNotForAnAdoptionOfTheSameBytes(t *testing.T) {
	e := newContentEqualEnv(t)
	rel1 := e.first()
	e.applied(e.machine, rel1)
	mustExec(t, e.db, `UPDATE machine_state SET applied_source = 'adoption' WHERE machine = $1`, e.machine)
	var coincide bool
	if err := e.db.QueryRow(`SELECT s.applied_digest = rm.configuration_digest AND s.applied_source = 'adoption'
		FROM machine_state s JOIN release_machine rm ON rm.release = s.applied_release AND rm.machine = s.machine
		WHERE s.machine = $1`, e.machine).Scan(&coincide); err != nil || !coincide {
		t.Fatalf("the adopted digest is not the Applied release's own (%v, %v)", coincide, err)
	}
	rel2 := e.second("adopt-same", nil, of(e.machine, requoted(t)))
	e.noVerdict(rel2, e.machine)
	e.want(e.machine, true, false, "an adopted machine whose import base is the release's bytes")
}

// A machine whose Applied is an adoption (its digest is the import base's, choice §17.48) records nothing here.
func TestContentEqualNotForAnAdoption(t *testing.T) {
	e := newContentEqualEnv(t)
	rel1, base := e.published()
	e.adopted(rel1, base)
	rel2 := e.second("adopt", nil, of(e.machine, requoted(t)))
	if m := e.read(e.machine); !m.PendingConvergence || m.ContentEqual {
		t.Fatalf("an adopted machine reads pendingConvergence %t, contentEqual %t", m.PendingConvergence, m.ContentEqual)
	}
	e.noVerdict(rel2, e.machine)
}
