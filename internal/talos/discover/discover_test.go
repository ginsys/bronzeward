package discover

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/netip"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cosi-project/runtime/pkg/resource"
	"github.com/ginsys/bronzeward/internal/talos/talostest"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// stand is a stand-in cluster of two answering members and the addresses their Members entries
// give. memberEndpoint points each address at its stand-in, which listens on 127.0.0.1.
type stand struct {
	p        talostest.PKI
	a, b     *talostest.Node
	closed   string // an endpoint with no listener
	endpoint func(netip.Addr) string
}

func newCluster(t *testing.T) *stand {
	t.Helper()
	// The certificate names node.test as well: a name endpoint is checked against its name.
	p := talostest.NewPKIWithNames(t, "node.test")
	c := &stand{p: p, a: talostest.Serve(t, p), b: talostest.Serve(t, p)}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c.closed = l.Addr().String()
	l.Close()
	c.a.SetClusterID(t, "c-1")
	c.a.SetNodeID(t, "n1")
	c.a.SetSMBIOSUUID(t, "11111111-2222-3333-4444-555555555555", true)
	c.a.SetPlatform(t, "metal")
	c.b.SetNodeID(t, "n2")
	c.b.SetSMBIOSUUID(t, "", false)
	c.b.SetPlatform(t, "container")
	c.a.SetMembers(t,
		talostest.Member{NodeID: "n1", Hostname: "cp-1", Addresses: []string{"10.0.0.1"}, ControlPlanePort: 6443},
		talostest.Member{NodeID: "n2", Hostname: "w-1", Addresses: []string{"10.0.0.2"}},
	)
	by := map[string]string{"10.0.0.1": c.a.Endpoint, "10.0.0.2": c.b.Endpoint, "10.0.0.3": c.closed}
	old := memberEndpoint
	memberEndpoint = func(a netip.Addr) string { return by[a.String()] }
	t.Cleanup(func() { memberEndpoint = old })
	return c
}

func (c *stand) discover(t *testing.T) (Result, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	res, err := Discover(ctx, c.p.Talosconfig(c.a.Endpoint, "", ""), "", c.a.Endpoint)
	// A read that has lost its own deadline waits for the caller's, and the reads after it then run on
	// a context that has ended. The result can look right, so the test asks whether the caller's context
	// is still alive. A very slow runner can also use up the 20 s, so the message names that cause too.
	if ctx.Err() != nil {
		t.Errorf("the caller's context ended (%v) before discovery returned: a read may have no deadline of its own, or the runner used up the whole %v", ctx.Err(), 20*time.Second)
	}
	return res, err
}

