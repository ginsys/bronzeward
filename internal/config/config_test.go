package config

import (
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// authBlock is the smallest valid auth block. Every input below carries it, so that each
// refusal case fails for its own reason and not because auth is missing.
const authBlock = "auth:\n  oidc:\n    issuer: https://idp.example.test/realms/ops\n    audience: bronzeward\n"

func TestLoad(t *testing.T) {
	c, err := Load(strings.NewReader("listen: 127.0.0.1:8443\ndatabase:\n  dsn: postgres://bw@localhost/bw\n" + execBlock + authBlock))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:8443" || c.Database.DSN != "postgres://bw@localhost/bw" {
		t.Fatalf("got %+v", c)
	}
	if c.Auth.OIDC.GroupsClaim != "groups" || c.Auth.OIDC.MaxTokenLifetime != 15*time.Minute {
		t.Fatalf("defaults not applied: %+v", c.Auth.OIDC)
	}
}

// Each input is valid but for its one defect, and the refusal must name that defect: an input
// that fails for another reason would pass with the check under test removed.
func TestLoadRefuses(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"unknown field": {"listen: :1\ndatabase: {dsn: x}\nlisten_addr: :2\n" + execBlock + authBlock, "field listen_addr not found"},
		"no listen":     {"database: {dsn: x}\n" + execBlock + authBlock, "listen is required"},
		"no dsn":        {"listen: :1\n" + execBlock + authBlock, "database.dsn is required"},
		"empty":         {"", "EOF"},
		"two documents": {"listen: :1\ndatabase: {dsn: x}\n" + execBlock + authBlock + "---\nlisten: :2\n", "more than one YAML document"},
	} {
		if _, err := Load(strings.NewReader(c.in)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v; want an error naming %q", name, err, c.want)
		}
	}
}

// execBlock is the smallest valid execution block (execution-recovery.md §5.2).
const execBlock = "execution: {maxTransportDeadline: 5m}\n"

const base = "listen: :1\ndatabase: {dsn: x}\n" + execBlock

func TestLoadAuth(t *testing.T) {
	c, err := Load(strings.NewReader(base + `auth:
  oidc:
    issuer: https://idp.example.test/realms/ops
    audience: bronzeward
    groupsClaim: roles
    maxTokenLifetime: 10m
  roles:
    viewer: [{group: bw-viewers, installation: true}]
    admin: [{group: bw-recovery, installation: true}]
  deniedSubjects:
    - {iss: https://idp.example.test/realms/ops, sub: alice}
    - {identity: idn_fgqvcvz3ck7h7234ljgdbzsj6m, name: ci}
`))
	if err != nil {
		t.Fatal(err)
	}
	a := c.Auth
	if a.OIDC.Issuer != "https://idp.example.test/realms/ops" || a.OIDC.Audience != "bronzeward" ||
		a.OIDC.GroupsClaim != "roles" || a.OIDC.MaxTokenLifetime != 10*time.Minute {
		t.Fatalf("oidc: %+v", a.OIDC)
	}
	if !reflect.DeepEqual(a.Roles.Viewer, []RoleEntry{{Group: "bw-viewers", Installation: true}}) ||
		!reflect.DeepEqual(a.Roles.Admin, []RoleEntry{{Group: "bw-recovery", Installation: true}}) || a.Roles.Author != nil {
		t.Fatalf("roles: %+v", a.Roles)
	}
	want := []DeniedSubject{{Iss: "https://idp.example.test/realms/ops", Sub: "alice"}, {Identity: "idn_fgqvcvz3ck7h7234ljgdbzsj6m", Name: "ci"}}
	if !slices.Equal(a.DeniedSubjects, want) {
		t.Fatalf("deniedSubjects: %+v", a.DeniedSubjects)
	}
}

// Plain http reaches only this host: the fixture issuer. Anything else would let an on-path
// attacker serve the discovery document and signing key.
func TestLoadAcceptsLoopbackHTTPIssuer(t *testing.T) {
	for _, iss := range []string{"http://127.0.0.1:5556", "http://[::1]:5556", "http://localhost:5556"} {
		if _, err := Load(strings.NewReader(base + "auth:\n  oidc:\n    issuer: " + iss + "\n    audience: bronzeward\n")); err != nil {
			t.Errorf("%s: %v", iss, err)
		}
	}
}

// persistence-api.md §10.3.4, choice §17.62: the two names the ladder replaces are not read under
// another name, and the refusal names the replacement. The control is that the replacements load.
func TestLoadRefusesOldRoleNames(t *testing.T) {
	load := func(role string) error {
		_, err := Load(strings.NewReader(base + "auth:\n  oidc:\n    issuer: https://idp.example.test\n    audience: bronzeward\n  roles:\n    " + role +
			": [{group: x, installation: true}]\n"))
		return err
	}
	for old, replacement := range map[string]string{"approver": "warden", "recovery-admin": "admin"} {
		if err := load(old); err == nil || !strings.Contains(err.Error(), "auth.roles."+old) || !strings.Contains(err.Error(), "auth.roles."+replacement) {
			t.Errorf("%s: %v; want a refusal naming auth.roles.%s", old, err, replacement)
		}
		if err := load(replacement); err != nil {
			t.Errorf("%s: %v; want loaded", replacement, err)
		}
	}
}

