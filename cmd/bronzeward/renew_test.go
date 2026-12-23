package main

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/baotest"
)

// renewalLine reports whether the log holds identity's renewal line with status class.
func renewalLine(text, identity, class string) bool {
	return strings.Contains(text, "openbao token: identity="+identity+" status="+class+" ")
}

// serve renews each token file's token from the start, a token OpenBao refuses does not end it, and
// no line it writes holds a token (compilation.md §1.1.1).
func TestServeRenewsItsTokenFiles(t *testing.T) {
	_, dsn, _, _, _ := sweepFixtureDSN(t)
	b := baotest.New(t)
	dir := t.TempDir()
	var block string
	var secrets []string
	for identity, policies := range map[string][]string{
		"ingestion": {"bw-ingestion"}, // no grant
		"compiler":  {"bw-compiler", "bw-token-self"},
		"metadata":  {"bw-metadata", "bw-token-self"},
		"executor":  {"bw-executor", "bw-token-self"},
		"signer":    {"bw-signer", "bw-token-self"},
		"presence":  {"bw-presence", "bw-token-self"},
		"report":    {"bw-orphan-report", "bw-token-self"}, // left to `orphans`
	} {
		tok, accessor := b.TokenWith(map[string]any{"ttl": "5m"}, policies...)
		secrets = append(secrets, tok, accessor)
		if identity == "compiler" {
			b.Revoke(tok) // dead before the start
		}
		path := filepath.Join(dir, identity)
		writeFile(t, path, tok+"\n", 0o600)
		block += "  " + identity + "TokenFile: " + path + "\n"
	}
	logged := captureLog(t)
	out, stop, ended := startServe(t, podServeConfig(t, dsn, b.Addr, block))
	over := false
	defer func() {
		stop()
		if !over {
			<-ended
		}
	}()
	var addr string
	select {
	case addr = <-out.addr:
	case err := <-ended:
		over = true
		t.Fatalf("serve ended: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("serve reported no address")
	}
	want := map[string]string{"ingestion": "denied", "compiler": "denied", "metadata": "renewed", "executor": "renewed",
		"signer": "renewed", "presence": "renewed"}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		missing := ""
		for identity, class := range want {
			if !renewalLine(logged.String(), identity, class) {
				missing = identity + " " + class
			}
		}
		if missing == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no line for %s:\n%d bytes logged", missing, len(logged.String()))
		}
	}
	resp, err := http.Get("http://" + addr + "/livez")
	if err != nil {
		t.Fatalf("serve with refused tokens: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("/livez: status %d", resp.StatusCode)
	}
	if n := strings.Count(logged.String(), "status=denied"); n != 2 {
		t.Errorf("%d denied lines, want one for each of the two identities", n)
	}
	if strings.Contains(logged.String(), "identity=orphanReport") {
		t.Error("serve renewed the report token")
	}
	holds := func(text string) bool {
		for _, s := range secrets {
			if strings.Contains(text, s) {
				return true
			}
		}
		return false
	}
	// Positive control: the scan finds a planted token.
	if !holds(logged.String() + "planted " + secrets[0]) {
		t.Fatal("the scan misses a planted token")
	}
	if holds(logged.String()) || holds(out.String()) {
		t.Error("the log or the output holds a token or an accessor")
	}
}