func TestDiscoverTwoMembers(t *testing.T) {
	c := newCluster(t)
	got, err := c.discover(t)
	if err != nil {
		t.Fatal(err)
	}
	want := Result{
		ClusterID: "c-1", Version: "v1.14.5", Contract: "v1.14", Supported: true,
		KubernetesEndpoint: "https://10.0.0.1:6443",
		Members: []Member{
			{NodeID: "n1", Hostname: "cp-1", Address: "10.0.0.1", Role: "controlplane", SMBIOSUUID: "11111111-2222-3333-4444-555555555555", Platform: "metal", Answered: true},
			{NodeID: "n2", Hostname: "w-1", Address: "10.0.0.2", Role: "worker", Platform: "container", Answered: true},
		},
	}
	if !equalResult(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func equalResult(a, b Result) bool {
	if len(a.Members) != len(b.Members) {
		return false
	}
	for i := range a.Members {
		if !reflect.DeepEqual(a.Members[i], b.Members[i]) {
			return false
		}
	}
	a.Members, b.Members = nil, nil
	return a.ClusterID == b.ClusterID && a.Version == b.Version && a.Contract == b.Contract &&
		a.Supported == b.Supported && a.KubernetesEndpoint == b.KubernetesEndpoint && a.Cut == b.Cut
}

// TestDiscoverEndpointFromTheFile: with no endpoint given, the talosconfig's first endpoint is
// dialled; a file that names none is ErrNoEndpoint, before any dial.
func TestDiscoverEndpointFromTheFile(t *testing.T) {
	c := newCluster(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	got, err := Discover(ctx, c.p.Talosconfig(c.a.Endpoint+", "+c.closed, "", ""), "", "")
	if err != nil || got.ClusterID != "c-1" {
		t.Fatalf("the file's first endpoint: %+v, %v", got, err)
	}
	seen := len(c.a.Seen())
	if _, err := Discover(ctx, c.p.Talosconfig("", "", ""), "", ""); !errors.Is(err, ErrNoEndpoint) {
		t.Fatalf("a file with no endpoint: %v, want ErrNoEndpoint", err)
	}
	if len(c.a.Seen()) != seen {
		t.Fatal("a request reached the node although the file names no endpoint")
	}
}

func TestDiscoverMemberDoesNotAnswer(t *testing.T) {
	c := newCluster(t)
	c.a.SetMembers(t,
		talostest.Member{NodeID: "n1", Hostname: "cp-1", Addresses: []string{"10.0.0.1"}, ControlPlanePort: 6443},
		talostest.Member{NodeID: "n3", Hostname: "w-2", Addresses: []string{"10.0.0.3"}},
	)
	got, err := c.discover(t)
	if err != nil {
		t.Fatal(err)
	}
	m := got.Members[1]
	if m.NodeID != "n3" || m.Answered || m.SMBIOSUUID != "" || m.Platform != "" {
		t.Fatalf("the member that does not answer: %+v", m)
	}
	if !got.Members[0].Answered {
		t.Fatalf("the answering member is not marked answered: %+v", got.Members[0])
	}
	if got.Cut {
		t.Fatal("a member that did not answer on its own is not a cut")
	}
}

// TestDiscoverLimitedRefusesTooManyMembers: a cluster that lists more members than the bound is the
// typed refusal, raised before any member is dialled; a cluster at the bound, and any cluster with no
// bound, is read whole.
func TestDiscoverLimitedRefusesTooManyMembers(t *testing.T) {
	c := newCluster(t)
	tried := route(t, silent(t), map[string]string{"10.0.0.1": c.a.Endpoint, "10.0.0.2": c.b.Endpoint})
	tc := c.p.Talosconfig(c.a.Endpoint, "", "")
	_, err := DiscoverLimited(t.Context(), tc, "", c.a.Endpoint, "", 1)
	var many *TooManyMembers
	if !errors.As(err, &many) || many.Limit != 1 {
		t.Fatalf("a bound of 1 over two members: %v; want *TooManyMembers with Limit 1", err)
	}
	if got := tried(); len(got) != 0 {
		t.Fatalf("a member was dialled before the refusal: %v", got)
	}
	for _, bound := range []int{2, 0} {
		res, err := DiscoverLimited(t.Context(), tc, "", c.a.Endpoint, "", bound)
		if err != nil || len(res.Members) != 2 || res.Cut {
			t.Fatalf("a bound of %d: %d members, cut %t, error %v; want the two members read whole", bound, len(res.Members), res.Cut, err)
		}
	}
}

// TestDiscoverLimitedCutByTheCaller: when the caller's context ends while the members are read, the
// members read so far are kept, the rest are listed unanswered, Cut says so and there is no error: the
// cluster's identity was read.
func TestDiscoverLimitedCutByTheCaller(t *testing.T) {
	c := newCluster(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	by := map[string]string{"10.0.0.1": c.a.Endpoint, "10.0.0.2": c.b.Endpoint}
	old := memberEndpoint
	defer func() { memberEndpoint = old }()
	memberEndpoint = func(a netip.Addr) string {
		if a.String() == "10.0.0.2" {
			cancel() // the second member is reached after the deadline
		}
		return by[a.String()]
	}
	res, err := DiscoverLimited(ctx, c.p.Talosconfig(c.a.Endpoint, "", ""), "", c.a.Endpoint, "", 0)
	if err != nil {
		t.Fatalf("a cut walk with the identity read is not an error: %v", err)
	}
	if res.ClusterID != "c-1" || !res.Cut || len(res.Members) != 2 || !res.Members[0].Answered || res.Members[1].Answered || res.Members[1].NodeID != "n2" {
		t.Fatalf("got %+v; want the identity, Cut, the first member answered and the second listed unanswered", res)
	}
}

// TestDiscoverLimitedHasNoStartBound: the caller's context is the only bound on the reads from the
// endpoint, not the command's own start timeout (a start timeout already over would fail every read).
func TestDiscoverLimitedHasNoStartBound(t *testing.T) {
	c := newCluster(t)
	shorten(t, memberTimeout, time.Nanosecond)
	res, err := DiscoverLimited(t.Context(), c.p.Talosconfig(c.a.Endpoint, "", ""), "", c.a.Endpoint, "", 0)
	if err != nil || res.ClusterID != "c-1" || res.Cut || len(res.Members) != 2 {
		t.Fatalf("got %+v, %v; want the cluster read whole with the start timeout spent", res, err)
	}
}

// TestDiscoverLimitedCutDuringTheMemberList: the caller's context ends after the identity is read and
// while the member list is: the identity with no members and Cut, not an error. A caller whose context
// ends before the identity is read gets the error.
func TestDiscoverLimitedCutDuringTheMemberList(t *testing.T) {
	c := newCluster(t)
	c.a.Stall(talostest.MemberType, true)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second) // long enough for a slow runner to read the identity first
	defer cancel()
	res, err := DiscoverLimited(ctx, c.p.Talosconfig(c.a.Endpoint, "", ""), "", c.a.Endpoint, "", 0)
	if err != nil || res.ClusterID != "c-1" || !res.Cut || len(res.Members) != 0 {
		t.Fatalf("got %+v, %v; want the identity, no members and Cut", res, err)
	}
	d := newCluster(t)
	d.a.Stall(talostest.InfoType, true)
	ctx, cancel = context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer cancel()
	if _, err := DiscoverLimited(ctx, d.p.Talosconfig(d.a.Endpoint, "", ""), "", d.a.Endpoint, "", 0); err == nil {
		t.Fatal("a context that ended before the identity was read is an error")
	}
}

// TestDiscoverLimitedStopsDialling: once the caller's context has ended the member is listed
// unanswered at its first address and the walk is Cut. The addresses of a member are dialled together, so
// the ones already started when the time runs out are not counted; none is started after it
// (TestProbeMemberDialsNothingAfterTheEnd).
func TestDiscoverLimitedStopsDialling(t *testing.T) {
	c := newCluster(t)
	c.a.SetMembers(t,
		talostest.Member{NodeID: "n1", Hostname: "cp-1", Addresses: []string{"10.0.0.1", "10.0.0.8", "10.0.0.9"}, ControlPlanePort: 6443},
	)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	old := memberEndpoint
	defer func() { memberEndpoint = old }()
	memberEndpoint = func(netip.Addr) string {
		cancel() // the caller's time runs out as the first address is dialled
		return c.closed
	}
	res, err := DiscoverLimited(ctx, c.p.Talosconfig(c.a.Endpoint, "", ""), "", c.a.Endpoint, "", 0)
	if err != nil || !res.Cut || len(res.Members) != 1 || res.Members[0].Answered || res.Members[0].Address != "10.0.0.1" {
		t.Fatalf("got %+v, %v; want one unanswered member at its first address and Cut", res, err)
	}
}

// TestProbeMemberDialsNothingAfterTheEnd: a context that has ended dials no address at all, and every
// address of a member that is dialled is dialled once.
func TestProbeMemberDialsNothingAfterTheEnd(t *testing.T) {
	c := newCluster(t)
	creds, _, err := credentials(c.p.Talosconfig(c.a.Endpoint, "", ""), "")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var dialled []string
	old := memberEndpoint
	defer func() { memberEndpoint = old }()
	memberEndpoint = func(a netip.Addr) string {
		mu.Lock()
		defer mu.Unlock()
		dialled = append(dialled, a.String())
		return c.closed
	}
	addrs := []netip.Addr{netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("10.0.0.8"), netip.MustParseAddr("10.0.0.9")}
	probeMember(t.Context(), creds, addrs, "n1", false)
	slices.Sort(dialled)
	if !slices.Equal(dialled, []string{"10.0.0.1", "10.0.0.8", "10.0.0.9"}) {
		t.Fatalf("control: a live context dialled %v, want each address once", dialled)
	}
	dialled = nil
	ended, stop := context.WithCancel(t.Context())
	stop()
	probeMember(ended, creds, addrs, "n1", false)
	if len(dialled) != 0 {
		t.Fatalf("an ended context dialled %v", dialled)
	}
}

// TestEnded: the caller's time is up when its context has ended or its deadline is within the tolerance,
// as a node's DeadlineExceeded can arrive before the caller's own timer has set ctx.Err().
func TestEnded(t *testing.T) {
	near := nearDeadline(t)
	far, cancelFar := context.WithTimeout(t.Context(), time.Hour)
	defer cancelFar()
	gone, cancelGone := context.WithCancel(t.Context())
	cancelGone()
	for name, c := range map[string]struct {
		ctx  context.Context
		want bool
	}{"no deadline": {t.Context(), false}, "far deadline": {far, false}, "deadline within the tolerance": {near, true}, "cancelled": {gone, true}} {
		if got := ended(c.ctx); got != c.want {
			t.Errorf("%s: ended is %t, want %t", name, got, c.want)
		}
	}
}

// nearCtx is a context whose deadline is a quarter of the tolerance away while its Err stays nil for as
// long as the test runs, so no pause of the runner can turn it into one that has ended: the state a node's
// DeadlineExceeded meets when it arrives before the caller's own timer.
type nearCtx struct {
	context.Context
	deadline time.Time
}

func (c nearCtx) Deadline() (time.Time, bool) { return c.deadline, true }

func nearDeadline(t *testing.T) context.Context {
	t.Helper()
	return nearCtx{t.Context(), time.Now().Add(deadlineTolerance / 4)}
}

// TestCutBy: a failed read is the caller's cut when the context has ended, or when it failed with a
// deadline or cancellation code while the deadline is within the tolerance. A node's own error is not,
// however near the deadline.
func TestCutBy(t *testing.T) {
	near := nearDeadline(t)
	far, cancelFar := context.WithTimeout(t.Context(), time.Hour)
	defer cancelFar()
	gone, cancelGone := context.WithCancel(t.Context())
	cancelGone()
	deadline, denied := status.Error(codes.DeadlineExceeded, "x"), status.Error(codes.PermissionDenied, "x")
	for name, c := range map[string]struct {
		ctx  context.Context
		err  error
		want bool
	}{
		"ended, any error":                  {gone, denied, true},
		"near, deadline code":               {near, deadline, true},
		"near, context deadline":            {near, context.DeadlineExceeded, true},
		"near, the node's own error":        {near, denied, false},
		"far, deadline code (a node's own)": {far, deadline, false},
		"no deadline, deadline code":        {t.Context(), deadline, false},
	} {
		if got := cutBy(c.ctx, c.err); got != c.want {
			t.Errorf("%s: cutBy is %t, want %t", name, got, c.want)
		}
	}
}

// TestDiscoverLimitedDialsWhileTheDeadlineIsNear: an address is still dialled when the deadline is near and
// has not passed; only a context that has ended stops the dialling.
func TestDiscoverLimitedDialsWhileTheDeadlineIsNear(t *testing.T) {
	c := newCluster(t)
	var dialled []string
	old := memberEndpoint
	defer func() { memberEndpoint = old }()
	memberEndpoint = func(a netip.Addr) string {
		dialled = append(dialled, a.String())
		return c.closed
	}
	creds, _, err := credentials(c.p.Talosconfig(c.a.Endpoint, "", ""), "")
	if err != nil {
		t.Fatal(err)
	}
	probeMember(nearDeadline(t), creds, []netip.Addr{netip.MustParseAddr("10.0.0.1")}, "n1", false)
	if !slices.Equal(dialled, []string{"10.0.0.1"}) {
		t.Fatalf("addresses dialled %v; want the address tried with 25 ms of the deadline left", dialled)
	}
}

// A cluster is supported when its contract is on the list of supported contracts and the linked
// machinery is not older than it (compilation.md §10.2). The server here is on v1.14, the one
// listed contract: an older machinery cannot render it, a newer one is a stand-in for the library
// after a bump and still renders it, and a machinery that records no version supports nothing.
func TestDiscoverSupportedContract(t *testing.T) {
	for name, tc := range map[string]struct {
		linked string
		want   bool
	}{
		"the linked machinery's own minor": {"v1.14.5", true},
		"a newer machinery":                {"v1.15.0", true},
		"a newer prerelease machinery":     {"v1.15.0-beta.1", true},
		"an older machinery":               {"v1.13.6", false},
		"no recorded machinery":            {"", false},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCluster(t)
			old := linkedMachinery
			linkedMachinery = func() string { return tc.linked }
			t.Cleanup(func() { linkedMachinery = old })
			got, err := c.discover(t)
			if err != nil {
				t.Fatal(err)
			}
			if got.Contract != "v1.14" || got.Supported != tc.want {
				t.Fatalf("contract %q supported %v against a server on v1.14 and machinery %q, want %v", got.Contract, got.Supported, tc.linked, tc.want)
			}
		})
	}
}

func TestPlatformMapping(t *testing.T) {
	for in, want := range map[string]string{
		"metal": "metal", "container": "container", "aws": "cloud", "gcp": "cloud", "hcloud": "cloud",
		"openstack": "cloud", "": "",
	} {
		if got := platform(in); got != want {
			t.Errorf("platform(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestContractOf(t *testing.T) {
	for in, want := range map[string]string{"v1.14.5": "v1.14", "v1.13.0-alpha.2": "v1.13", "v2.0.1": "v2.0", "": "", "1.14.5": "", "v1": ""} {
		if got := contractOf(in); got != want {
			t.Errorf("contractOf(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestDiscoverReadsOnly: the stand-in refuses writes and records no apply, and no request carries
// node routing metadata.
func TestDiscoverReadsOnly(t *testing.T) {
	c := newCluster(t)
	if _, err := c.discover(t); err != nil {
		t.Fatal(err)
	}
	for _, n := range []*talostest.Node{c.a, c.b} {
		if got := n.AppliedRequests(); len(got) != 0 {
			t.Errorf("%d apply requests reached a node", len(got))
		}
		for _, md := range n.Seen() {
			if len(md.Get("node")) > 0 || len(md.Get("nodes")) > 0 {
				t.Errorf("a request carries routing metadata: %v", md)
			}
		}
	}
	if len(c.a.Seen()) == 0 || len(c.b.Seen()) == 0 {
		t.Fatalf("control: requests reached a %d, b %d; both must be read", len(c.a.Seen()), len(c.b.Seen()))
	}
}

// TestDiscoverErrorsDoNotQuoteUpstream: a failed read, a bad endpoint and a bad talosconfig leave
// the talosconfig's key and the node's own error text out of the error.
func TestDiscoverErrorsDoNotQuoteUpstream(t *testing.T) {
	c := newCluster(t)
	c.a.Fail(talostest.MemberType, codes.PermissionDenied)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	tc := c.p.Talosconfig(c.a.Endpoint, "", "")
	for name, call := range map[string]func() error{
		"members refused": func() error { _, err := Discover(ctx, tc, "", c.a.Endpoint); return err },
		"bad endpoint":    func() error { _, err := Discover(ctx, tc, "", "not an endpoint"); return err },
		"bad talosconfig": func() error {
			_, err := Discover(ctx, bytes.ReplaceAll(tc, []byte("key:"), []byte("kex:")), "", c.a.Endpoint)
			return err
		},
	} {
		err := call()
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		for _, secret := range leaked(err.Error(), c.p) {
			t.Errorf("%s: the error quotes %.20q: %v", name, secret, err)
		}
	}
	if !strings.Contains(callErr(ctx, tc, c).Error(), "PermissionDenied") {
		t.Errorf("the refused read is not named by its code: %v", callErr(ctx, tc, c))
	}
}

func callErr(ctx context.Context, tc []byte, c *stand) error {
	_, err := Discover(ctx, tc, "", c.a.Endpoint)
	return err
}

// silent is a listener that accepts connections and says nothing: a TLS handshake with it waits for
// the caller's deadline.
func silent(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { conn.Close() })
		}
	}()
	return l
}

// shorten sets the member and start timeouts for the test.
func shorten(t *testing.T, member, start time.Duration) {
	t.Helper()
	oldMember, oldStart := memberTimeout, startTimeout
	memberTimeout, startTimeout = member, start
	t.Cleanup(func() { memberTimeout, startTimeout = oldMember, oldStart })
}

// route sends the addresses in by to their endpoints and every other address to the silent listener.
// The returned function is the addresses memberEndpoint was asked for so far, in order.
func route(t *testing.T, l net.Listener, by map[string]string) func() []string {
	t.Helper()
	old := memberEndpoint
	var mu sync.Mutex
	var tried []string
	memberEndpoint = func(a netip.Addr) string {
		mu.Lock()
		tried = append(tried, a.String())
		mu.Unlock()
		if e, ok := by[a.String()]; ok {
			return e
		}
		return l.Addr().String()
	}
	t.Cleanup(func() { memberEndpoint = old })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), tried...)
	}
}

// TestDiscoverBoundsEachAddress: every address of a member has its own deadline and the addresses are
// dialled together, so a member that lists three addresses that never answer is tried at each of them
// and holds the command for about one member timeout, not three. The upper bound is loose (three
// timeouts, where one after the other would be at least three) because a runner can be slow; the
// helper's 20 s caller budget is the only other limit.
func TestDiscoverBoundsEachAddress(t *testing.T) {
	c := newCluster(t)
	tried := route(t, silent(t), map[string]string{"10.0.0.1": c.a.Endpoint})
	shorten(t, 600*time.Millisecond, 20*time.Second)
	c.a.SetMembers(t,
		talostest.Member{NodeID: "n1", Hostname: "cp-1", Addresses: []string{"10.0.0.1"}, ControlPlanePort: 6443},
		talostest.Member{NodeID: "n3", Hostname: "w-2", Addresses: []string{"10.0.0.3", "10.0.0.4", "10.0.0.5"}},
	)
	start := time.Now()
	got, err := c.discover(t)
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < memberTimeout*9/10 || took >= 3*memberTimeout {
		t.Errorf("discovery took %v for one member with three silent addresses and a %v timeout; want about one timeout", took, memberTimeout)
	}
	got3 := tried()
	slices.Sort(got3)
	if want := []string{"10.0.0.1", "10.0.0.3", "10.0.0.4", "10.0.0.5"}; !slices.Equal(got3, want) {
		t.Errorf("addresses tried %v, want %v", got3, want)
	}
	if m := got.Members[1]; m.Answered || m.Uncertain || m.Address != "10.0.0.3" || len(m.Candidates) != 0 {
		t.Errorf("the silent member: %+v", m)
	}
}

// TestDiscoverTriesTheNextAddressAfterASilentOne: an address that never answers does not use up the
// time of another, which answers. The member lists a second address, so which is its own cannot be
// told from what answered: it is Uncertain, with both addresses and which answered. The timeout is long
// (1.5 s) so that a slow runner still finishes the answering address's three reads inside its own
// deadline.
func TestDiscoverTriesTheNextAddressAfterASilentOne(t *testing.T) {
	c := newCluster(t)
	tried := route(t, silent(t), map[string]string{"10.0.0.1": c.a.Endpoint, "10.0.0.2": c.b.Endpoint})
	shorten(t, 1500*time.Millisecond, 20*time.Second)
	c.a.SetMembers(t,
		talostest.Member{NodeID: "n1", Hostname: "cp-1", Addresses: []string{"10.0.0.1"}, ControlPlanePort: 6443},
		talostest.Member{NodeID: "n2", Hostname: "w-1", Addresses: []string{"10.0.0.9", "10.0.0.2"}},
	)
	got, err := c.discover(t)
	if err != nil {
		t.Fatal(err)
	}
	want := Member{NodeID: "n2", Hostname: "w-1", Address: "10.0.0.2", Role: "worker", Platform: "container", Answered: true,
		Uncertain: true, Candidates: []Candidate{{"10.0.0.9", false}, {"10.0.0.2", true}}}
	if m := got.Members[1]; !reflect.DeepEqual(m, want) {
		t.Errorf("a member whose first address is silent: %+v, want %+v", m, want)
	}
	got3 := tried()
	slices.Sort(got3)
	if w := []string{"10.0.0.1", "10.0.0.2", "10.0.0.9"}; !slices.Equal(got3, w) {
		t.Errorf("addresses tried %v, want %v", got3, w)
	}
}

// TestDiscoverBoundsTheStartReads: each of the three reads from the starting endpoint ends in an
// error of its own when it stalls, while the caller's own context (6 s) is still alive. The error
// names the read that stalled, so an earlier read that is merely slow does not pass for it. The test
// sets no limit on the time.
func TestDiscoverBoundsTheStartReads(t *testing.T) {
	for name, tc := range map[string]struct {
		stall func(c *stand, silent net.Listener) (endpoint string)
		want  string
	}{
		"version": {func(c *stand, l net.Listener) string { return l.Addr().String() }, "discover: version: DeadlineExceeded"},
		"cluster information": {func(c *stand, _ net.Listener) string {
			c.a.Stall(talostest.InfoType, true)
			return c.a.Endpoint
		}, "discover: reading the cluster information: DeadlineExceeded"},
		"member list": {func(c *stand, _ net.Listener) string {
			c.a.Stall(talostest.MemberType, true)
			return c.a.Endpoint
		}, "discover: listing the cluster members: DeadlineExceeded"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCluster(t)
			endpoint := tc.stall(c, silent(t))
			shorten(t, 400*time.Millisecond, 1500*time.Millisecond)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			_, err := Discover(ctx, c.p.Talosconfig(endpoint, "", ""), "", endpoint)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error %v, want %q", err, tc.want)
			}
			if ctx.Err() != nil {
				t.Errorf("the caller's context ended first (%v): the start deadline did not bound the read", ctx.Err())
			}
			for _, secret := range leaked(err.Error(), c.p) {
				t.Errorf("the error quotes %.20q: %v", secret, err)
			}
		})
	}
}

