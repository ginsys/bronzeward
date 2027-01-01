package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	talosconfig "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"
	"github.com/siderolabs/talos/pkg/machinery/config/generate"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"

	"github.com/ginsys/bronzeward/internal/talos"
)

// A cluster takes a machine that runs its Talos minor or a newer listed one (compilation.md §10.2).

// without takes the documents of these kinds out of a generated configuration: each component is
// then left to the default image of the machine's Talos.
func without(text string, kinds ...string) string {
	docs := slices.DeleteFunc(strings.Split(text, "---\n"), func(d string) bool {
		return slices.ContainsFunc(kinds, func(k string) bool { return strings.Contains(d, "kind: "+k+"\n") })
	})
	return strings.Join(docs, "---\n")
}

func generatedWorker(t *testing.T) string {
	t.Helper()
	in, err := generate.NewInput("build-test", "https://192.0.2.20:6443", "1.37.1", generate.WithInstallDisk("/dev/sda"),
		generate.WithVersionContract(talosconfig.TalosVersion1_14))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := in.Config(machine.TypeWorker)
	if err != nil {
		t.Fatal(err)
	}
	out, err := cfg.EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

var allImageKinds = []string{"KubeletConfig", "KubeAPIServerConfig", "KubeControllerManagerConfig", "KubeSchedulerConfig", "KubeProxyConfig"}

// publishedOrRefused compiles the draft and, where that passes, commits it.
func (b *buildEnv) publishedOrRefused() *refusal {
	b.t.Helper()
	u, ref := b.build()
	if ref != nil {
		return ref
	}
	b.unit = u
	_, ref = b.commit()
	return ref
}

func TestPublicationNewerMachine(t *testing.T) {
	control := generatedConfig(t, "1.37.1")
	worker := generatedWorker(t)
	for _, c := range []struct {
		name, contract, version, text, cause string // no cause publishes
		says                                 []string
	}{
		{name: "older", version: "v1.13.4", text: control, cause: "minor-mismatch",
			says: []string{"runs Talos v1.13, older than the cluster's v1.14", "upgrade it to v1.14 or a newer supported version"}},
		{name: "same, nothing named", version: "v1.14.5", text: without(control, allImageKinds...)},
		{name: "newer, all named", version: "v1.15.0", text: control},
		{name: "newer, no kubelet image", version: "v1.15.0", text: without(control, "KubeletConfig"), cause: "unnamed-image",
			says: []string{"runs Talos v1.15", "names no image for the kubelet;", "name Kubernetes v1.37.1"}},
		{name: "newer, two control plane images", version: "v1.15.0", text: without(control, "KubeSchedulerConfig", "KubeProxyConfig"),
			cause: "unnamed-image", says: []string{"names no image for the scheduler and proxy;"}},
		{name: "newer worker, kubelet named", version: "v1.15.0", text: worker},
		{name: "newer worker, nothing named", version: "v1.15.0", text: without(worker, "KubeletConfig"), cause: "unnamed-image",
			says: []string{"names no image for the kubelet;"}},
		{name: "newer, Kubernetes it does not take", version: "v1.15.0", text: generatedConfig(t, "1.32.4"),
			cause: "unsupported-kubernetes", says: []string{"does not take Kubernetes v1.32.4"}},
		{name: "newer, not listed", version: "v1.16.0", text: control, cause: "minor-mismatch",
			says: []string{"runs Talos v1.16, which this Bronzeward does not support; a newer Bronzeward may"}},
		{name: "a v1.15 cluster, nothing named", contract: "v1.15", version: "v1.15.0", text: without(control, allImageKinds...)},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBuildEnv(t)
			if c.contract != "" {
				mustExec(t, b.db, `UPDATE cluster SET contract = $2 WHERE id = $1`, b.cluster, c.contract)
			}
			_, r := b.publicationReader()
			r.version = c.version
			b.importBase(b.machine, c.text)
			ref := b.publishedOrRefused()
			if c.cause == "" {
				if ref != nil {
					t.Fatal(ref.detail, ref.extra)
				}
				return
			}
			if ref == nil || ref.status != 422 || ref.extra["rule"] != "publication-version" || ref.extra["cause"] != c.cause ||
				ref.extra["machine"] != b.machine {
				t.Fatalf("refusal %+v; want %s", ref, c.cause)
			}
			for _, s := range c.says {
				if !strings.Contains(ref.detail, s) {
					t.Errorf("detail %q does not say %q", ref.detail, s)
				}
			}
			if count(t, b.db, `SELECT count(*) FROM release`) != 0 {
				t.Fatal("a refused publication made a release")
			}
		})
	}
}

