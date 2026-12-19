package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// kcFile is the file the fake hands out; its key is a planted marker no output may hold.
var kcFile = "apiVersion: v1\nkind: Config\nusers:\n- name: bronzeward:act_KC\n  user:\n    client-key-data: " + b64(plantedKeyA) + "\n"

// newKubeconfig serves the kubeconfig route in front of tcFake's reads. answer is nil for the 201.
func newKubeconfig(t *testing.T, answer func(int, http.ResponseWriter, *http.Request)) (*tcFake, *[]string, string) {
	t.Helper()
	f := &tcFake{revision: 42}
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/clusters/"+tcCluster+"/kubeconfigs" {
			f.ServeHTTP(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		w.Header().Set("Bronzeward-Epoch", "ep_TC-1")
		w.Header().Set("Content-Type", "application/json")
		if answer != nil {
			answer(len(bodies), w, r)
			return
		}
		file, _ := json.Marshal(kcFile)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"act":"act_KC","cluster":%q,"context":"lab-a","server":"https://10.0.0.2:6443","epoch":"ep_TC-1","notAfter":"2026-12-20T03:00:00Z","serial":"0a1b","kubeconfig":%s}`,
			tcCluster, file)
	}))
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	f.out = filepath.Join(t.TempDir(), "kubeconfig")
	return f, &bodies, f.out
}

func kcArgs(out string, extra ...string) []string {
	return append([]string{"cluster", "kubeconfig", tcCluster, "--out", out}, extra...)
}

// TestKubeconfigSaved: the file is the answer's, mode 0600, and no output form prints it.
func TestKubeconfigSaved(t *testing.T) {
	for _, c := range []struct {
		name  string
		flags []string
		extra []string
		body  string
		shows []string
	}{
		{"table", nil, nil, `{}`, []string{"Saved the kubeconfig of cluster lab-a", "2026-12-20 03:00:00", "full Kubernetes administrator access", "Nothing revokes it", "https://10.0.0.2:6443", "bronzeward:act_KC", "0a1b"}},
		{"a lifetime", nil, []string{"--lifetime", "1h30m"}, `{"lifetimeSeconds":5400}`, []string{"Saved"}},
		{"json", []string{"-o", "json"}, nil, `{}`, []string{`"serial":"0a1b"`, `"server":"https://10.0.0.2:6443"`}},
		{"yaml", []string{"-o", "yaml"}, nil, `{}`, []string{"serial:"}},
		{"verbose", []string{"-v"}, nil, `{}`, []string{"Saved"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, bodies, out := newKubeconfig(t, nil)
			code, stdout, stderr := runCtl(t, append(append([]string(nil), c.flags...), kcArgs(out, c.extra...)...)...)
			if code != 0 {
				t.Fatalf("exit %d, stderr %q", code, stderr)
			}
			for _, w := range c.shows {
				if !strings.Contains(stdout, w) {
					t.Errorf("no %q in %q", w, stdout)
				}
			}
			if strings.Contains(stdout, `kubeconfig":`) || strings.Contains(stdout, "kubeconfig:") {
				t.Errorf("the answer's file member is printed")
			}
			noKey(t, stdout+stderr)
			got, err := os.ReadFile(out)
			if err != nil || string(got) != kcFile {
				t.Errorf("the saved file is not the answer's (%v)", err)
			}
			if st, err := os.Stat(out); err != nil || st.Mode().Perm() != 0o600 {
				t.Errorf("stat %v; want mode 0600", err)
			}
			if len(*bodies) != 1 || (*bodies)[0] != c.body {
				t.Errorf("sent %q, want one request with body %s", *bodies, c.body)
			}
			if f.early != 0 {
				t.Errorf("%d requests arrived before --out stood there with mode 0600", f.early)
			}
		})
	}
}

// TestKubeconfigRefusals: each refusal says in words what to do with the Kubernetes CA, and leaves no file.
func TestKubeconfigRefusals(t *testing.T) {
	for _, c := range []struct {
		name          string
		status        int
		code, members string
		says          string
	}{
		{"no Kubernetes CA held", 503, "talos-access-unavailable", `,"cause":"no-kubernetes-ca"`, "Supply a first key that holds the Kubernetes CA"},
		{"no key held", 503, "talos-access-unavailable", `,"cause":"absent"`, "Supply a first key for this cluster (cluster first-key)"},
		{"a lapsed CA", 503, "talos-access-unavailable", `,"cause":"authority-expired"`, "rotate the Kubernetes CA, then supply a first key"},
		{"past the CA's end", 422, "validation-failed", `,"rule":"handout-lifetime-outlasts-authority","maximumSeconds":5400`, "Kubernetes CA certificate ends first: the longest it can give now is 1h30m0s."},
		{"above the maximum", 422, "validation-failed", `,"rule":"handout-lifetime-above-maximum","maximumSeconds":86400`, "The longest lifetime this server hands out is 24h."},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, out := newKubeconfig(t, func(n int, w http.ResponseWriter, r *http.Request) { refuse(c.status, c.code, c.members)(n, w, r) })
			code, stdout, stderr := runCtl(t, kcArgs(out)...)
			if code != 1 || stdout != "" || !strings.Contains(stderr, c.says) || strings.Contains(stderr, "Talos CA") {
				t.Errorf("exit %d, stdout %q, stderr %q; want 1 and %q", code, stdout, stderr, c.says)
			}
			noFile(t, out)
		})
	}
}

// TestKubeconfigOlderServer: a server that lacks the route is sent nothing.
func TestKubeconfigOlderServer(t *testing.T) {
	f, bodies, out := newKubeconfig(t, nil)
	f.revision = 41
	code, _, stderr := runCtl(t, kcArgs(out)...)
	if code != 1 || !strings.Contains(stderr, "needs revision 42 or later") || len(*bodies) != 0 {
		t.Errorf("exit %d, %d requests, stderr %q", code, len(*bodies), stderr)
	}
	noFile(t, out)
}

// TestKubeconfigReplayed: a repeat of a committed request says the file was handed out and not received.
func TestKubeconfigReplayed(t *testing.T) {
	_, _, out := newKubeconfig(t, func(n int, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Idempotent-Replayed", "true")
		refuse(409, "conflict", "")(n, w, r)
	})
	code, stdout, stderr := runCtl(t, kcArgs(out)...)
	if code != 1 || stdout != "" || !strings.Contains(stderr, "you did not receive it") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	noFile(t, out)
}