// TestDiscoverEmptyNodeIDIsNoAnswer: an entry of the member list with no NodeID, answered by a node
// that reports none, is not the same node: it is no answer, and nothing the node said is kept.
func TestDiscoverEmptyNodeIDIsNoAnswer(t *testing.T) {
	c := newCluster(t)
	c.b.SetNodeID(t, "")
	c.a.SetMembers(t,
		talostest.Member{NodeID: "n1", Hostname: "cp-1", Addresses: []string{"10.0.0.1"}, ControlPlanePort: 6443},
		talostest.Member{NodeID: "", Hostname: "w-x", Addresses: []string{"10.0.0.2"}},
	)
	got, err := c.discover(t)
	if err != nil {
		t.Fatal(err)
	}
	want := Member{Hostname: "w-x", Address: "10.0.0.2", Role: "worker"}
	for _, m := range got.Members { // the list is sorted by ID, so the empty one is not at a fixed place
		if m.Hostname == "w-x" {
			if !reflect.DeepEqual(m, want) {
				t.Errorf("a member with no node ID: %+v, want %+v", m, want)
			}
			return
		}
	}
	t.Fatalf("control: the member w-x is not listed: %+v", got.Members)
}

// TestDiscoverReadErrorsAreNoAnswer: a member whose SystemInformation or PlatformMetadata read fails
// with anything but a missing resource did not answer, and nothing it said is kept. A missing
// PlatformMetadata is the old node that reports no platform: it answered (the control).
func TestDiscoverReadErrorsAreNoAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		typ      resource.Type
		code     codes.Code
		answered bool
		platform string
		uuid     string
	}{
		"platform unavailable":       {talostest.PlatformMetadataType, codes.Unavailable, false, "", ""},
		"platform permission denied": {talostest.PlatformMetadataType, codes.PermissionDenied, false, "", ""},
		"system information failed":  {talostest.SystemInformationType, codes.Unavailable, false, "", ""},
		"platform missing (control)": {talostest.PlatformMetadataType, codes.NotFound, true, "", "11111111-2222-3333-4444-555555555555"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCluster(t)
			c.a.Fail(tc.typ, tc.code)
			got, err := c.discover(t)
			if err != nil {
				t.Fatal(err)
			}
			want := Member{NodeID: "n1", Hostname: "cp-1", Address: "10.0.0.1", Role: "controlplane", SMBIOSUUID: tc.uuid, Platform: tc.platform, Answered: tc.answered}
			if m := got.Members[0]; !reflect.DeepEqual(m, want) {
				t.Errorf("%+v, want %+v", m, want)
			}
		})
	}
}