// The newer machine's unnamed image is said before the machines' differing versions, with the
// version the release would otherwise record.
func TestPublicationUnnamedBeforeDifferingVersions(t *testing.T) {
	b := newBuildEnv(t)
	second := b.secondMachine("1.36.2")
	var endpoint string
	if err := b.db.QueryRow(`SELECT talos_endpoint FROM machine WHERE id = $1`, b.machine).Scan(&endpoint); err != nil {
		t.Fatal(err)
	}
	b.importBase(b.machine, without(generatedConfig(t, "1.37.1"), "KubeletConfig"))
	dial := b.a.o.dial
	b.a.o.dial = func(ctx context.Context, tc []byte, ep string) (talos.Reader, error) {
		r, err := dial(ctx, tc, ep)
		if err == nil && ep == endpoint {
			r.(*publicationReader).version = "v1.15.0"
		}
		return r, err
	}
	_, ref := b.build()
	if ref == nil || ref.extra["cause"] != "unnamed-image" || ref.extra["machine"] != b.machine ||
		!strings.Contains(ref.detail, "name Kubernetes v1.36.2") {
		t.Fatalf("refusal %+v; second machine %s", ref, second)
	}
}

// A publication takes no image name away from what the machine's newest release has, on any Talos
// version: the image would go back to a default that nobody chose.
func TestPublicationImageNameRemoved(t *testing.T) {
	all := generatedConfig(t, "1.37.1")
	noProxy := without(all, "KubeProxyConfig")
	const byFragment = "cluster:\n  proxy:\n    image: registry.k8s.io/kube-proxy:v1.37.1\n"
	const off = "cluster:\n  proxy:\n    disabled: true\n"
	type step struct{ base, fragment string }
	for _, c := range []struct {
		name    string
		steps   []step
		refused bool // the last step
	}{
		{"the first release names none", []step{{noProxy, ""}}, false},
		{"an import again names it no more", []step{{all, ""}, {noProxy, ""}}, true},
		{"a fragment names it instead", []step{{all, ""}, {noProxy, byFragment}}, false},
		{"the fragment that named it no longer does", []step{{noProxy, byFragment}, {noProxy, ""}}, true},
		{"back to the text of a release that named none", []step{{noProxy, ""}, {noProxy, byFragment}, {noProxy, ""}}, true},
		{"the name moves to the component's document", []step{{noProxy, byFragment}, {all, ""}}, false},
		{"the component is switched off", []step{{all, ""}, {noProxy, off}}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBuildEnv(t)
			for i, s := range c.steps {
				change := func() {
					b.importBase(b.machine, s.base)
					b.fragment("network", "site", buildFragment("  env:\n    BW_COPY: *secret\n"+s.fragment))
				}
				var ref *refusal
				if i == 0 {
					change()
					ref = b.publishedOrRefused()
				} else if ref = b.drafted("k-names-0123456789-"+string(rune('a'+i)), change); ref == nil {
					_, ref = b.commit()
				}
				if c.refused && i == len(c.steps)-1 {
					if ref == nil || ref.status != 422 || ref.extra["cause"] != "image-name-removed" || ref.extra["machine"] != b.machine ||
						!strings.Contains(ref.detail, "names an image for the proxy") {
						t.Fatalf("step %d: refusal %+v", i, ref)
					}
					return
				}
				if ref != nil {
					t.Fatalf("step %d: %s %v", i, ref.detail, ref.extra)
				}
			}
		})
	}
}

