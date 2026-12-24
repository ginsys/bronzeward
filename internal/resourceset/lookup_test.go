//go:build resourceset

// What the release takes a registry's answer for (ginsys/bronzeward#1611): the digest the tag
// holds, "absent", or a refusal. curl is replaced, so no request leaves the test.
package resourceset_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// stubCurl answers the token request with a token and the manifest request with STUB_STATUS,
// STUB_HEADERS and STUB_BODY, and records every URL it is asked for.
const stubCurl = `#!/bin/sh
out= headers= url=
while [ $# -gt 0 ]; do
	case $1 in
	-o) out=$2; shift ;;
	-D) headers=$2; shift ;;
	https://*) url=$1 ;;
	esac
	shift
done
echo "$url" >>"$STUB_LOG"
case $url in
*/token\?*)
	cat >/dev/null
	printf '{"token":"t"}' >"$out"
	printf 200
	;;
*)
	printf '%s' "$STUB_HEADERS" >"$headers"
	printf '%s' "$STUB_BODY" >"$out"
	printf '%s' "$STUB_STATUS"
	;;
esac
`

func TestArtifactLookup(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(stubCurl), 0o700); err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + strings.Repeat("a", 64)
	ref := "ghcr.io/ginsys/bronzeward/deploy:v0.1.0-alpha.1"
	refusal := func(codes ...string) string {
		return `{"errors":[{"code":"` + strings.Join(codes, `"},{"code":"`) + `"}]}`
	}
	for name, c := range map[string]struct {
		ref, status, headers, body string
		want                       string // the output of a lookup that succeeds, "" for a refusal
	}{
		"a tag that exists":           {ref, "200", "docker-content-digest: " + digest + "\r\n", "", digest},
		"a header in capitals":        {ref, "200", "DOCKER-CONTENT-DIGEST: " + digest + "\r\n", "", digest},
		"no digest":                   {ref, "200", "", "", ""},
		"no such tag":                 {ref, "404", "", refusal("MANIFEST_UNKNOWN"), "absent"},
		"no such repository":          {ref, "404", "", refusal("NAME_UNKNOWN"), "absent"},
		"absent and denied":           {ref, "404", "", refusal("MANIFEST_UNKNOWN", "DENIED"), ""},
		"a 404 without a code":        {ref, "404", "", "Not Found", ""},
		"denied":                      {ref, "403", "", refusal("DENIED"), ""},
		"too many requests":           {ref, "429", "", refusal("TOOMANYREQUESTS"), ""},
		"a registry that is not ghcr": {"example.com/x/y:v1", "404", "", refusal("MANIFEST_UNKNOWN"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "urls")
			cmd := exec.Command("bash", repo("scripts", "release", "artifact.sh"), "lookup", c.ref)
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"GITHUB_ACTOR=actor", "GH_TOKEN=token", "STUB_LOG="+log, "STUB_STATUS="+c.status,
				"STUB_HEADERS="+c.headers, "STUB_BODY="+c.body)
			out, err := cmd.Output()
			switch {
			case c.want == "" && err == nil:
				t.Errorf("want a refusal, got %q", out)
			case c.want != "" && (err != nil || strings.TrimSpace(string(out)) != c.want):
				t.Errorf("want %s, got %q %v", c.want, out, err)
			}
			asked, _ := os.ReadFile(log)
			if !strings.HasPrefix(c.ref, "ghcr.io/") && len(asked) != 0 {
				t.Errorf("a request left for %s", asked)
			}
		})
	}
}