// TestDiscoverRejectsAnotherNodesAnswer: an address that now answers as another node (it was reused)
// is no answer for the listed member: the listed NodeID stays, and the next address is tried.
func TestDiscoverRejectsAnotherNodesAnswer(t *testing.T) {
	c := newCluster(t)
	c.a.SetMembers(t,
		talostest.Member{NodeID: "n1", Hostname: "cp-1", Addresses: []string{"10.0.0.1"}, ControlPlanePort: 6443},
		talostest.Member{NodeID: "n2", Hostname: "w-1", Addresses: []string{"10.0.0.1", "10.0.0.2"}},
		talostest.Member{NodeID: "n9", Hostname: "w-9", Addresses: []string{"10.0.0.1"}},
	)
	got, err := c.discover(t)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []Member{
		// n1's one address is listed by two other members as well, so it is shared and n1 is asked about it.
		{NodeID: "n1", Hostname: "cp-1", Address: "10.0.0.1", Role: "controlplane", SMBIOSUUID: "11111111-2222-3333-4444-555555555555", Platform: "metal", Answered: true,
			Uncertain: true, Candidates: []Candidate{{Address: "10.0.0.1", Answered: true}}},
		{NodeID: "n2", Hostname: "w-1", Address: "10.0.0.2", Role: "worker", Platform: "container", Answered: true},
		{NodeID: "n9", Hostname: "w-9", Address: "10.0.0.1", Role: "worker"},
	} {
		if !reflect.DeepEqual(got.Members[i], want) {
			t.Errorf("member %d: %+v, want %+v", i, got.Members[i], want)
		}
	}
}

