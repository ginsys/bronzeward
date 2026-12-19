package provider

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

// The secrets set against a real OpenBao (persistence-api.md §3.3, §3.4): the signer writes it
// check-and-set and reads its version, an empty set included, and no other identity reads or writes
// it. Each refusal is run beside the same request with the withheld grant added.
func TestLiveSecretsSetIdentity(t *testing.T) {
	b := live(t)
	signerGrants(b)
	ctx := t.Context()
	cl := id.New(id.Cluster)
	p, err := SecretsSetPath(cl)
	if err != nil {
		t.Fatal(err)
	}
	dataPath := "/v1/secret/data/" + p
	signer, err := NewSigner(b.Addr, "", tokenOf(b.Token("bw-signer")))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := signer.ReadSecretsSetVersion(ctx, cl); !errors.Is(err, ErrAbsent) {
		t.Fatalf("an unwritten path: %v, want ErrAbsent", err)
	}
	v1, err := signer.WriteSecretsSet(ctx, cl, NewSecretsSet(nil), 0)
	if err != nil || v1.Version != 1 || v1.Path != p || v1.CreatedTime.IsZero() {
		t.Fatalf("the create of an empty set: %+v, %v", v1, err)
	}
	full := NewSecretsSet(map[string]string{SetClusterID: "synthetic-id", SetTrustdToken: "synthetic-token"})
	if _, err := signer.WriteSecretsSet(ctx, cl, full, 0); !errors.Is(err, ErrExists) {
		t.Fatalf("a create over version 1: %v, want ErrExists", err)
	}
	if v2, err := signer.WriteSecretsSet(ctx, cl, full, 1); err != nil || v2.Version != 2 {
		t.Fatalf("the replacement at cas 1: %+v, %v", v2, err)
	}
	if v, err := signer.ReadSecretsSetVersion(ctx, cl); err != nil || v != 2 {
		t.Fatalf("the version after two writes: %d, %v", v, err)
	}
	r, err := raw(t, b, b.Admin(), http.MethodGet, dataPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Data struct {
			Data map[string]string `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(r.body, &stored); err != nil {
		t.Fatal(err)
	}
	if got := stored.Data.Data; len(got) != 2 || got[SetClusterID] != "synthetic-id" || got[SetTrustdToken] != "synthetic-token" {
		t.Fatalf("the stored set holds %d members", len(got))
	}

	for _, who := range []string{"bw-ingestion", "bw-compiler", "bw-executor", "bw-metadata", "bw-orphan-report", "bw-presence"} {
		deniedWithout(t, b, who+" reading the secrets set", []string{who}, "secrets-set-read", func(tok string) error {
			_, err := raw(t, b, tok, http.MethodGet, dataPath, nil)
			return err
		})
		_, err := raw(t, b, b.Token(who), http.MethodPost, dataPath, map[string]any{"data": map[string]string{SetClusterID: "x"}})
		mustDeny(t, who+" writing the secrets set", err)
	}
	deniedWithout(t, b, "the signer deleting a secrets set", []string{"bw-signer"}, "secrets-set-delete", func(tok string) error {
		_, err := raw(t, b, tok, http.MethodDelete, dataPath, nil)
		return err
	})
}
