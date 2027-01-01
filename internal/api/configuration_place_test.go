package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
)

// The read of one place of persistence-api.md §3.1.2.

type placeEnv struct {
	*buildEnv
	rel   string
	names map[string]string // of machines, by identifier
}

func newPlaceEnv(t *testing.T) placeEnv {
	t.Helper()
	b := newBuildEnv(t)
	b.fragment("network", "site", label("tier", "a"))
	rel, base := b.published()
	b.adopted(rel, base)
	for _, table := range []string{"release_machine", "import_base_revision"} {
		mustExec(t, b.db, `ALTER TABLE `+table+` DISABLE TRIGGER USER`)
	}
	mustExec(t, b.db, `ALTER TABLE release_machine DROP CONSTRAINT release_machine_publication_observation`)
	return placeEnv{b, rel, map[string]string{b.machine: "first"}}
}

// text is a published fragment, stored as an ingestion leaves it.
func (e placeEnv) text(name, layer, text string, marks ...ingest.Path) string {
	e.t.Helper()
	src, frv := e.ingested(text, marks...), id.New(id.FragmentRevision)
	e.store(`INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now())`, "fragment_reference", src, frv, e.cluster, name, layer, src.document, e.seed, src.embedded)
	e.fragmentHead(name, layer, frv, 1)
	return frv
}

// joins is a machine that runs the release of the first one, "" for none, with the fragments, each as layer/name.
func (e placeEnv) joins(name, role string, based bool, fragments ...string) string {
	e.t.Helper()
	return e.joinsWith(name, role, based, nil, fragments...)
}