// TestDiscoverFillsAMemberOnlyAfterEveryRead: an address that answers the identity and then fails a
// later read leaves nothing of it in the member: Address is still the first listed.
func TestDiscoverFillsAMemberOnlyAfterEveryRead(t *testing.T) {
	c := newCluster(t)
	c.a.Fail(talostest.SystemInformationType, codes.Unavailable)
	c.a.SetMembers(t,
		talostest.Member{NodeID: "n1", Hostname: "cp-1", Addresses: []string{"10.0.0.3", "10.0.0.1"}, ControlPlanePort: 6443},
	)
	got, err := c.discover(t)
	if err != nil {
		t.Fatal(err)
	}
	want := Member{NodeID: "n1", Hostname: "cp-1", Address: "10.0.0.3", Role: "controlplane"}
	if m := got.Members[0]; !reflect.DeepEqual(m, want) {
		t.Errorf("%+v, want %+v", m, want)
	}
}

// leaked is the secrets and upstream words that msg quotes. The key is looked for as the PEM and
// as the base64 text that a talosconfig holds, because a talosconfig quoted whole carries only the
// second.
func leaked(msg string, p talostest.PKI) []string {
	var out []string
	for _, secret := range []string{string(p.KeyPEM), base64.StdEncoding.EncodeToString(p.KeyPEM), "stand-in", "not an endpoint"} {
		if strings.Contains(msg, secret) {
			out = append(out, secret)
		}
	}
	return out
}