// A machine upgraded between the publication's read and its commit: the release holds only if it
// takes the newer Talos.
func TestPublicationUpgradedBeforeCommit(t *testing.T) {
	all := generatedConfig(t, "1.37.1")
	for _, c := range []struct {
		name, text string
		refused    bool
	}{
		{"named", all, false},
		{"unnamed", without(all, "KubeletConfig"), true},
		{"named, a Kubernetes the newer does not take", generatedConfig(t, "1.32.4"), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBuildEnv(t)
			_, r := b.publicationReader()
			b.importBase(b.machine, c.text)
			u, ref := b.build()
			if ref != nil {
				t.Fatal(ref.detail, ref.extra)
			}
			r.version = "v1.15.0"
			if _, err := b.a.observe(t.Context(), b.machine, observeFor{purpose: "drift"}); err != nil {
				t.Fatal(err)
			}
			b.unit = u
			rel, ref := b.commit()
			if !c.refused {
				if ref != nil || rel == "" {
					t.Fatalf("published %q: %+v", rel, ref)
				}
				return
			}
			if ref == nil || ref.status != 409 || ref.extra["cause"] != "newer-observation" || rel != "" {
				t.Fatalf("published %q: %+v", rel, ref)
			}
		})
	}
}

// namesKubelet is the redacted configuration of a worker release that names its one image.
const namesKubelet = "machine:\n  type: worker\n  kubelet:\n    image: registry.k8s.io/kubelet:v1.36.0\n"

const (
	causeOlder = "the machine runs Talos v1.12, older than the release's v1.14; upgrade it to v1.14 or a newer supported " +
		"version, then plan again"
	causeUnlisted = "the machine runs Talos v1.16, which this Bronzeward does not support; a newer Bronzeward may"
	causeUnnamed  = "the machine runs Talos v1.15 and the release names no image for the kubelet; publish a version that " +
		"names Kubernetes v1.36.0, then plan again"
	causeUnshown = "the machine runs Talos v1.15, and whether the release names its Kubernetes images cannot be read; " +
		"publish a new version, then plan again"
	causeKubernetes = "the machine runs Talos v1.15, which does not take the release's Kubernetes v1.32.4; upgrade Kubernetes " +
		"outside Bronzeward, import the machine again, publish, then plan again"
	causeNoVersion  = "the evidence shows no running Talos version"
	causeContradict = "a newer observation contradicts the evidence"
)

// newerCommitEnv is newCommitEnv of a release whose redacted configuration is target, "" for the
// fixture's, which names no image; newerAttemptEnv commits it on a v1.14 machine.
func newerCommitEnv(t *testing.T, target string) *commitEnv {
	t.Helper()
	return commitOn(t, newPlanEnvWith(t, "", target), "")
}

func newerAttemptEnv(t *testing.T, target string) *attemptEnv {
	t.Helper()
	ae := &attemptEnv{commitEnv: newerCommitEnv(t, target)}
	ae.commit(t)
	return ae
}

// releaseKubernetes rewrites the Kubernetes version the plan's release records.
func releaseKubernetes(t *testing.T, ce *commitEnv, version string) {
	t.Helper()
	mustExec(t, ce.db, `ALTER TABLE release DISABLE TRIGGER immutable_rows`)
	mustExec(t, ce.db, `UPDATE release SET kubernetes_version = $2 WHERE id = (SELECT release FROM plan WHERE id = $1)`,
		ce.pid, version)
	mustExec(t, ce.db, `ALTER TABLE release ENABLE TRIGGER immutable_rows`)
}

