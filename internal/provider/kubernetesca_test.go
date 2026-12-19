package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// A set as the signer stored it, every member a marker.
func markedSet() map[string]any {
	return map[string]any{
		SetClusterID: "ID-MARKER", SetTrustdToken: "TOKEN-MARKER", SetEtcdKey: "ETCD-MARKER",
		SetK8sCrt: caText, SetK8sKey: keyText, SetK8sServiceAccountKey: "SA-MARKER",
	}
}

// The read asks for the version the act names and answers the Kubernetes CA pair of it.
func TestReadKubernetesCA(t *testing.T) {
	cl := id.New(id.Cluster)
	created := "2026-12-19T01:02:03.123456789Z"
	s, rec := signerStandIn(t, func(w http.ResponseWriter, _ *http.Request) {
		respond(t, w, 200, kvRead(markedSet(), kvMetadata(2, created)))
	})
	k, err := s.ReadKubernetesCA(t.Context(), cl, 2)
	if err != nil {
		t.Fatal(err)
	}
	got := rec.last()
	if got.method != http.MethodGet || got.path != "/v1/secret/data/access/talos-secrets/"+cl+"?version=2" {
		t.Fatalf("request %s %s", got.method, got.path)
	}
	want, _ := time.Parse(time.RFC3339Nano, created)
	if v := k.Version(); v.Path != "access/talos-secrets/"+cl || v.Version != 2 || !v.CreatedTime.Equal(want) {
		t.Fatalf("version %+v", v)
	}
	if string(k.Crt()) != caText || string(k.Key()) != keyText {
		t.Fatal("the pair read is not the pair served")
	}
	if _, err := s.ReadKubernetesCA(t.Context(), cl, 0); err == nil {
		t.Error("a read of the latest version was made")
	}
}

// Nothing is answered from a set the signer did not write as one: an unknown member, a member that is
// no non-empty string, half a pair, or another version than the one asked.
func TestReadKubernetesCARefusals(t *testing.T) {
	cl := id.New(id.Cluster)
	with := func(change func(map[string]any)) map[string]any {
		m := markedSet()
		change(m)
		return m
	}
	for name, c := range map[string]struct {
		data    map[string]any
		version int
	}{
		"an unknown member":     {with(func(m map[string]any) { m["other"] = "x" }), 2},
		"a member of no string": {with(func(m map[string]any) { m[SetClusterID] = 7 }), 2},
		"an empty member":       {with(func(m map[string]any) { m[SetEtcdKey] = "" }), 2},
		"no certificate":        {with(func(m map[string]any) { delete(m, SetK8sCrt) }), 2},
		"no key":                {with(func(m map[string]any) { delete(m, SetK8sKey) }), 2},
		"another version":       {markedSet(), 3},
	} {
		s, _ := signerStandIn(t, func(w http.ResponseWriter, _ *http.Request) {
			respond(t, w, 200, kvRead(c.data, kvMetadata(c.version, "2026-12-19T01:02:03Z")))
		})
		k, err := s.ReadKubernetesCA(t.Context(), cl, 2)
		if !errors.Is(err, ErrProtocol) || len(k.Key()) != 0 {
			t.Errorf("%s: %v, want ErrProtocol and no pair", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "MARKER") {
			t.Errorf("%s: the error prints a member: %v", name, err)
		}
	}
	s, _ := signerStandIn(t, func(w http.ResponseWriter, _ *http.Request) {
		respond(t, w, 404, map[string]any{"errors": []string{}})
	})
	if _, err := s.ReadKubernetesCA(t.Context(), cl, 2); !errors.Is(err, ErrAbsent) {
		t.Errorf("a gone version: %v, want ErrAbsent", err)
	}
}

func TestKubernetesCADoesNotRender(t *testing.T) {
	k := NewKubernetesCA([]byte(caText), []byte(keyText))
	holder := struct{ K KubernetesCA }{k}
	for _, v := range []any{k, &k, holder, &holder, []KubernetesCA{k}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
			if out := fmt.Sprintf(verb, v); strings.Contains(out, "MARKER") {
				t.Errorf("%s of %T prints the key: %q", verb, v, out)
			}
		}
	}
	if _, err := json.Marshal(holder); err == nil {
		t.Error("json.Marshal of a struct holding a KubernetesCA succeeded")
	}
}
