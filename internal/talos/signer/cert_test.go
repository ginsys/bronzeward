package signer_test

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos"
	"github.com/ginsys/bronzeward/internal/talos/signer"
	"github.com/ginsys/bronzeward/internal/talos/talostest"
	cryptox509 "github.com/siderolabs/crypto/x509"
	clientconfig "github.com/siderolabs/talos/pkg/machinery/client/config"
	"github.com/siderolabs/talos/pkg/machinery/role"
	"go.yaml.in/yaml/v4"
)

// parsed is the certificate a Cert holds, read back from its own Config document: what the node
// will check, as against what Sign was asked for.
func parsed(t *testing.T, c signer.Cert) *x509.Certificate {
	t.Helper()
	doc, err := c.Config("127.0.0.1:50000")
	if err != nil {
		t.Fatal(err)
	}
	var tc struct {
		Contexts map[string]struct {
			Crt string `yaml:"crt"`
		} `yaml:"contexts"`
	}
	if err := yaml.Unmarshal(doc, &tc); err != nil || len(tc.Contexts) != 1 {
		t.Fatalf("the talosconfig: %v, %d contexts", err, len(tc.Contexts))
	}
	for _, ctx := range tc.Contexts {
		raw, err := base64.StdEncoding.DecodeString(ctx.Crt)
		if err != nil {
			t.Fatal(err)
		}
		block, _ := pem.Decode(raw)
		if block == nil {
			t.Fatal("the certificate is not PEM")
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		return cert
	}
	return nil
}

func storedKey(ca *cryptox509.PEMEncodedCertificateAndKey) provider.CAKey {
	return provider.NewCAKey(ca.Crt, ca.Key)
}

func contextTimeout(t *testing.T, d time.Duration) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(t.Context(), d)
}

