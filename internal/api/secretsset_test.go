package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/generate"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"
	"github.com/siderolabs/talos/pkg/machinery/constants"
	"go.yaml.in/yaml/v4"

	"github.com/ginsys/bronzeward/internal/talos/talostest"
)

// PA §3.4 (ginsys/bronzeward#1483): a first key keeps the cluster's whole Talos secrets set at a
// path of its own, names the parts it did not hold, and the act records the set's version.

var allSetParts = []string{
	"cluster-id", "cluster-secret", "bootstrap-token", "trustd-token", "etcd-encryption-key",
	"etcd-ca", "kubernetes-ca", "kubernetes-aggregator-ca", "kubernetes-service-account-key",
}

func (f *firstKeyEnv) setPath() string { return setPrefix + f.cluster }

// madeCluster is a synthetic cluster made as talosctl makes one, under the env cluster's Talos
// cluster ID: its bundle, its control plane configuration and a node that trusts its os CA.
func madeCluster(t *testing.T) (*secrets.Bundle, string, *talostest.Node, talostest.PKI) {
	t.Helper()
	b, err := secrets.NewBundle(secrets.NewFixedClock(time.Now().Add(-time.Hour)), config.TalosVersionCurrent)
	if err != nil {
		t.Fatal(err)
	}
	b.Cluster.ID = talosClusterID(firstKeyClusterKey)
	in, err := generate.NewInput("c", "https://10.0.0.1:6443", constants.DefaultKubernetesVersion, generate.WithSecretsBundle(b))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := in.Config(machine.TypeControlPlane)
	if err != nil {
		t.Fatal(err)
	}
	out, err := cfg.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	n, pki := nodeOfCluster(t, b.Certs.OS, b.Cluster.ID)
	n.SetMachineConfig(t, out)
	return b, string(out), n, pki
}

// setSecrets is every secret of b by the set member that holds it.
func setSecrets(b *secrets.Bundle) map[string]string {
	return map[string]string{
		"clusterSecret":             b.Cluster.Secret,
		"bootstrapToken":            b.Secrets.BootstrapToken,
		"trustdToken":               b.TrustdInfo.Token,
		"secretboxEncryptionSecret": b.Secrets.SecretboxEncryptionSecret,
		"etcdKey":                   string(b.Certs.Etcd.Key),
		"k8sKey":                    string(b.Certs.K8s.Key),
		"k8sAggregatorKey":          string(b.Certs.K8sAggregator.Key),
		"k8sServiceAccountKey":      string(b.Certs.K8sServiceAccount.Key),
	}
}

// forms is a secret as a record could hold it: as it is, in base64, and for a PEM block its first
// line of base64, which a JSON or a folded copy keeps whole.
func forms(secret string) []string {
	out := []string{secret, base64.StdEncoding.EncodeToString([]byte(secret))}
	if lines := strings.Split(secret, "\n"); strings.HasPrefix(secret, "-----BEGIN") && len(lines) > 1 {
		out = []string{lines[1], out[1]}
	}
	return out
}