// joinsWith is joins with an assignment that selects the profiles too.
func (e placeEnv) joinsWith(name, role string, based bool, profiles []string, fragments ...string) string {
	e.t.Helper()
	m, ibr := id.New(id.Machine), id.New(id.ImportBase)
	mustExec(e.t, e.db, `INSERT INTO machine (id, cluster, talos_node_id, name, scope_state, created_at, talos_endpoint, platform)
		SELECT $1, cluster, $1, $2, scope_state, now(), talos_endpoint, platform FROM machine WHERE id = $3`, m, name, e.machine)
	e.names[m] = name
	if based {
		mustExec(e.t, e.db, `INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest,
				baseline_digest_key, configuration_digest, created_at, author, machine_role, writer)
			SELECT $1, $2, 'machine: {}', '[]', baseline_ciphertext, baseline_digest, baseline_digest_key, configuration_digest, now(),
				author, nullif($3, ''), pg_current_xact_id() FROM import_base_revision WHERE id = $4`, ibr, m, role, e.ibr)
		mustExec(e.t, e.db, `INSERT INTO release_machine (publication_observation, release, cluster, machine, import_base_revision, mode,
				ciphertext, ciphertext_digest, configuration_digest, provenance, key_name, hostname_source)
			SELECT publication_observation, release, cluster, $1, $2, mode, ciphertext, ciphertext_digest, configuration_digest, '[]',
				key_name, 'none' FROM release_machine WHERE release = $3 AND machine = $4`, m, ibr, e.rel, e.machine)
		mustExec(e.t, e.db, `INSERT INTO machine_state (machine, applied_release, applied_digest, applied_source, baseline_revision)
			SELECT $1, applied_release, applied_digest, applied_source, 1 FROM machine_state WHERE machine = $2`, m, e.machine)
	}
	p := *e.publishEnv
	d := *p.draftEnv
	d.machine, p.draftEnv = m, &d
	mustExec(e.t, e.db, `INSERT INTO assignment (id, cluster, machine, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, $2, $3, $4, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, id.New(id.Assignment), e.cluster, m, p.assignmentRevision(profiles, fragments...))
	return m
}

func (e placeEnv) at(place string) configurationPlaceBody {
	e.t.Helper()
	rec := e.do(e.api, call{method: "GET", path: prefix + "/clusters/" + e.cluster + "/configuration?place=" + place, token: e.human("h-viewer")})
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("ETag") != "" {
		e.t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	e.noSecretIn(rec.Body.String())
	var b configurationPlaceBody
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		e.t.Fatal(err)
	}
	return b
}

func (e placeEnv) called(ids []string) string {
	var out []string
	for _, m := range ids {
		out = append(out, e.names[m])
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func (e placeEnv) machines(ms []configurationMachine) string {
	var ids []string
	for _, m := range ms {
		ids = append(ids, m.ID)
	}
	return e.called(ids)
}

// lines is what the answer says of a setting, a line for each group of machines.
func (e placeEnv) lines(b configurationPlaceBody, document, pointer string) string {
	var out []string
	for _, s := range b.Settings {
		if s.Document != document || s.Pointer != pointer {
			continue
		}
		line := e.called(s.Machines) + ": " + configurationBody{Settings: []configurationSetting{s.configurationSetting}}.line(document, pointer)
		for _, o := range s.OverriddenBy {
			value := "(secret)"
			if o.Value != nil {
				value = *o.Value
			} else if o.Deleted {
				value = "(deleted)"
			}
			line += "; over " + o.Place + " " + o.Fragment + " " + value + " at " + e.called(o.Machines)
		}
		out = append(out, line)
	}
	slices.Sort(out)
	return strings.Join(out, " | ")
}

func TestConfigurationPlaces(t *testing.T) {
	e := newPlaceEnv(t)
	labels := func(l string) string { return yamlDoc("KubeNodeConfig", "labels: {"+l+"}\n") }
	e.text("wide", "global", labels("tier: a, zone: north, gone: x")+"---\n"+buildFragment(""))
	e.text("other", "cluster", labels("tier: b, zone: north"))
	e.text("planes", "role", labels("tier: c, zone: north")+"---\n"+yamlDoc("KubeNodeConfig", "labels:\n  gone:\n    $patch: delete\n"))
	e.text("mine", "override", labels("tier: d, only: \"1\"")+"---\n"+buildFragment(""))
	e.joins("cp1", "controlplane", true, "global/wide", "role/planes")
	e.joins("cp2", "controlplane", true, "global/wide", "role/planes", "override/mine")
	e.joins("w1", "worker", true, "cluster/other")
	e.joins("w2", "worker", true, "global/wide", "cluster/other")
	e.joins("unknown", "", true, "global/wide")
	e.joins("new", "", false, "global/wide")
	before := configurationEnv{e.buildEnv}.rows()
	all, planes, workers := e.at("all"), e.at("controlplane"), e.at("worker")
	if after := (configurationEnv{e.buildEnv}).rows(); after != before {
		t.Errorf("the reads changed rows: %s, then %s", before, after)
	}
	const password = "/machine/registries/config/reg.example.test/auth/password"
	for _, c := range []struct{ what, got, want string }{
		{"machines, all", e.machines(all.Machines) + "; " + e.machines(all.WithoutRole), "cp1 cp2 first new unknown w1 w2; "},
		{"machines, control planes", e.machines(planes.Machines) + "; " + e.machines(planes.WithoutRole), "cp1 cp2; first new unknown"},
		{"machines, workers", e.machines(workers.Machines) + "; " + e.machines(workers.WithoutRole), "w1 w2; first new unknown"},
		{"tier, all", e.lines(all, "KubeNodeConfig", "/labels/tier"),
			"cp1 cp2 unknown: place a; over role planes c at cp1 cp2; over machine mine d at cp2 | first: place a | " +
				"w1: place b | w2: undecided -; sides all wide a; sides all other b"},
		{"zone, all", e.lines(all, "KubeNodeConfig", "/labels/zone"),
			"cp1 cp2 unknown: place north | w1: place north | w2: place north; same all other north"},
		{"gone, all", e.lines(all, "KubeNodeConfig", "/labels/gone"), "cp1 cp2 unknown w2: place x; over role planes (deleted) at cp1 cp2"},
		{"secret, all", e.lines(all, "", password), "cp1 cp2 unknown w2: place (secret); over machine mine (secret) at cp2"},
		{"tier, control planes", e.lines(planes, "KubeNodeConfig", "/labels/tier"), "cp1 cp2: place c; beats all wide a; over machine mine d at cp2"},
		{"gone, control planes", e.lines(planes, "KubeNodeConfig", "/labels/gone"), "cp1 cp2: place (deleted); beats all wide x"},
		{"what only the wider place gives", e.lines(planes, "", password), ""},
		{"what only one machine gives", e.lines(all, "KubeNodeConfig", "/labels/only"), ""},
		{"settings of the workers' place", fmt.Sprint(len(workers.Settings)), "0"},
	} {
		if c.got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.what, c.got, c.want)
		}
	}
	for _, b := range []configurationPlaceBody{all, planes, workers} {
		if !b.OwnTextNotRead || b.Compared || !b.Readable || b.Reason != nil || len(b.Refused) != 0 {
			t.Errorf("%s: %+v", b.Place, b)
		}
	}
}

// TestConfigurationPlaceFaults: a fault with its machines, and a fragment that cannot be read as settings.
func TestConfigurationPlaceFaults(t *testing.T) {
	e := newPlaceEnv(t)
	e.text("wide", "global", label("tier", "a"))
	e.joins("cp1", "controlplane", true, "global/wide", "site/lost")
	e.joins("cp2", "controlplane", true, "global/wide", "site/lost")
	e.joins("w1", "worker", true, "global/wide")
	faults := func(b configurationPlaceBody) (out string) {
		for _, f := range b.Refused {
			out += f.Cause + " " + f.Fragment + " " + f.Layer + " at " + e.called(f.Machines)
		}
		return out
	}
	const lost = "no-revision lost site at cp1 cp2"
	if got := faults(e.at("controlplane")); got != lost {
		t.Errorf("control planes: %q", got)
	}
	if got := faults(e.at("worker")); got != "" {
		t.Errorf("workers: %q", got)
	}
	const v1, twice = "version: v1alpha1\nmachine:\n  sysctls: {vm.z: \"1\"}\n", "machine:\n  sysctls: {$patch: replace, vm.x: \"1\"}\n"
	frv, other := e.text("odd", "override", v1), e.text("odder", "override", v1)
	e.text("v1", "global", v1)
	beta, narrow := e.text("v2", "global", v1), e.text("v3", "role", v1)
	e.text("same", "role", buildFragment(""))
	mustExec(t, e.db, `ALTER TABLE fragment_revision DISABLE TRIGGER USER`)
	stored := func(revision, document string) {
		mustExec(t, e.db, `UPDATE fragment_revision SET document = $2 WHERE id = $1`, revision, document)
	}
	stored(frv, twice)
	stored(other, twice)
	stored(beta, strings.Replace(v1, "v1alpha1", "v1beta1", 1))
	stored(narrow, strings.Replace(v1, "v1alpha1", "v1beta1", 1))
	e.joins("w2", "worker", true, "global/wide", "override/odd")
	e.joins("w4", "worker", true, "global/wide", "override/odder", "override/odd")
	e.joins("w5", "worker", true, "global/wide", "global/v1", "global/v2")
	e.joins("w6", "worker", true, "global/v2", "global/v1") // the same two, in the other order
	e.joins("w7", "worker", true, "global/v1", "role/v3")   // two that stand at two places
	notRead := func(b configurationPlaceBody) string {
		var out []string
		for _, n := range b.NotRead {
			line := ""
			for _, f := range n.Fragments {
				line += f.Layer + "/" + f.Fragment + " "
			}
			out = append(out, line+"at "+e.called(n.Machines))
		}
		slices.Sort(out)
		return strings.Join(out, "; ")
	}
	b := e.at("all")
	if got := notRead(b); got != "global/v1 global/v2 at w5 w6; global/v1 role/v3 at w7; override/odd at w2 w4; override/odder at w4" {
		t.Errorf("not read: %s", got)
	}
	if b.Readable || b.Reason == nil || *b.Reason != unreadText || len(b.Settings) != 0 || len(b.Machines) != 9 || faults(b) != lost {
		t.Errorf("%+v", b)
	}
	if b = e.at("controlplane"); !b.Readable || b.NotRead == nil || len(b.NotRead) != 0 {
		t.Errorf("a fragment of a worker makes the control planes unreadable: %+v", b)
	}
	stored(other, "machine: {}")
	stored(beta, v1)
	stored(narrow, v1)
	// An old text can hold a secret as text, from before the pinned machinery knew its field.
	stored(frv, "machine:\n  registries:\n    config:\n      reg.example.test:\n        auth: {password: plain-in-the-fragment}\n")
	e.joins("w3", "worker", true, "role/same", "override/odd")
	const password = "/machine/registries/config/reg.example.test/auth/password"
	if got := e.lines(e.at("worker"), "", password); got != "w3: place (secret); over machine odd (secret) at w3" {
		t.Errorf("a secret held as text: %s", got)
	}
	const named = "machine:\n  nodeLabels: {&p x: y}\n  registries:\n    config:\n      reg.example.test:\n        auth: {password: *p}\n"
	stored(other, named)
	if got := notRead(e.at("worker")); got != "override/odder at w4" {
		t.Errorf("a secret as the name of a setting: %s", got)
	}
	stored(other, "version: v1beta1\n"+named)
	stored(frv, v1)
	if got := notRead(e.at("worker")); got != "override/odd override/odder at w4; override/odder at w4" {
		t.Errorf("the same beside another version: %s", got)
	}
}

// TestConfigurationPlaceSaysTheSame: what a narrower place spells in another way is no other value, and no
// machine's own text is read.
func TestConfigurationPlaceSaysTheSame(t *testing.T) {
	e := newPlaceEnv(t)
	mount := func(entry string) string { return "machine:\n  kubelet:\n    extraMounts:\n      - {" + entry + "}\n" }
	e.text("wide", "global", mount("destination: /mnt, source: /src"))
	e.text("again", "role", mount("source: /src, destination: /mnt"))
	e.text("more", "role", mount("source: /other, destination: /mnt"))
	m := e.joins("w1", "worker", true, "global/wide", "role/again")
	e.joins("w2", "worker", true, "global/wide", "role/more")
	mustExec(t, e.db, `UPDATE import_base_revision SET embedded = '[1]' WHERE machine = $1`, m) // a read of it fails
	b := e.at("all")
	var over []string
	for _, s := range b.Settings {
		for _, o := range s.OverriddenBy {
			over = append(over, o.Fragment+" at "+e.called(o.Machines))
		}
	}
	if got := strings.Join(over, "; "); got != "more at w2" {
		t.Errorf("said otherwise: %q in %+v", got, b.Settings)
	}
}

// TestConfigurationPlaceOrder: two machines that have the same fragments in another order share a line, and a
// narrower delete of the block around a deleted setting says the same as that delete.
func TestConfigurationPlaceOrder(t *testing.T) {
	e := newPlaceEnv(t)
	both := func(tier string) string { return yamlDoc("KubeNodeConfig", "labels: {tier: "+tier+", zone: north}\n") }
	e.text("a", "global", both("a"))
	e.text("b", "global", both("b"))
	e.text("c", "role", label("tier", "c"))
	e.text("one", "global", yamlDoc("KubeNodeConfig", "labels:\n  gone:\n    $patch: delete\n"))
	e.text("block", "role", yamlDoc("KubeNodeConfig", "labels:\n  $patch: delete\n"))
	e.joins("w1", "worker", true, "global/a", "global/b", "role/c")
	e.joins("w2", "worker", true, "global/b", "global/a", "role/c")
	e.joins("w3", "worker", true, "global/one", "role/block")
	all, workers := e.at("all"), e.at("worker")
	for _, c := range []struct{ what, got, want string }{
		{"beaten", e.lines(workers, "KubeNodeConfig", "/labels/tier"), "w1 w2: place c; beats all a a; beats all b b"},
		{"refused", e.lines(all, "KubeNodeConfig", "/labels/tier"), "first: place a | w1 w2: undecided -; sides all a a; sides all b b; over role c c at w1 w2"},
		{"the same", e.lines(all, "KubeNodeConfig", "/labels/zone"), "w1 w2: place north; same all b north"},
		{"deleted", e.lines(all, "KubeNodeConfig", "/labels/gone"), "w3: place (deleted)"},
	} {
		if c.got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.what, c.got, c.want)
		}
	}
}

// TestConfigurationPlaceOfMany reads a cluster of 100 machines; the readings go in the report.
func TestConfigurationPlaceOfMany(t *testing.T) {
	e := newPlaceEnv(t)
	var body strings.Builder
	for i := range 40 {
		fmt.Fprintf(&body, "  l%d: v\n", i)
	}
	e.text("wide", "global", yamlDoc("KubeNodeConfig", "labels:\n"+body.String()))
	for i := range 99 {
		name := fmt.Sprintf("n%d", i)
		e.text(name, "override", label("l0", name))
		e.joins(name, []string{"controlplane", "worker"}[min(i/5, 1)], true, "global/wide", "override/"+name)
	}
	var took []time.Duration
	for range 5 {
		at := time.Now()
		b := e.at("all")
		took = append(took, time.Since(at).Round(time.Millisecond))
		if len(b.Machines) != 100 || len(b.Settings) != 42 { // 40 labels, the first machine's own and an empty block
			t.Fatalf("%d machines, %d settings", len(b.Machines), len(b.Settings))
		}
	}
	slices.Sort(took)
	t.Log(took)
}