func TestLoadRefusesAuth(t *testing.T) {
	oidc := func(extra string) string {
		return base + "auth:\n  oidc:\n    issuer: https://idp.example.test\n    audience: bronzeward\n" + extra
	}
	for name, in := range map[string]string{
		"no auth":            base,
		"no issuer":          base + "auth:\n  oidc:\n    audience: bronzeward\n",
		"relative issuer":    base + "auth:\n  oidc:\n    issuer: idp.example.test\n    audience: bronzeward\n",
		"issuer with query":  base + "auth:\n  oidc:\n    issuer: https://idp.example.test/?x=1\n    audience: bronzeward\n",
		"plain http issuer":  base + "auth:\n  oidc:\n    issuer: http://idp.example.test\n    audience: bronzeward\n",
		"http, loopback-ish": base + "auth:\n  oidc:\n    issuer: http://127.0.0.1.example.test\n    audience: bronzeward\n",
		"no audience":        base + "auth:\n  oidc:\n    issuer: https://idp.example.test\n",
		"unknown oidc field": oidc("    clientSecret: x\n"),
		"integer lifetime":   oidc("    maxTokenLifetime: 900\n"),
		"negative lifetime":  oidc("    maxTokenLifetime: -5m\n"),
		"unknown role":       oidc("  roles:\n    root: [x]\n"),
		"both forms":         oidc("  deniedSubjects:\n    - {iss: https://idp.example.test, sub: a, identity: idn_fgqvcvz3ck7h7234ljgdbzsj6m, name: ci}\n"),
		"human with a name":  oidc("  deniedSubjects:\n    - {iss: https://idp.example.test, sub: a, name: ci}\n"),
		"iss without sub":    oidc("  deniedSubjects:\n    - {iss: https://idp.example.test}\n"),
		"empty entry":        oidc("  deniedSubjects:\n    - {}\n"),
		"not an idn":         oidc("  deniedSubjects:\n    - {identity: tok_fgqvcvz3ck7h7234ljgdbzsj6m, name: ci}\n"),
		// §10.4 (#391): a service identity is listed by both, so a restore that frees its name
		// cannot let a new identity take it.
		"identity without a name":  oidc("  deniedSubjects:\n    - {identity: idn_fgqvcvz3ck7h7234ljgdbzsj6m}\n"),
		"name without an identity": oidc("  deniedSubjects:\n    - {name: ci}\n"),
	} {
		if _, err := Load(strings.NewReader(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// plainHTTPHosts is the admin's list of hosts reached over plain http on a network the deployment
// protects (persistence-api.md §10.1): exactly those, by name, and nothing a listed name merely
// begins or ends with.
func TestPlainHTTPHosts(t *testing.T) {
	c, err := Load(strings.NewReader(base + "auth:\n  oidc:\n    issuer: http://dex.auth.svc:5556\n    plainHTTPHosts: [dex.auth.svc]\n    audience: bronzeward\n"))
	if err != nil {
		t.Fatal(err)
	}
	for raw, want := range map[string]bool{
		"http://dex.auth.svc:5556/keys":   true,
		"http://DEX.auth.svc/keys":        true,
		"https://anything.example/keys":   true,
		"http://127.0.0.1:9/keys":         true,
		"http://dex.auth.svc.evil/keys":   false,
		"http://x.dex.auth.svc/keys":      false,
		"http://other.auth.svc:5556/keys": false,
		"ftp://dex.auth.svc/keys":         false,
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Auth.OIDC.Transport(u); got != want {
			t.Errorf("%s: %v, want %v", raw, got, want)
		}
	}
}

func TestPlainHTTPHostsRefusals(t *testing.T) {
	for name, hosts := range map[string]string{
		"empty entry":                  `[""]`,
		"with scheme":                  `["http://dex"]`,
		"with port":                    `["dex:5556"]`,
		"with path":                    `["dex/x"]`,
		"with space":                   `["dex auth"]`,
		"empty label":                  `["dex..svc"]`,
		"label starting with a hyphen": `["dex.-svc"]`,
		"label ending with a hyphen":   `["dex-.svc"]`,
		"label over 63 characters":     `["` + strings.Repeat("a", 64) + `.svc"]`,
		"name over 253 characters":     `["` + longName(254) + `"]`,
	} {
		in := base + "auth:\n  oidc:\n    issuer: http://127.0.0.1:5556\n    plainHTTPHosts: " + hosts + "\n    audience: bronzeward\n"
		if _, err := Load(strings.NewReader(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A name of exactly 253 characters is a DNS name (control for the length refusal).
	in := base + "auth:\n  oidc:\n    issuer: http://127.0.0.1:5556\n    plainHTTPHosts: [" + longName(253) + "]\n    audience: bronzeward\n"
	if _, err := Load(strings.NewReader(in)); err != nil {
		t.Errorf("a 253-character name: %v", err)
	}
	// Unlisted, the PR 3 refusal stands.
	in = base + "auth:\n  oidc:\n    issuer: http://dex.auth.svc:5556\n    plainHTTPHosts: [other.auth.svc]\n    audience: bronzeward\n"
	if _, err := Load(strings.NewReader(in)); err == nil {
		t.Fatal("an unlisted plain-http issuer was accepted")
	}
}

// longName is a host name of n characters made of valid labels of at most 63 characters.
func longName(n int) string {
	var labels []string
	for n > 0 {
		l := min(63, n)
		if n-l == 1 { // a remainder of one character leaves no room for its dot
			l--
		}
		labels = append(labels, strings.Repeat("a", l))
		n -= l + 1
	}
	return strings.Join(labels, ".")
}

// execution-recovery.md §5.2: the settle floor defaults to, and may not go under, 30s; the
// maximum transport deadline has no default. The drift interval (choice §10.36) defaults to 5m
// and may not go under 1s.
func TestExecution(t *testing.T) {
	c, err := Load(strings.NewReader(base + authBlock))
	if err != nil {
		t.Fatal(err)
	}
	if c.Execution.SettleFloor != 30*time.Second || c.Execution.MaxTransportDeadline != 5*time.Minute ||
		c.Execution.DriftInterval != 5*time.Minute {
		t.Fatalf("%+v", c.Execution)
	}
	noExec := strings.Replace(base, execBlock, "", 1)
	for name, in := range map[string]string{
		"drift interval under 1s": noExec + "execution: {maxTransportDeadline: 5m, driftInterval: 500ms}\n" + authBlock,
		"settle floor under 30s":  noExec + "execution: {settleFloor: 29s, maxTransportDeadline: 5m}\n" + authBlock,
		"deadline negative":       noExec + "execution: {maxTransportDeadline: -1s}\n" + authBlock,
		"deadline missing":        noExec + "execution: {settleFloor: 30s}\n" + authBlock,
		"no execution block":      noExec + authBlock,
	} {
		if _, err := Load(strings.NewReader(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A maximum a plan's whole-second deadline cannot reach is refused under its own name, not
	// under the default derived from it.
	for name, set := range map[string]string{
		"under a second":           "maxTransportDeadline: 500ms",
		"fraction, default":        "maxTransportDeadline: 30500ms",
		"fraction, explicit value": "maxTransportDeadline: 30500ms, planDefaults: {transportDeadline: 30s}",
	} {
		_, err := Load(strings.NewReader(noExec + "execution: {" + set + "}\n" + authBlock))
		if err == nil || !strings.Contains(err.Error(), "execution.maxTransportDeadline") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A plan's durations and attempt limit default from execution.planDefaults (persistence-api.md
// choice §17.37). The transport deadline's default never exceeds the maximum transport deadline,
// which plan creation enforces (execution-recovery.md §7.3 step 1).
func TestPlanDefaults(t *testing.T) {
	c, err := Load(strings.NewReader(base + authBlock))
	if err != nil {
		t.Fatal(err)
	}
	want := PlanDefaults{Expiry: 24 * time.Hour, MaxObservationAge: 5 * time.Minute, CheckValidity: 5 * time.Minute,
		TransportDeadline: time.Minute, VerificationDeadline: 10 * time.Minute, MaxAttempts: 3}
	if c.Execution.PlanDefaults != want {
		t.Fatalf("defaults: %+v", c.Execution.PlanDefaults)
	}
	noExec := strings.Replace(base, execBlock, "", 1)
	c, err = Load(strings.NewReader(noExec + "execution: {maxTransportDeadline: 20s}\n" + authBlock))
	if err != nil {
		t.Fatal(err)
	}
	if c.Execution.PlanDefaults.TransportDeadline != 20*time.Second {
		t.Fatalf("transport default above the maximum: %s", c.Execution.PlanDefaults.TransportDeadline)
	}
	c, err = Load(strings.NewReader(noExec + `execution:
  maxTransportDeadline: 5m
  planDefaults: {expiry: 2h, maxObservationAge: 1m, checkValidity: 2m, transportDeadline: 30s, verificationDeadline: 30s, maxAttempts: 1}
` + authBlock))
	if err != nil {
		t.Fatal(err)
	}
	want = PlanDefaults{Expiry: 2 * time.Hour, MaxObservationAge: time.Minute, CheckValidity: 2 * time.Minute,
		TransportDeadline: 30 * time.Second, VerificationDeadline: 30 * time.Second, MaxAttempts: 1}
	if c.Execution.PlanDefaults != want {
		t.Fatalf("set: %+v", c.Execution.PlanDefaults)
	}
	for name, cs := range map[string]struct{ set, want string }{
		"transport above maximum":      {"transportDeadline: 6m", "planDefaults.transportDeadline"},
		"transport above verification": {"transportDeadline: 2m, verificationDeadline: 1m", "planDefaults.transportDeadline"},
		"fraction of a second":         {"expiry: 1500ms", "planDefaults.expiry"},
		"negative":                     {"maxObservationAge: -1s", "planDefaults.maxObservationAge"},
		"above a week":                 {"checkValidity: 169h", "planDefaults.checkValidity"},
		"verification fraction":        {"verificationDeadline: 90500ms", "planDefaults.verificationDeadline"},
		"attempts above ten":           {"maxAttempts: 11", "planDefaults.maxAttempts"},
		"attempts negative":            {"maxAttempts: -1", "planDefaults.maxAttempts"},
	} {
		in := noExec + "execution:\n  maxTransportDeadline: 5m\n  planDefaults: {" + cs.set + "}\n" + authBlock
		if _, err := Load(strings.NewReader(in)); err == nil || !strings.Contains(err.Error(), cs.want) {
			t.Errorf("%s: %v; want an error naming %q", name, err, cs.want)
		}
	}
}

// providerBlock is the smallest valid provider block; each refusal below changes one thing.
const providerBlock = `provider:
  address: https://bao.example.test:8200
  keys: {baseline: bw-baseline, staging: bw-staging, digest: bw-digest, artifact: bw-artifact}
  ingestionTokenFile: /etc/bronzeward/openbao-ingestion.token
  compilerTokenFile: /etc/bronzeward/openbao-compiler.token
  metadataTokenFile: /etc/bronzeward/openbao-metadata.token
  executorTokenFile: /etc/bronzeward/openbao-executor.token
`

func TestProviderBlock(t *testing.T) {
	c, err := Load(strings.NewReader(base + authBlock))
	if err != nil {
		t.Fatal(err)
	}
	if c.Provider != nil {
		t.Fatalf("an absent block is not nil: %+v", c.Provider)
	}
	c, err = Load(strings.NewReader(base + authBlock + providerBlock + ingestionBlock))
	if err != nil {
		t.Fatal(err)
	}
	p := c.Provider
	if p == nil || p.Address != "https://bao.example.test:8200" || p.Keys.Baseline != "bw-baseline" ||
		p.Keys.Staging != "bw-staging" || p.Keys.Digest != "bw-digest" || p.Keys.Artifact != "bw-artifact" ||
		p.IngestionTokenFile != "/etc/bronzeward/openbao-ingestion.token" ||
		p.CompilerTokenFile != "/etc/bronzeward/openbao-compiler.token" || p.MetadataTokenFile != "/etc/bronzeward/openbao-metadata.token" ||
		p.ExecutorTokenFile != "/etc/bronzeward/openbao-executor.token" {
		t.Fatalf("%+v", p)
	}
	if p.ReportTokenFile != "" {
		t.Fatalf("an absent reportTokenFile reads %q", p.ReportTokenFile)
	}
	c, err = Load(strings.NewReader(base + authBlock + providerBlock + "  reportTokenFile: /etc/bronzeward/openbao-report.token\n" + ingestionBlock))
	if err != nil {
		t.Fatal(err)
	}
	if c.Provider.ReportTokenFile != "/etc/bronzeward/openbao-report.token" {
		t.Fatalf("reportTokenFile %q", c.Provider.ReportTokenFile)
	}
	if p.SignerTokenFile != "" {
		t.Fatalf("an absent signerTokenFile reads %q", p.SignerTokenFile)
	}
	c, err = Load(strings.NewReader(base + authBlock + providerBlock + "  signerTokenFile: /etc/bronzeward/openbao-signer.token\n" + ingestionBlock))
	if err != nil {
		t.Fatal(err)
	}
	if c.Provider.SignerTokenFile != "/etc/bronzeward/openbao-signer.token" {
		t.Fatalf("signerTokenFile %q", c.Provider.SignerTokenFile)
	}
	if p.PresenceTokenFile != "" {
		t.Fatalf("an absent presenceTokenFile reads %q", p.PresenceTokenFile)
	}
	c, err = Load(strings.NewReader(base + authBlock + providerBlock + "  presenceTokenFile: /etc/bronzeward/openbao-presence.token\n" + ingestionBlock))
	if err != nil {
		t.Fatal(err)
	}
	if c.Provider.PresenceTokenFile != "/etc/bronzeward/openbao-presence.token" {
		t.Fatalf("presenceTokenFile %q", c.Provider.PresenceTokenFile)
	}
	for name, in := range map[string]string{
		"loopback http":  strings.Replace(providerBlock, "https://bao.example.test:8200", "http://127.0.0.1:58200", 1),
		"listed http":    strings.Replace(providerBlock, "https://bao.example.test:8200", "http://openbao:8200", 1) + "  plainHTTPHosts: [openbao]\n",
		"trailing slash": strings.Replace(providerBlock, "8200", "8200/", 1),
	} {
		if _, err := Load(strings.NewReader(base + authBlock + in + ingestionBlock)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, c := range map[string]struct{ block, want string }{
		"no address":                  {strings.Replace(providerBlock, "  address: https://bao.example.test:8200\n", "", 1), "provider.address is required"},
		"unlisted http":               {strings.Replace(providerBlock, "https://bao.example.test:8200", "http://openbao:8200", 1), "neither loopback nor in provider.plainHTTPHosts"},
		"other host listed":           {strings.Replace(providerBlock, "https://bao.example.test:8200", "http://openbao:8200", 1) + "  plainHTTPHosts: [issuer]\n", "neither loopback nor in provider.plainHTTPHosts"},
		"bad listed host":             {providerBlock + "  plainHTTPHosts: [\"open bao\"]\n", "not a bare host name"},
		"no scheme":                   {strings.Replace(providerBlock, "https://", "", 1), "provider.address"},
		"path":                        {strings.Replace(providerBlock, ":8200", ":8200/v1", 1), "provider.address"},
		"query":                       {strings.Replace(providerBlock, ":8200", ":8200?x=1", 1), "provider.address"},
		"userinfo":                    {strings.Replace(providerBlock, "https://", "https://root:hunter2@", 1), "userinfo"},
		"no baseline key":             {strings.Replace(providerBlock, "baseline: bw-baseline, ", "", 1), "provider.keys.baseline is required"},
		"no staging key":              {strings.Replace(providerBlock, "staging: bw-staging, ", "", 1), "provider.keys.staging is required"},
		"no digest key":               {strings.Replace(providerBlock, ", digest: bw-digest", "", 1), "provider.keys.digest is required"},
		"key with slash":              {strings.Replace(providerBlock, "bw-digest", "a/b", 1), "provider.keys.digest"},
		"key dot-dot":                 {strings.Replace(providerBlock, "bw-digest", `".."`, 1), "provider.keys.digest"},
		"key with percent":            {strings.Replace(providerBlock, "bw-digest", `"a%2F"`, 1), "provider.keys.digest"},
		"key too long":                {strings.Replace(providerBlock, "bw-digest", strings.Repeat("k", 228), 1), "provider.keys.digest"},
		"shared key":                  {strings.Replace(providerBlock, "bw-digest", "bw-staging", 1), "distinct"},
		"no token file":               {strings.Replace(providerBlock, "  ingestionTokenFile: /etc/bronzeward/openbao-ingestion.token\n", "", 1), "provider.ingestionTokenFile is required"},
		"shared token file":           {providerBlock + "  reportTokenFile: /etc/bronzeward/openbao-ingestion.token\n", "provider.ingestionTokenFile and provider.reportTokenFile name the same file"},
		"unknown field":               {providerBlock + "  token: x\n", "field token not found"},
		"unknown key":                 {strings.Replace(providerBlock, "digest: bw-digest", "digest: bw-digest, other: bw-other", 1), "field other not found"},
		"no artifact key":             {strings.Replace(providerBlock, ", artifact: bw-artifact", "", 1), "provider.keys.artifact is required"},
		"artifact shared":             {strings.Replace(providerBlock, "artifact: bw-artifact", "artifact: bw-baseline", 1), "provider.keys.baseline and provider.keys.artifact name the same key"},
		"artifact slash":              {strings.Replace(providerBlock, "bw-artifact", "a/b", 1), "provider.keys.artifact"},
		"no compiler token":           {strings.Replace(providerBlock, "  compilerTokenFile: /etc/bronzeward/openbao-compiler.token\n", "", 1), "provider.compilerTokenFile is required"},
		"no metadata token":           {strings.Replace(providerBlock, "  metadataTokenFile: /etc/bronzeward/openbao-metadata.token\n", "", 1), "provider.metadataTokenFile is required"},
		"compiler shares ingestion's": {strings.Replace(providerBlock, "openbao-compiler.token", "openbao-ingestion.token", 1), "provider.ingestionTokenFile and provider.compilerTokenFile name the same file"},
		"metadata shares compiler's":  {strings.Replace(providerBlock, "openbao-metadata.token", "openbao-compiler.token", 1), "provider.compilerTokenFile and provider.metadataTokenFile name the same file"},
		"report shares metadata's":    {providerBlock + "  reportTokenFile: /etc/bronzeward/openbao-metadata.token\n", "provider.metadataTokenFile and provider.reportTokenFile name the same file"},
		"no executor token":           {strings.Replace(providerBlock, "  executorTokenFile: /etc/bronzeward/openbao-executor.token\n", "", 1), "provider.executorTokenFile is required"},
		"executor shares metadata's":  {strings.Replace(providerBlock, "openbao-executor.token", "openbao-metadata.token", 1), "provider.metadataTokenFile and provider.executorTokenFile name the same file"},
		"report shares executor's":    {providerBlock + "  reportTokenFile: /etc/bronzeward/openbao-executor.token\n", "provider.executorTokenFile and provider.reportTokenFile name the same file"},
		"executor relative":           {strings.Replace(providerBlock, "/etc/bronzeward/openbao-executor.token", "openbao-executor.token", 1), "provider.executorTokenFile must be an absolute path in clean form"},
		"signer shares ingestion's":   {providerBlock + "  signerTokenFile: /etc/bronzeward/openbao-ingestion.token\n", "provider.ingestionTokenFile and provider.signerTokenFile name the same file"},
		"signer shares compiler's":    {providerBlock + "  signerTokenFile: /etc/bronzeward/openbao-compiler.token\n", "provider.compilerTokenFile and provider.signerTokenFile name the same file"},
		"signer shares metadata's":    {providerBlock + "  signerTokenFile: /etc/bronzeward/openbao-metadata.token\n", "provider.metadataTokenFile and provider.signerTokenFile name the same file"},
		"signer shares executor's":    {providerBlock + "  signerTokenFile: /etc/bronzeward/openbao-executor.token\n", "provider.executorTokenFile and provider.signerTokenFile name the same file"},
		"signer shares report's":      {providerBlock + "  reportTokenFile: /etc/bronzeward/openbao-report.token\n  signerTokenFile: /etc/bronzeward/openbao-report.token\n", "provider.reportTokenFile and provider.signerTokenFile name the same file"},
		"signer relative":             {providerBlock + "  signerTokenFile: openbao-signer.token\n", "provider.signerTokenFile must be an absolute path in clean form"},
		"signer unclean":              {providerBlock + "  signerTokenFile: /etc/bronzeward/./openbao-signer.token\n", "provider.signerTokenFile must be an absolute path in clean form"},
		"presence shares ingestion's": {providerBlock + "  presenceTokenFile: /etc/bronzeward/openbao-ingestion.token\n", "provider.ingestionTokenFile and provider.presenceTokenFile name the same file"},
		"presence shares metadata's":  {providerBlock + "  presenceTokenFile: /etc/bronzeward/openbao-metadata.token\n", "provider.metadataTokenFile and provider.presenceTokenFile name the same file"},
		"presence shares executor's":  {providerBlock + "  presenceTokenFile: /etc/bronzeward/openbao-executor.token\n", "provider.executorTokenFile and provider.presenceTokenFile name the same file"},
		"presence shares signer's":    {providerBlock + "  signerTokenFile: /etc/bronzeward/openbao-signer.token\n  presenceTokenFile: /etc/bronzeward/openbao-signer.token\n", "provider.signerTokenFile and provider.presenceTokenFile name the same file"},
		"presence relative":           {providerBlock + "  presenceTokenFile: openbao-presence.token\n", "provider.presenceTokenFile must be an absolute path in clean form"},
	} {
		_, err := Load(strings.NewReader(base + authBlock + c.block))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v; want an error naming %q", name, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: the error quotes the password: %v", name, err)
		}
	}
}

// A token file is named by one spelling only: an absolute path in clean form. Another spelling of
// a file another identity names would pass a comparison of the text, and folding `..` by text
// would join two files that a directory symlink keeps apart, so neither is accepted.
func TestLoadRefusesUncleanTokenFilePaths(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(wd, "/etc/bronzeward/openbao-compiler.token")
	if err != nil {
		t.Fatal(err)
	}
	const want = "provider.metadataTokenFile must be an absolute path in clean form"
	for name, alias := range map[string]string{
		"dot":           "/etc/bronzeward/./openbao-compiler.token",
		"double slash":  "/etc//bronzeward/openbao-compiler.token",
		"dot-dot":       "/etc/bronzeward/x/../openbao-compiler.token",
		"symlinked dir": "/etc/bronzeward/current/../openbao-compiler.token",
		"trailing dot":  "/etc/bronzeward/openbao-metadata.token/.",
		"relative":      rel,
		"bare name":     "openbao-metadata.token",
	} {
		block := strings.Replace(providerBlock, "/etc/bronzeward/openbao-metadata.token", strconv.Quote(alias), 1)
		if _, err := Load(strings.NewReader(base + authBlock + block + ingestionBlock)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s (%s): %v; want an error naming %q", name, alias, err, want)
		}
	}
	// The optional report token file is held to the same form when given.
	if _, err := Load(strings.NewReader(base + authBlock + providerBlock + "  reportTokenFile: openbao-report.token\n" + ingestionBlock)); err == nil || !strings.Contains(err.Error(), "provider.reportTokenFile must be an absolute path in clean form") {
		t.Errorf("relative report token file: %v", err)
	}
}

// podBlock is the smallest valid provider block with pod sign-in (compilation.md §1.1).
const podBlock = `provider:
  address: https://bao.example.test:8200
  keys: {baseline: bw-baseline, staging: bw-staging, digest: bw-digest, artifact: bw-artifact}
  kubernetesAuth:
    tokenFile: /var/run/secrets/bronzeward-openbao/token
    roles:
      ingestion: bw-ingestion
      compiler: bw-compiler
      metadata: bw-metadata
      executor: bw-executor
`

func TestKubernetesAuthBlock(t *testing.T) {
	c, err := Load(strings.NewReader(base + authBlock + podBlock + ingestionBlock))
	if err != nil {
		t.Fatal(err)
	}
	k := c.Provider.KubernetesAuth
	if k == nil {
		t.Fatal("no kubernetesAuth")
	}
	want := KubernetesAuth{Mount: "kubernetes", TokenFile: "/var/run/secrets/bronzeward-openbao/token",
		Roles: KubernetesRoles{Ingestion: "bw-ingestion", Compiler: "bw-compiler", Metadata: "bw-metadata", Executor: "bw-executor"}}
	if *k != want {
		t.Fatalf("kubernetesAuth %+v, want %+v", *k, want)
	}
	all := strings.Replace(podBlock, "    roles:\n", "    roles:\n      signer: bw-signer\n      presence: bw-presence\n      orphanReport: bw-orphan-report\n", 1)
	all = strings.Replace(all, "    tokenFile:", "    mount: auth/cluster-1\n    tokenFile:", 1)
	if c, err = Load(strings.NewReader(base + authBlock + all + ingestionBlock)); err != nil {
		t.Fatal(err)
	}
	k = c.Provider.KubernetesAuth
	if k.Mount != "auth/cluster-1" || k.Roles.Signer != "bw-signer" || k.Roles.Presence != "bw-presence" || k.Roles.OrphanReport != "bw-orphan-report" {
		t.Fatalf("kubernetesAuth %+v", *k)
	}
}

func TestKubernetesAuthRefusals(t *testing.T) {
	// The last printable ASCII characters are part of a name.
	if _, err := Load(strings.NewReader(base + authBlock + strings.Replace(podBlock, "compiler: bw-compiler", `compiler: "!bw~"`, 1) + ingestionBlock)); err != nil {
		t.Errorf("a role of printable ASCII: %v", err)
	}
	without := func(line string) string {
		s := strings.Replace(podBlock, line, "", 1)
		if s == podBlock {
			t.Fatalf("podBlock has no %q", line)
		}
		return s
	}
	cases := map[string]struct{ block, want string }{
		"no pod token file":   {without("    tokenFile: /var/run/secrets/bronzeward-openbao/token\n"), "provider.kubernetesAuth.tokenFile is required"},
		"relative pod token":  {strings.Replace(podBlock, "/var/run/secrets/bronzeward-openbao/token", "token", 1), "provider.kubernetesAuth.tokenFile must be an absolute path"},
		"no ingestion role":   {without("      ingestion: bw-ingestion\n"), "provider.kubernetesAuth.roles.ingestion is required"},
		"no compiler role":    {without("      compiler: bw-compiler\n"), "provider.kubernetesAuth.roles.compiler is required"},
		"no metadata role":    {without("      metadata: bw-metadata\n"), "provider.kubernetesAuth.roles.metadata is required"},
		"no executor role":    {without("      executor: bw-executor\n"), "provider.kubernetesAuth.roles.executor is required"},
		"shared role":         {strings.Replace(podBlock, "compiler: bw-compiler", "compiler: bw-ingestion", 1), "provider.kubernetesAuth.roles.ingestion and provider.kubernetesAuth.roles.compiler name the same role"},
		"unknown role field":  {podBlock + "      report: bw-report\n", "field report not found"},
		"shared role by case": {strings.Replace(podBlock, "compiler: bw-compiler", "compiler: BW-Ingestion", 1), "name the same role"},
		"role with newline":   {strings.Replace(podBlock, "compiler: bw-compiler", `compiler: "bw\ncompiler"`, 1), "provider.kubernetesAuth.roles.compiler"},
		"role with space":     {strings.Replace(podBlock, "compiler: bw-compiler", `compiler: "bw compiler"`, 1), "provider.kubernetesAuth.roles.compiler"},
		"role with DEL":       {strings.Replace(podBlock, "compiler: bw-compiler", `compiler: "bw\x7Fcompiler"`, 1), "provider.kubernetesAuth.roles.compiler"},
		"role beyond ASCII":   {strings.Replace(podBlock, "compiler: bw-compiler", `compiler: bw-compilér`, 1), "provider.kubernetesAuth.roles.compiler"},
		"empty mount segment": {strings.Replace(podBlock, "    tokenFile:", "    mount: a//b\n    tokenFile:", 1), "provider.kubernetesAuth.mount"},
		"mount dot-dot":       {strings.Replace(podBlock, "    tokenFile:", "    mount: ../sys\n    tokenFile:", 1), "provider.kubernetesAuth.mount"},
		"mount with query":    {strings.Replace(podBlock, "    tokenFile:", "    mount: \"a?x\"\n    tokenFile:", 1), "provider.kubernetesAuth.mount"},
	}
	// Both ways at once, one case per token file field.
	for _, f := range []string{"ingestionTokenFile", "compilerTokenFile", "metadataTokenFile", "executorTokenFile", "reportTokenFile", "signerTokenFile", "presenceTokenFile"} {
		cases["also "+f] = struct{ block, want string }{podBlock + "  " + f + ": /etc/bronzeward/openbao.token\n",
			"provider.kubernetesAuth and provider." + f + " are both set"}
	}
	for name, c := range cases {
		_, err := Load(strings.NewReader(base + authBlock + c.block + ingestionBlock))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v; want an error naming %q", name, err, c.want)
		}
	}
}

// ingestionBlock is the smallest valid ingestion block: the fixture's timers (compilation.md §3.2
// leaves the values open and requires only heartbeat < lease < absolute expiry).
const ingestionBlock = `ingestion:
  instance: a
  heartbeat: 5s
  lease: 15s
  absoluteExpiry: 10m
  sweep: 15s
`

func TestIngestionBlock(t *testing.T) {
	c, err := Load(strings.NewReader(base + authBlock + providerBlock + ingestionBlock))
	if err != nil {
		t.Fatal(err)
	}
	i := c.Ingestion
	if i == nil || i.Instance != "a" || i.Heartbeat != 5*time.Second || i.Lease != 15*time.Second ||
		i.AbsoluteExpiry != 10*time.Minute || i.Sweep != 15*time.Second {
		t.Fatalf("%+v", i)
	}
	for name, c := range map[string]struct{ in, want string }{
		"provider without ingestion": {base + authBlock + providerBlock, "ingestion is required with provider"},
		"ingestion without provider": {base + authBlock + ingestionBlock, "ingestion needs provider"},
		"heartbeat equals lease":     {strings.Replace(ingestionBlock, "heartbeat: 5s", "heartbeat: 15s", 1), "heartbeat must be shorter than ingestion.lease"},
		"lease equals expiry":        {strings.Replace(ingestionBlock, "lease: 15s", "lease: 10m", 1), "lease must be shorter than ingestion.absoluteExpiry"},
		"no heartbeat":               {strings.Replace(ingestionBlock, "  heartbeat: 5s\n", "", 1), "ingestion.heartbeat must be positive"},
		"negative heartbeat":         {strings.Replace(ingestionBlock, "heartbeat: 5s", "heartbeat: -1s", 1), "ingestion.heartbeat must be positive"},
		"no sweep":                   {strings.Replace(ingestionBlock, "  sweep: 15s\n", "", 1), "ingestion.sweep must be positive"},
		// The database keeps microseconds: 1500ns and 1900ns would both store as 1µs.
		"sub-microsecond lease":  {strings.Replace(strings.Replace(ingestionBlock, "heartbeat: 5s", "heartbeat: 1us", 1), "lease: 15s", "lease: 1500ns", 1), "ingestion.lease must be a whole number of microseconds"},
		"sub-microsecond expiry": {strings.Replace(ingestionBlock, "absoluteExpiry: 10m", "absoluteExpiry: 10m500ns", 1), "ingestion.absoluteExpiry must be a whole number of microseconds"},
		"no instance":            {strings.Replace(ingestionBlock, "  instance: a\n", "", 1), "ingestion.instance"},
		"instance with slash":    {strings.Replace(ingestionBlock, "instance: a", "instance: a/b", 1), "ingestion.instance"},
		"instance upper case":    {strings.Replace(ingestionBlock, "instance: a", "instance: A", 1), "ingestion.instance"},
	} {
		in := c.in
		if strings.HasPrefix(in, "ingestion:") {
			in = base + authBlock + providerBlock + in
		}
		if _, err := Load(strings.NewReader(in)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v; want an error naming %q", name, err, c.want)
		}
	}
}

// TestNoTalosconfigFile: the Talos credential is signed per use from the cluster's CA key
// (persistence-api §3.3, §3.4), so a deployment-wide talosconfig file is refused, not ignored.
// An absent handouts block is 24h; a present one names a limit of whole seconds, above zero and at
// most 8760h, and bounds nothing but handouts (persistence-api.md §3.4).
func TestHandoutsMaxLifetime(t *testing.T) {
	c, err := Load(strings.NewReader(base + authBlock))
	if err != nil || c.Handouts.MaxLifetime != 24*time.Hour {
		t.Fatalf("default: %+v, %v", c.Handouts, err)
	}
	for in, want := range map[string]time.Duration{"1s": time.Second, "8760h": 8760 * time.Hour} {
		c, err = Load(strings.NewReader(base + authBlock + "handouts: {maxLifetime: " + in + "}\n"))
		if err != nil || c.Handouts.MaxLifetime != want {
			t.Errorf("%s: %+v, %v", in, c.Handouts, err)
		} else if c.Talos.MaxCertLifetime != 15*time.Minute {
			t.Errorf("%s: talos.maxCertLifetime moved to %s", in, c.Talos.MaxCertLifetime)
		}
	}
	const want = "handouts.maxLifetime must be whole seconds, above zero and at most 8760h0m0s"
	for _, in := range []string{
		"{maxLifetime: -1s}", "{maxLifetime: 0s}", "{maxLifetime: 1500ms}", "{maxLifetime: 500ms}",
		"{maxLifetime: 8760h0m1s}", "{}",
	} {
		if _, err := Load(strings.NewReader(base + authBlock + "handouts: " + in + "\n")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v; want an error naming %q", in, err, want)
		}
	}
}

// TestHealthListen: an absent health block means no listener; a present one names an address, whose
// host may be empty (persistence-api.md §9.5).
func TestHealthListen(t *testing.T) {
	c, err := Load(strings.NewReader(base + authBlock))
	if err != nil || c.Health != nil {
		t.Fatalf("default: %+v, %v", c.Health, err)
	}
	for _, in := range []string{":8082", "127.0.0.1:0", "[::1]:8082"} {
		c, err = Load(strings.NewReader(base + authBlock + "health: {listen: \"" + in + "\"}\n"))
		if err != nil || c.Health == nil || c.Health.Listen != in {
			t.Errorf("%s: %+v, %v", in, c.Health, err)
		}
	}
	const want = "health.listen must be host:port"
	for _, in := range []string{"{}", `{listen: ""}`, "{listen: 127.0.0.1}", "{listen: \"8082\"}", "{listen: \"127.0.0.1:\"}"} {
		if _, err := Load(strings.NewReader(base + authBlock + "health: " + in + "\n")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v; want an error naming %q", in, err, want)
		}
	}
}

func TestNoTalosconfigFile(t *testing.T) {
	if _, err := Load(strings.NewReader(base + authBlock + "talos: {talosconfig: /etc/bronzeward/talosconfig}\n")); err == nil || !strings.Contains(err.Error(), "field talosconfig not found") {
		t.Fatalf("a talosconfig file: %v", err)
	}
}

// An absent talos block is 15m, and a present one must name a positive limit: an explicit zero or
// an empty block is refused, not turned into the default.
func TestTalosMaxCertLifetime(t *testing.T) {
	c, err := Load(strings.NewReader(base + authBlock))
	if err != nil || c.Talos.MaxCertLifetime != 15*time.Minute {
		t.Fatalf("default: %+v, %v", c.Talos, err)
	}
	c, err = Load(strings.NewReader(base + authBlock + "talos: {maxCertLifetime: 20m}\n"))
	if err != nil || c.Talos.MaxCertLifetime != 20*time.Minute {
		t.Fatalf("set: %+v, %v", c.Talos, err)
	}
	// One certificate covers the node reads, the default check validity and the largest transport
	// deadline, plus the encoding's two seconds: the least limit is accepted, a second under it is not.
	least := NodeUseBudget + c.Execution.PlanDefaults.CheckValidity + c.Execution.MaxTransportDeadline + 2*time.Second
	if _, err := Load(strings.NewReader(base + authBlock + "talos: {maxCertLifetime: " + least.String() + "}\n")); err != nil {
		t.Errorf("the least limit %s: %v", least, err)
	}
	if _, err := Load(strings.NewReader(base + authBlock + "talos: {maxCertLifetime: " + (least - time.Second).String() + "}\n")); err == nil ||
		!strings.Contains(err.Error(), "talos.maxCertLifetime must be at least "+least.String()) {
		t.Errorf("a second under the least limit %s: %v", least, err)
	}
	for name, c := range map[string]struct{ in, want string }{
		"negative":     {"-1s", "talos.maxCertLifetime must be positive"},
		"zero":         {"0s", "talos.maxCertLifetime must be positive"},
		"not duration": {"soon", "cannot unmarshal !!str `soon` into time.Duration"},
	} {
		if _, err := Load(strings.NewReader(base + authBlock + "talos: {maxCertLifetime: " + c.in + "}\n")); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v; want an error naming %q", name, err, c.want)
		}
	}
	if _, err := Load(strings.NewReader(base + authBlock + "talos: {}\n")); err == nil || !strings.Contains(err.Error(), "talos.maxCertLifetime must be positive") {
		t.Errorf("an empty talos block: %v", err)
	}
}