// jsonBody is an answer as a map, so that a field's absence shows.
func jsonBody(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func missingOf(doc map[string]any) ([]string, bool) {
	list, ok := doc["secretsMissing"].([]any)
	out := []string{}
	for _, v := range list {
		s, _ := v.(string)
		out = append(out, s)
	}
	return out, ok
}

func TestFirstKeyStoresSecretsSet(t *testing.T) {
	for _, kind := range []string{"machine-config", "secrets-bundle", "talosconfig"} {
		t.Run(kind, func(t *testing.T) {
			f := newFirstKeyEnv(t, true)
			b, cfg, n, pki := madeCluster(t)
			bundleText, err := yaml.Marshal(b)
			if err != nil {
				t.Fatal(err)
			}
			doc := map[string]string{"machine-config": cfg, "secrets-bundle": string(bundleText),
				"talosconfig": string(pki.Talosconfig("a:1", "", ""))}[kind]
			rec := f.do(f.api, firstKeyCall(f.author, "k-fk-set-0123456789", f.cluster, kind, doc, n.Endpoint))
			if rec.Code != http.StatusOK {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			answer := jsonBody(t, rec.Body.Bytes())
			if missing, ok := missingOf(answer); !ok || len(missing) != 0 {
				t.Errorf("secretsMissing %v (present %v), want an empty array", missing, ok)
			}
			version, stored := f.kv.latest(f.setPath())
			if version != 1 || f.kv.setWrites != 1 {
				t.Fatalf("the set is at version %d after %d writes", version, f.kv.setWrites)
			}
			for name, want := range setSecrets(b) {
				if stored.set[name] != want {
					t.Errorf("%s: the stored member is not the cluster's", name)
				}
			}
			if stored.set["clusterId"] != b.Cluster.ID || stored.set["ca"] != "" || stored.set["key"] != "" {
				t.Error("the set's cluster ID is not the cluster's, or the set holds the CA key's members")
			}

			var path string
			var ver int
			var created time.Time
			var missing string
			if err := f.db.QueryRow(`SELECT secrets_path, secrets_version, secrets_created_time, array_to_string(secrets_missing, ',')
				FROM first_key_act WHERE cluster = $1`, f.cluster).Scan(&path, &ver, &created, &missing); err != nil {
				t.Fatal(err)
			}
			if path != f.setPath() || ver != 1 || !created.Equal(stored.created) || missing != "" {
				t.Errorf("the act's row names %s version %d at %v missing %q", path, ver, created, missing)
			}
			access := f.do(f.api, call{method: "GET", path: prefix + "/clusters/" + f.cluster + "/talos-access", token: f.author})
			if missing, ok := missingOf(jsonBody(t, access.Body.Bytes())); access.Code != http.StatusOK || !ok || len(missing) != 0 {
				t.Errorf("talos-access: %d, secretsMissing %v (present %v)", access.Code, missing, ok)
			}

			// No value of any part is in the answers, the log or a record.
			for name, secret := range setSecrets(b) {
				for _, form := range forms(secret) {
					if strings.Contains(rec.Body.String(), form) || strings.Contains(access.Body.String(), form) || f.logged(form) {
						t.Errorf("%s is in an answer or the log", name)
					}
					for table, query := range map[string]string{
						"idempotency_record": `SELECT count(*) FROM idempotency_record WHERE position($1 IN convert_from(body, 'UTF8')) > 0`,
						"first_key_act":      `SELECT count(*) FROM first_key_act r WHERE position($1 IN r::text) > 0`,
						"act":                `SELECT count(*) FROM act r WHERE position($1 IN r::text) > 0`,
					} {
						if count(t, f.db, query, form) != 0 {
							t.Errorf("%s is in %s", name, table)
						}
					}
				}
			}
		})
	}
}

// A document with the os CA alone keys the cluster, names every other part, and still writes a set
// version of its own.
func TestFirstKeyNamesMissingParts(t *testing.T) {
	f := newFirstKeyEnv(t, true)
	ca := newTalosCA(t)
	n, _ := trustingNode(t, ca)
	rec := f.do(f.api, firstKeyCall(f.author, "k-fk-miss-0123456789", f.cluster, "machine-config", controlPlaneConfig(ca), n.Endpoint))
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if missing, _ := missingOf(jsonBody(t, rec.Body.Bytes())); !slices.Equal(missing, allSetParts) {
		t.Errorf("secretsMissing %q, want every part", missing)
	}
	version, stored := f.kv.latest(f.setPath())
	if caVersion, _ := f.kv.latest(f.path); version != 1 || caVersion != 1 || len(stored.set) != 0 {
		t.Errorf("set version %d with %d members, CA version %d", version, len(stored.set), caVersion)
	}
	access := f.do(f.api, call{method: "GET", path: prefix + "/clusters/" + f.cluster + "/talos-access", token: f.author})
	if missing, _ := missingOf(jsonBody(t, access.Body.Bytes())); !slices.Equal(missing, allSetParts) {
		t.Errorf("talos-access: secretsMissing %q, want every part", missing)
	}
}

// Before any first key, talos-access names no part: there is no act to name them.
func TestTalosAccessWithoutActNamesNoPart(t *testing.T) {
	f := newFirstKeyEnv(t, true)
	access := f.do(f.api, call{method: "GET", path: prefix + "/clusters/" + f.cluster + "/talos-access", token: f.author})
	if _, ok := missingOf(jsonBody(t, access.Body.Bytes())); access.Code != http.StatusOK || ok {
		t.Errorf("%d %s", access.Code, access.Body)
	}
}

// The set is written before the CA key, so that no stored key is without its set; a refused or
// unconfirmed set write stores no key, and a key write that fails after it says the set is stored.
func TestFirstKeySetWriteOrder(t *testing.T) {
	supply := func(t *testing.T, f *firstKeyEnv, key string) (int, map[string]any) {
		t.Helper()
		_, cfg, n, _ := madeCluster(t)
		rec := f.do(f.api, firstKeyCall(f.author, key, f.cluster, "machine-config", cfg, n.Endpoint))
		return rec.Code, jsonBody(t, rec.Body.Bytes())
	}
	t.Run("the set first", func(t *testing.T) {
		f := newFirstKeyEnv(t, true)
		var wrote []string
		f.kv.before = func(method, path string) {
			if method == http.MethodPost {
				wrote = append(wrote, path)
			}
		}
		if code, doc := supply(t, f, "k-fk-order-0123456789"); code != http.StatusOK {
			t.Fatalf("%d %v", code, doc)
		}
		if want := []string{f.setPath(), f.path}; !slices.Equal(wrote, want) {
			t.Errorf("wrote %q, want %q", wrote, want)
		}
	})
	t.Run("the set write refused", func(t *testing.T) {
		f := newFirstKeyEnv(t, true)
		raced := false
		f.kv.before = func(method, path string) {
			if method == http.MethodPost && path == f.setPath() && !raced {
				raced = true
				f.kv.put(path, "", "")
			}
		}
		code, doc := supply(t, f, "k-fk-setrace-0123456789")
		detail, _ := doc["detail"].(string)
		if code != http.StatusConflict || doc[keyMayBeStored] != nil || !strings.Contains(detail, "nothing was stored") {
			t.Errorf("%d %v", code, doc)
		}
		if caVersion, _ := f.kv.latest(f.path); caVersion != 0 || f.kv.writes != 0 {
			t.Errorf("a CA key was written: version %d", caVersion)
		}
		if acts, rows := firstKeyRows(t, f); acts != 0 || rows != 0 {
			t.Errorf("%d acts, %d rows", acts, rows)
		}
	})
	t.Run("the set write unconfirmed", func(t *testing.T) {
		f := newFirstKeyEnv(t, true)
		f.kv.lostReply = true
		code, doc := supply(t, f, "k-fk-setlost-0123456789")
		detail, _ := doc["detail"].(string)
		if code != http.StatusServiceUnavailable || doc[keyMayBeStored] != nil || !strings.Contains(detail, "secrets set may have been stored") ||
			strings.Contains(detail, "nothing was stored") {
			t.Errorf("%d %v", code, doc)
		}
		if f.kv.setWrites != 1 || f.kv.writes != 0 {
			t.Errorf("%d set writes, %d CA writes", f.kv.setWrites, f.kv.writes)
		}
	})
	t.Run("the key write refused after the set", func(t *testing.T) {
		f := newFirstKeyEnv(t, true)
		raced := false
		f.kv.before = func(method, path string) {
			if method == http.MethodPost && path == f.path && !raced {
				raced = true
				f.kv.put(path, "rival", "rival")
			}
		}
		code, doc := supply(t, f, "k-fk-carace-0123456789")
		detail, _ := doc["detail"].(string)
		if code != http.StatusConflict || !strings.Contains(detail, "secrets set") || strings.Contains(detail, "nothing was stored") {
			t.Errorf("%d %v", code, doc)
		}
		if f.kv.setWrites != 1 {
			t.Errorf("%d set writes", f.kv.setWrites)
		}
		if acts, rows := firstKeyRows(t, f); acts != 0 || rows != 0 {
			t.Errorf("%d acts, %d rows", acts, rows)
		}
	})
	// A supply that fails leaves the recorded act naming the pair it recorded.
	t.Run("the previous act keeps its pair", func(t *testing.T) {
		f := newFirstKeyEnv(t, true)
		if code, doc := supply(t, f, "k-fk-prev1-0123456789"); code != http.StatusOK {
			t.Fatalf("%d %v", code, doc)
		}
		f.kv.before = func(method, path string) {
			if method == http.MethodPost && path == f.path {
				f.kv.mu.Lock()
				f.kv.status[http.MethodPost] = http.StatusServiceUnavailable
				f.kv.mu.Unlock()
			}
		}
		code, doc := supply(t, f, "k-fk-prev2-0123456789")
		if code != http.StatusServiceUnavailable || doc[keyMayBeStored] != true {
			t.Errorf("%d %v", code, doc)
		}
		if v, _ := f.kv.latest(f.setPath()); v != 2 {
			t.Errorf("the set is at version %d", v)
		}
		if n := count(t, f.db, "SELECT count(*) FROM first_key_act WHERE cluster = $1 AND key_version = 1 AND secrets_version = 1", f.cluster); n != 1 {
			t.Errorf("%d rows name the first pair", n)
		}
		if acts, rows := firstKeyRows(t, f); acts != 1 || rows != 1 {
			t.Errorf("%d acts, %d rows", acts, rows)
		}
	})
}

// A discovery reads the same three kinds and stores nothing; a deletion names both paths it leaves
// in the provider.
func TestSecretsSetDiscoveryAndDeletion(t *testing.T) {
	f := newFirstKeyEnv(t, true)
	_, cfg, n, _ := madeCluster(t)
	n.SetMembers(t)
	f.do(f.api, discoveryCall(f.author, "machine-config", cfg, n.Endpoint))
	if f.kv.writes != 0 || f.kv.setWrites != 0 {
		t.Errorf("a discovery wrote %d keys and %d sets", f.kv.writes, f.kv.setWrites)
	}
	rec := f.deletion(f.human("h-recovery"), "k-delete-set-0123456789", f.cluster)
	if rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	deleted, _ := jsonBody(t, rec.Body.Bytes())["deletedCluster"].(map[string]any)
	left, _ := deleted["left"].([]any)
	for _, want := range []string{"secret/data/access/talos-ca/" + f.cluster, "secret/data/" + f.setPath()} {
		if !slices.Contains(left, any(want)) {
			t.Errorf("left %v lacks %s", left, want)
		}
	}
}