// TestLeakCheckSeesTheEncodedKey is the control for TestDiscoverErrorsDoNotQuoteUpstream: an error
// that quotes the whole talosconfig, or only its encoded key, must be reported.
func TestLeakCheckSeesTheEncodedKey(t *testing.T) {
	p := talostest.NewPKI(t)
	whole := "not a talosconfig: " + string(p.Talosconfig("10.0.0.1:50000", "", ""))
	if len(leaked(whole, p)) == 0 {
		t.Error("an error that quotes the whole talosconfig is not reported")
	}
	if len(leaked("key "+base64.StdEncoding.EncodeToString(p.KeyPEM), p)) == 0 {
		t.Error("an error that quotes the encoded key is not reported")
	}
	if got := leaked("discover: version: Unavailable", p); len(got) != 0 {
		t.Errorf("a clean error is reported: %q", got)
	}
}

// TestMachineryVersion: the library the supported contracts are measured against is the linked
// machinery module's version. A module replacement hides the linked version in Replace, so nothing is
// supported then (the server's renderer refuses a replacement the same way).
func TestMachineryVersion(t *testing.T) {
	const path = "github.com/siderolabs/talos/pkg/machinery"
	for name, tc := range map[string]struct {
		deps []*debug.Module
		want string
	}{
		"plain":       {[]*debug.Module{{Path: path, Version: "v1.13.6"}}, "v1.13.6"},
		"replaced":    {[]*debug.Module{{Path: path, Version: "v1.13.6", Replace: &debug.Module{Path: "../machinery", Version: "v1.14.2"}}}, ""},
		"absent":      {[]*debug.Module{{Path: "example.org/other", Version: "v1.13.6"}}, ""},
		"no build id": {nil, ""},
	} {
		if got := machineryVersion(&debug.BuildInfo{Deps: tc.deps}); got != tc.want {
			t.Errorf("%s: machineryVersion = %q, want %q", name, got, tc.want)
		}
	}
	if got := machineryVersion(nil); got != "" {
		t.Errorf("no build information: %q", got)
	}
}