func TestCommitmentNewerMachine(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, target, kubernetes, version, cause string }{
		{"newer, named", namesKubelet, "", "v1.15.0", ""},
		{"newer, unnamed", "", "", "v1.15.0", causeUnnamed},
		{"newer, no configuration shown", noRedacted, "", "v1.15.0", causeUnshown},
		{"newer, Kubernetes it does not take", namesKubelet, "v1.32.4", "v1.15.0", causeKubernetes},
		{"same, Kubernetes the newer does not take", namesKubelet, "v1.32.4", "v1.14.5", ""},
		{"older", namesKubelet, "", "v1.12.4", causeOlder},
		{"newer, not listed", namesKubelet, "", "v1.16.0", causeUnlisted},
		{"no version", namesKubelet, "", "", causeNoVersion},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ce := newerCommitEnv(t, c.target)
			if c.kubernetes != "" {
				releaseKubernetes(t, ce, c.kubernetes)
			}
			ce.approveIt(t)
			obs := ce.evidence(t, ce.pid, func(s *evSeed) { s.version = c.version })
			_, err := ce.a.commitPlan(context.Background(), ce.pid)
			if c.cause != "" {
				ce.wantRefused(t, err, "3", c.cause, obs)
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A plan committed before its machine was upgraded is sent after it only if the release still
// holds for the newer Talos.
func TestAttemptAfterUpgrade(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, target, kubernetes string
		refused                  bool
	}{
		{"named", namesKubelet, "", false},
		{"unnamed", "", "", true},
		{"named, a Kubernetes the newer does not take", namesKubelet, "v1.32.4", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ae := newerAttemptEnv(t, c.target)
			if c.kubernetes != "" {
				releaseKubernetes(t, ae.commitEnv, c.kubernetes)
			}
			obs := ae.evidence(t, ae.pid, func(s *evSeed) { s.purpose, s.controller, s.version = "drift", "another", "v1.15.0" })
			_, err := ae.a.recordAttempt(context.Background(), ae.op, 1)
			if c.refused {
				ae.wantAttemptRefused(t, err, "3", causeContradict, obs, "committed", settled{"unresolved", "3", causeContradict})
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A lost response on a machine upgraded meanwhile: the retry is classified and sent only for a
// release that holds for the newer Talos.
func TestRetryAfterUpgrade(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, target         string
		upgradedBeforeSettle bool
		outcome              string
		cause                string // of the retry's refusal
	}{
		{"named", namesKubelet, true, "safe-to-retry", ""},
		{"unnamed", "", true, "failed", ""},
		{"unnamed, upgraded after the classification", "", false, "safe-to-retry", causeUnnamed},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ae := newerAttemptEnv(t, c.target)
			att := ae.sent(t)
			if _, err := ae.a.recordResponse(context.Background(), att.Attempt, answer(talos.ClassTransport)); err != nil {
				t.Fatal(err)
			}
			next := ae.takenOverBy(t)
			start := ae.observed(t, func(o *cobs) { o.purpose, o.shift = "recovery", settleWindow })
			end := ae.observed(t, func(o *cobs) { o.purpose, o.shift = "recovery", settleWindow+time.Minute })
			if _, err := ae.decide(t, next, att.Attempt, start, end, nil); err != nil {
				t.Fatal(err)
			}
			before := ae.observed(t, func(o *cobs) {
				if c.upgradedBeforeSettle {
					o.version = "v1.15.0"
				}
				if err := ae.db.QueryRow(`SELECT expected_digest FROM plan WHERE id = $1`, ae.pid).Scan(&o.digest); err != nil {
					t.Fatal(err)
				}
			})
			r, err := next.settleOperation(context.Background(), ae.op, 2, before)
			if err != nil || r.Outcome != c.outcome {
				t.Fatalf("settled %+v: %v", r, err)
			}
			if c.outcome != "safe-to-retry" {
				return
			}
			ae.evidence(t, ae.pid, func(s *evSeed) { s.controller, s.operation, s.version = next.d.owner.ID, ae.op, "v1.15.0" })
			_, err = next.recordAttempt(context.Background(), ae.op, 2)
			if c.cause == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var refused *attemptRefused
			if !errors.As(err, &refused) || refused.Comparison != "3" || refused.Cause != c.cause {
				t.Fatalf("the retry: %v", err)
			}
		})
	}
}