// A certificate carries the role the use needs and lives for the lifetime asked and no more, read
// from the issued certificate (persistence-api.md §3.4).
func TestSignRoleAndLifetime(t *testing.T) {
	ca := newCA(t)
	k := storedKey(ca)
	now := time.Now().Truncate(time.Second)
	for _, r := range []role.Role{role.Reader, role.Admin} {
		c, err := signer.Sign(k, r, now, 90*time.Second, 5*time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		cert := parsed(t, c)
		if c.Role() != r || len(cert.Subject.Organization) != 1 || cert.Subject.Organization[0] != string(r) {
			t.Errorf("%s: role %q, organization %q", r, c.Role(), cert.Subject.Organization)
		}
		if got := cert.NotAfter.Sub(now); got < 90*time.Second || got > 91*time.Second {
			t.Errorf("%s: valid for %s after the signing instant, want the 90s asked for", r, got)
		}
		if !c.NotAfter().Equal(cert.NotAfter) || c.Serial() != cert.SerialNumber.Text(16) {
			t.Errorf("%s: NotAfter %s and serial %s are not the certificate's own", r, c.NotAfter(), c.Serial())
		}
	}
}

// A certificate is valid from 300 s before the signing instant, a fixed allowance for a node whose
// clock is behind (persistence-api.md §3.4, ginsys/bronzeward#938). The certificate states whole
// seconds, so NotBefore is the signing second less 300 s whatever the fraction, and NotAfter is as it
// was: the allowance adds no valid time after signing. 300 s is a chosen bound, not a measured skew.
func TestSignBacksNotBeforeUp(t *testing.T) {
	k := storedKey(newCA(t))
	base := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	for _, frac := range []time.Duration{0, 1, 250 * time.Millisecond, 999999999} {
		now := base.Add(frac)
		life := 90*time.Second + 500*time.Millisecond
		cert, err := signer.Sign(k, role.Admin, now, life, 5*time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		c := parsed(t, cert)
		if want := base.Add(-300 * time.Second); !c.NotBefore.Equal(want) {
			t.Errorf("start +%s: NotBefore %s, want the signing second less 300s, %s", frac, c.NotBefore, want)
		}
		end := now.Add(life) // NotAfter is the next whole second at or after it, measured from the signing instant
		want := end.Truncate(time.Second)
		if !end.Equal(want) {
			want = want.Add(time.Second)
		}
		if !c.NotAfter.Equal(want) {
			t.Errorf("start +%s: NotAfter %s, want %s: the allowance must add no valid time after signing", frac, c.NotAfter, want)
		}
	}
}

// A node whose clock is behind the signer's by less than the allowance accepts the certificate, and
// one behind by more does not. The node's clock is the test's: a signing time ahead of the real
// clock by d is a node behind by d, as the signing note simulated it. The control is not the edge
// itself: at 301 s the encoding's whole second can still put NotBefore a few milliseconds ahead of
// the clock and the handshake would then accept it at random, so it sits well past it.
func TestCertAcceptedByANodeBehindItsClock(t *testing.T) {
	ca := newCA(t)
	n := talostest.Serve(t, talostest.NewPKIFromCA(t, ca))
	dial := func(ahead time.Duration) error {
		t.Helper()
		c, err := signer.Sign(storedKey(ca), role.Reader, time.Now().Add(ahead), time.Minute, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := c.Config(n.Endpoint)
		if err != nil {
			t.Fatal(err)
		}
		r, err := talos.Dial(ctx(t), doc, n.Endpoint)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close() //nolint:errcheck
		_, err = r.Version(ctx(t))
		return err
	}
	if err := dial(0); err != nil {
		t.Fatalf("a node on the signer's clock: %v", err)
	}
	if err := dial(299 * time.Second); err != nil {
		t.Fatalf("a node 299s behind: %v", err)
	}
	if err := dial(310 * time.Second); err == nil {
		t.Fatal("a node 310s behind accepted the certificate: the node does not check NotBefore, so the test proves nothing")
	}
}

// A certificate states its validity to the whole second, so a lifetime with a fraction is covered by
// rounding the end up: the certificate is never over before now+life, and never a second past it.
func TestSignCoversFractionalLifetime(t *testing.T) {
	k := storedKey(newCA(t))
	base := time.Now().Truncate(time.Second)
	for name, c := range map[string]struct{ now, life time.Duration }{
		"under a second, late in the second": {900 * time.Millisecond, 500 * time.Millisecond},
		"under a second, early":              {100 * time.Millisecond, 500 * time.Millisecond},
		"fraction on both":                   {250 * time.Millisecond, 90*time.Second + 500*time.Millisecond},
		"whole":                              {0, 90 * time.Second},
	} {
		now := base.Add(c.now)
		cert, err := signer.Sign(k, role.Admin, now, c.life, time.Hour)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		end := now.Add(c.life)
		if got := parsed(t, cert).NotAfter; got.Before(end) || got.Sub(end) >= time.Second || !cert.NotAfter().Equal(got) {
			t.Errorf("%s: NotAfter %s for an end of %s, want it at the next whole second at most", name, got, end)
		}
	}
}

// The maximum bounds the issued certificate's span from the signing instant, NotAfter minus now, and
// not the allowance NotBefore is backed up by (persistence-api.md §3.4, ginsys/bronzeward#938); the
// outcome does not depend on the clock (ginsys/bronzeward#899): a lifetime up to the maximum less the
// two seconds the whole-second encoding can add is signed from every fractional start, and one above
// it is refused from every start. Every certificate covers now+life and reaches no further than
// now+max. The 15-minute maximum with the longest dispatch lifetime it admits, 898s, is the case a
// back-date that left the span at NotAfter minus NotBefore would refuse.
func TestSignBoundIsTheMaximumLessTheRoundingSlack(t *testing.T) {
	k := storedKey(newCA(t))
	base := time.Now().Truncate(time.Second)
	for name, max := range map[string]time.Duration{
		"whole":      90 * time.Second,
		"fractional": 90*time.Second + 500*time.Millisecond,
	} {
		edge := max - 2*time.Second // the longest lifetime signed
		for _, frac := range []time.Duration{0, 1, 100 * time.Millisecond, 500 * time.Millisecond, 900 * time.Millisecond, 999999999} {
			now := base.Add(frac)
			cert, err := signer.Sign(k, role.Admin, now, edge, max)
			if err != nil {
				t.Errorf("%s maximum, start +%s: a lifetime of max less two seconds was refused: %v", name, frac, err)
				continue
			}
			c := parsed(t, cert)
			if span := c.NotAfter.Sub(now); span > max {
				t.Errorf("%s maximum, start +%s: reaches %s past the signing instant, above the maximum %s", name, frac, span, max)
			}
			if got := c.NotAfter.Sub(c.NotBefore) - c.NotAfter.Sub(now); got < 300*time.Second || got >= 301*time.Second {
				t.Errorf("%s maximum, start +%s: NotBefore is %s before the signing instant, want 300s and the dropped fraction", name, frac, got)
			}
			if c.NotAfter.Before(now.Add(edge)) {
				t.Errorf("%s maximum, start +%s: NotAfter %s before the end of the use %s", name, frac, c.NotAfter, now.Add(edge))
			}
			if _, err := signer.Sign(k, role.Admin, now, edge+time.Millisecond, max); !errors.Is(err, signer.ErrLifetime) {
				t.Errorf("%s maximum, start +%s: a lifetime above max less two seconds: %v, want ErrLifetime", name, frac, err)
			}
		}
	}
	// The default maximum and the longest lifetime it admits: signed, and not refused for the 300s
	// NotBefore is backed up by.
	if _, err := signer.Sign(k, role.Admin, base, 15*time.Minute-2*time.Second, 15*time.Minute); err != nil {
		t.Errorf("15 minutes and 898s: %v", err)
	}
	// A lifetime and maximum at the limit of a time.Duration leave no room to round: refused, not
	// saturated into a certificate that ends early.
	huge := time.Duration(9223372036) * time.Second
	now := time.Date(2026, 11, 19, 0, 0, 0, int(500*time.Millisecond), time.UTC)
	if _, err := signer.Sign(k, role.Admin, now, huge, time.Duration(1<<63-1)); !errors.Is(err, signer.ErrLifetime) {
		t.Errorf("a 292-year lifetime: %v, want ErrLifetime", err)
	}
	// A maximum at or below the slack, or at the bottom of a time.Duration, admits no lifetime. The key
	// cannot sign, so a request that got past the up-front check would answer ErrSign, not ErrLifetime.
	unusable := provider.NewCAKey([]byte("not a certificate"), []byte("not a key"))
	for name, max := range map[string]time.Duration{"zero": 0, "the slack": 2 * time.Second, "negative": -time.Minute, "minimum": time.Duration(-1 << 63)} {
		if _, err := signer.Sign(unusable, role.Admin, now, time.Second, max); !errors.Is(err, signer.ErrLifetime) {
			t.Errorf("a maximum of %s: %v, want ErrLifetime", name, err)
		}
	}
}

// A lifetime above the maximum, or not above zero, and a role outside the two, are refused; none is
// cut down to fit.
func TestSignRefusals(t *testing.T) {
	k := storedKey(newCA(t))
	now := time.Now()
	for name, c := range map[string]struct {
		r         role.Role
		life, max time.Duration
		want      error
	}{
		"above the maximum": {role.Admin, 6 * time.Minute, 5 * time.Minute, signer.ErrLifetime},
		"zero":              {role.Admin, 0, 5 * time.Minute, signer.ErrLifetime},
		"negative":          {role.Admin, -time.Second, 5 * time.Minute, signer.ErrLifetime},
		"operator":          {role.Operator, time.Minute, 5 * time.Minute, signer.ErrRole},
		"no role":           {"", time.Minute, 5 * time.Minute, signer.ErrRole},
	} {
		if _, err := signer.Sign(k, c.r, now, c.life, c.max); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	// The maximum itself is refused at any start: its certificate could span two seconds more.
	for _, n := range []time.Time{now.Truncate(time.Second), now.Truncate(time.Second).Add(900 * time.Millisecond)} {
		if _, err := signer.Sign(k, role.Admin, n, 5*time.Minute, 5*time.Minute); !errors.Is(err, signer.ErrLifetime) {
			t.Errorf("a lifetime equal to the maximum from %s: %v, want ErrLifetime", n, err)
		}
	}
	// A key that cannot sign is the signer's own refusal and quotes nothing.
	_, err := signer.Sign(provider.NewCAKey([]byte("CA-CERT-MARKER"), []byte("CA-KEY-MARKER")), role.Admin, now, time.Minute, time.Hour)
	if !errors.Is(err, signer.ErrSign) || strings.Contains(err.Error(), "MARKER") {
		t.Errorf("an unusable key: %v", err)
	}
}

// Every certificate has its own serial, so a certificate signed again is not the one signed before
// (execution-recovery.md §3.2 comparison 3).
func TestSignSerialsDiffer(t *testing.T) {
	k := storedKey(newCA(t))
	seen := map[string]bool{}
	now := time.Now()
	for range 20 {
		c, err := signer.Sign(k, role.Admin, now, time.Minute, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if seen[c.Serial()] {
			t.Fatalf("serial %s was issued twice", c.Serial())
		}
		seen[c.Serial()] = true
	}
}

// Neither the certificate, nor its key, nor the CA key it was signed from renders through any verb or
// marshaller.
func TestCertDoesNotRender(t *testing.T) {
	ca := newCA(t)
	c, err := signer.Sign(storedKey(ca), role.Admin, time.Now(), time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	type nested struct{ c signer.Cert }
	type exported struct{ C signer.Cert }
	secretsText := []string{"BEGIN", "PRIVATE KEY", string(ca.Key)}
	for _, x := range []any{c, &c, nested{c}, exported{c}, []signer.Cert{c}, map[string]signer.Cert{"k": c}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
			out := fmt.Sprintf(verb, x)
			for _, s := range secretsText {
				if strings.Contains(out, s) {
					t.Errorf("%s of %T contains %q", verb, x, s)
				}
			}
		}
	}
	if _, err := json.Marshal(c); err == nil {
		t.Error("json.Marshal(Cert) succeeded")
	}
	if _, err := json.Marshal(exported{c}); err == nil {
		t.Error("json.Marshal of a struct holding a Cert succeeded")
	}
	if _, err := yaml.Marshal(c); err == nil {
		t.Error("yaml.Marshal(Cert) succeeded")
	}
}

// A handed-out talosconfig names its context and endpoints as given, the empty list included, and
// holds the certificate Sign made (persistence-api.md §3.4).
func TestHandoutDocument(t *testing.T) {
	ca := newCA(t)
	c, err := signer.Sign(storedKey(ca), role.Admin, time.Now(), time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	const name = `prod: west #1 "a"`
	for _, endpoints := range [][]string{{"10.0.0.2:50000", "[fd00::2]:50000"}, nil} {
		doc, err := c.Handout(name, endpoints)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := clientconfig.FromBytes(doc)
		if err != nil {
			t.Fatalf("%v: %v", endpoints, err)
		}
		got := cfg.Contexts[name]
		if cfg.Context != name || len(cfg.Contexts) != 1 || got == nil {
			t.Fatalf("%v: context %q of %d", endpoints, cfg.Context, len(cfg.Contexts))
		}
		if !slices.Equal(got.Endpoints, endpoints) || len(got.Nodes) != 0 {
			t.Errorf("endpoints %v, nodes %v; want %v and no nodes", got.Endpoints, got.Nodes, endpoints)
		}
		crt, err := base64.StdEncoding.DecodeString(got.Crt)
		if err != nil {
			t.Fatal(err)
		}
		block, _ := pem.Decode(crt)
		if block == nil {
			t.Fatal("the certificate is not PEM")
		}
		if x, err := x509.ParseCertificate(block.Bytes); err != nil || x.SerialNumber.Text(16) != c.Serial() {
			t.Errorf("the certificate is not the signed one: %v", err)
		}
	}
	if _, err := (signer.Cert{}).Handout("x", nil); !errors.Is(err, signer.ErrSign) {
		t.Errorf("a zero Cert: %v", err)
	}
}

// AuthorityNotAfter is the CA certificate's own NotAfter, and refuses bytes that are no certificate
// without quoting them.
func TestAuthorityNotAfter(t *testing.T) {
	ca := newCA(t)
	block, _ := pem.Decode(ca.Crt)
	want, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := signer.AuthorityNotAfter(storedKey(ca)); err != nil || !got.Equal(want.NotAfter) {
		t.Fatalf("%v, %v; want %v", got, err, want.NotAfter)
	}
	for _, crt := range []string{"", "CA-CERT-MARKER", "-----BEGIN CERTIFICATE-----\nQUJD\n-----END CERTIFICATE-----\n"} {
		if _, err := signer.AuthorityNotAfter(provider.NewCAKey([]byte(crt), ca.Key)); !errors.Is(err, signer.ErrSign) {
			t.Errorf("%q: %v", crt, err)
		}
	}
}

// The certificate Sign makes is accepted by a node whose certificate authority is the CA it was
// signed from, through the talosconfig Config builds.
func TestCertDialsANode(t *testing.T) {
	ca := newCA(t)
	n := talostest.Serve(t, talostest.NewPKIFromCA(t, ca))
	c, err := signer.Sign(storedKey(ca), role.Admin, time.Now(), time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := c.Config(n.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	r, err := talos.Dial(ctx(t), doc, n.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close() //nolint:errcheck
	if v, err := r.Version(ctx(t)); err != nil || v == "" {
		t.Fatalf("Version through the signed certificate: %q, %v", v, err)
	}
}

// No connection outlives its certificate (persistence-api.md §3.4): a request the node holds open is
// ended at NotAfter. The control makes the same request without Bound and shows the node still
// holding it past NotAfter, so the test can fail.
func TestNoConnectionOutlivesNotAfter(t *testing.T) {
	ca := newCA(t)
	n := talostest.Serve(t, talostest.NewPKIFromCA(t, ca))
	n.StallVersion(true)
	// Each scenario signs its own certificate, so the control does not use up the lifetime the bound
	// connection is tested against.
	session := func() (signer.Cert, talos.Reader) {
		t.Helper()
		c, err := signer.Sign(storedKey(ca), role.Reader, time.Now(), 3*time.Second, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := c.Config(n.Endpoint)
		if err != nil {
			t.Fatal(err)
		}
		r, err := talos.Dial(t.Context(), doc, n.Endpoint)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close() }) //nolint:errcheck
		return c, r
	}

	// The control: unbound, the held request is still held a second after NotAfter, and only the
	// caller's own deadline ends it.
	c, unbound := session()
	until := time.Until(c.NotAfter()) + time.Second
	held, cancel := contextTimeout(t, until)
	start := time.Now()
	_, err := unbound.Version(held)
	cancel()
	if err == nil || time.Since(start) < until-100*time.Millisecond {
		t.Fatalf("control: the unbound request ended after %s with %v, before the caller's deadline", time.Since(start), err)
	}

	// Bound: the same held request ends at NotAfter, and a request made after it fails at once.
	c, r := session()
	bound := talos.Bound(r, c.NotAfter())
	defer bound.Close() //nolint:errcheck
	long, cancel := contextTimeout(t, time.Minute)
	defer cancel()
	if _, err := bound.Version(long); err == nil {
		t.Fatal("the held request was answered")
	}
	if over := time.Since(c.NotAfter()); over < 0 || over > 500*time.Millisecond {
		t.Errorf("the held request ended %s after NotAfter, want it at NotAfter", over)
	}
	start = time.Now()
	if _, err := bound.Version(long); err == nil || time.Since(start) > 500*time.Millisecond {
		t.Errorf("a request after NotAfter: %v after %s, want a refusal at once", err, time.Since(start))
	}
}
