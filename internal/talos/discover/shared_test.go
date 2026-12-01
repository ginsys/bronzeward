package discover

import (
	"reflect"
	"testing"

	"github.com/ginsys/bronzeward/internal/talos/talostest"
)

// A shared address, such as a virtual IP, is listed by the member that holds it beside its own, and
// answers as that member while it holds it. The member is recorded at its own address, whichever of
// the two the list gives first; where the walk cannot tell, it says so and lists every address
// (ginsys/bronzeward#1356).

const (
	vip     = "10.0.0.7" // the shared address; it reaches n1 while n1 holds it
	own     = "10.0.0.1" // n1's own address
	another = "10.0.0.2" // n2's own address
)

// shareStand is the stand with the control-plane member n1 listing addresses, the worker n2 listing
// its own, and each of n1's addresses in by reaching n1.
func shareStand(t *testing.T, endpoint *talostest.Endpoint, n1, n2 []string, extra map[string]string) *stand {
	t.Helper()
	c := newCluster(t)
	by := map[string]string{own: c.a.Endpoint, vip: c.a.Endpoint, another: c.b.Endpoint, "10.0.0.3": c.closed}
	for k, v := range extra {
		by[k] = v
	}
	route(t, silent(t), by)
	if endpoint != nil {
		c.a.SetKubePrismEndpoints(t, *endpoint)
	}
	c.a.SetMembers(t,
		talostest.Member{NodeID: "n1", Hostname: "cp-1", Addresses: n1, ControlPlanePort: 6443},
		talostest.Member{NodeID: "n2", Hostname: "w-1", Addresses: n2},
	)
	return c
}

func TestDiscoverTellsTheOwnAddressFromTheClusterEndpoint(t *testing.T) {
	for name, list := range map[string][]string{"the shared address first": {vip, own}, "the own address first": {own, vip}} {
		t.Run(name, func(t *testing.T) {
			c := shareStand(t, &talostest.Endpoint{Host: vip, Port: 6443}, list, []string{another}, nil)
			got, err := c.discover(t)
			if err != nil {
				t.Fatal(err)
			}
			want := Member{NodeID: "n1", Hostname: "cp-1", Address: own, Role: "controlplane", Platform: "metal", Answered: true,
				SMBIOSUUID: "11111111-2222-3333-4444-555555555555"}
			if m := got.Members[0]; !reflect.DeepEqual(m, want) {
				t.Errorf("%+v, want %+v", m, want)
			}
			if got.KubernetesEndpoint != "https://"+vip+":6443" {
				t.Errorf("the Kubernetes endpoint is %q, want the one the member reports", got.KubernetesEndpoint)
			}
		})
	}
}

// An address that two members list is shared, whatever the cluster's endpoint says: here the endpoint is
// a name, which the walk does not resolve.
func TestDiscoverAnAddressTwoMembersListIsShared(t *testing.T) {
	c := shareStand(t, &talostest.Endpoint{Host: "vip.example.net", Port: 6443}, []string{own, vip}, []string{another, vip}, nil)
	got, err := c.discover(t)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{own, another} {
		if m := got.Members[i]; m.Address != want || m.Uncertain || m.Candidates != nil || !m.Answered {
			t.Errorf("member %d: %+v, want its own address %s, not uncertain", i, m, want)
		}
	}
}

// Where the own address cannot be told from the shared one, the member is Uncertain and every listed
// address comes with whether it answered; the suggestion is the first answering address that is not
// known to be shared.
func TestDiscoverSaysWhenItCannotTell(t *testing.T) {
	for name, tc := range map[string]struct {
		endpoint *talostest.Endpoint
		list     []string
		address  string
		want     []Candidate
	}{
		"a name for the cluster endpoint": {&talostest.Endpoint{Host: "vip.example.net", Port: 6443}, []string{vip, own}, vip,
			[]Candidate{{vip, true}, {own, true}}},
		"a name, the other order": {&talostest.Endpoint{Host: "vip.example.net", Port: 6443}, []string{own, vip}, own,
			[]Candidate{{own, true}, {vip, true}}},
		"no endpoint reported": {nil, []string{vip, own}, vip, []Candidate{{vip, true}, {own, true}}},
		// Two addresses of n1 that answer as n1 and that no one shares: nothing says which is the one.
		"two addresses that are not shared": {&talostest.Endpoint{Host: vip, Port: 6443}, []string{own, "10.0.0.5"}, own,
			[]Candidate{{own, true}, {"10.0.0.5", true}}},
	} {
		t.Run(name, func(t *testing.T) {
			c := shareStand(t, tc.endpoint, tc.list, []string{another}, map[string]string{"10.0.0.5": ""})
			if name == "two addresses that are not shared" {
				route(t, silent(t), map[string]string{own: c.a.Endpoint, "10.0.0.5": c.a.Endpoint, another: c.b.Endpoint})
			}
			got, err := c.discover(t)
			if err != nil {
				t.Fatal(err)
			}
			m := got.Members[0]
			if !m.Uncertain || m.Address != tc.address || !m.Answered || !reflect.DeepEqual(m.Candidates, tc.want) {
				t.Errorf("%+v, want Uncertain at %s with %+v", m, tc.address, tc.want)
			}
			if w := got.Members[1]; w.Uncertain || w.Address != another || w.Candidates != nil {
				t.Errorf("the worker listing one address: %+v", w)
			}
		})
	}
}

// Only the shared address answers: the own one is silent, so nothing says which of the two is the
// member's own, and the member is Uncertain with the shared address as the suggestion.
func TestDiscoverOnlyTheSharedAddressAnswers(t *testing.T) {
	c := shareStand(t, &talostest.Endpoint{Host: vip, Port: 6443}, []string{vip, "10.0.0.3"}, []string{another}, nil)
	got, err := c.discover(t)
	if err != nil {
		t.Fatal(err)
	}
	m := got.Members[0]
	want := []Candidate{{vip, true}, {"10.0.0.3", false}}
	if !m.Uncertain || m.Address != vip || !m.Answered || !reflect.DeepEqual(m.Candidates, want) {
		t.Errorf("%+v, want Uncertain at the shared address with %+v", m, want)
	}
}

// The control: a member that lists one address, which is also the cluster's endpoint (a cluster of one
// control plane), is told apart, not asked about.
func TestDiscoverASingleAddressIsTheMembers(t *testing.T) {
	c := shareStand(t, &talostest.Endpoint{Host: own, Port: 6443}, []string{own}, []string{another}, nil)
	got, err := c.discover(t)
	if err != nil {
		t.Fatal(err)
	}
	if m := got.Members[0]; m.Address != own || m.Uncertain || m.Candidates != nil || !m.Answered {
		t.Errorf("%+v, want the single listed address, not uncertain", m)
	}
}

// A single listed address that another member also lists is not the control: it may be the shared
// address, so the member is Uncertain with that one address to confirm (red when a single address is
// always taken as the member's own).
func TestDiscoverASingleAddressAnotherMemberListsIsAChoice(t *testing.T) {
	c := shareStand(t, &talostest.Endpoint{Host: vip, Port: 6443}, []string{vip}, []string{another, vip}, nil)
	got, err := c.discover(t)
	if err != nil {
		t.Fatal(err)
	}
	m := got.Members[0]
	if want := []Candidate{{vip, true}}; !m.Uncertain || m.Address != vip || !reflect.DeepEqual(m.Candidates, want) {
		t.Errorf("%+v, want Uncertain with %+v", m, want)
	}
}

// One address is one address however it is written or repeated: an IPv4 address spelled as an IPv4-mapped
// IPv6 one, and one listed twice, are each a single listed address, never two to choose between, and the
// address the member is recorded at is the plain IPv4 form.
func TestDiscoverAnAddressIsOneWhateverItsSpelling(t *testing.T) {
	for name, list := range map[string][]string{"mapped": {own, "::ffff:" + own}, "repeated": {own, own}} {
		t.Run(name, func(t *testing.T) {
			c := shareStand(t, nil, list, []string{another}, nil)
			got, err := c.discover(t)
			if err != nil {
				t.Fatal(err)
			}
			if m := got.Members[0]; m.Address != own || m.Uncertain || m.Candidates != nil || !m.Answered {
				t.Errorf("%+v, want %s once, not uncertain", m, own)
			}
		})
	}
}

// A mapped spelling of a shared address is the shared address: n2 lists the plain one, n1 the mapped one
// beside its own, so n1's own address is told apart (red when the spellings count as two addresses).
func TestDiscoverAMappedSpellingOfASharedAddressIsShared(t *testing.T) {
	c := shareStand(t, nil, []string{"::ffff:" + vip, own}, []string{another, vip}, nil)
	got, err := c.discover(t)
	if err != nil {
		t.Fatal(err)
	}
	if m := got.Members[0]; m.Address != own || m.Uncertain || m.Candidates != nil || !m.Answered {
		t.Errorf("%+v, want %s, not uncertain", m, own)
	}
}

// A repeated address is probed once, so each answer stays with its own address: the silent address is
// never read as answering, and no index runs past the distinct list (red when the member list is probed
// as listed and settled as distinct: the result is wrong, and for the second list the walk panics).
func TestDiscoverARepeatedAddressKeepsEachAnswerWithItsAddress(t *testing.T) {
	const silentAddr = "10.0.0.3" // routed to a port with no listener
	for name, tc := range map[string]struct {
		list []string
		want []Candidate
	}{
		"repeated first":  {[]string{vip, vip, silentAddr}, []Candidate{{vip, true}, {silentAddr, false}}},
		"repeated silent": {[]string{silentAddr, silentAddr, vip}, []Candidate{{silentAddr, false}, {vip, true}}},
	} {
		t.Run(name, func(t *testing.T) {
			c := shareStand(t, nil, tc.list, []string{another}, nil)
			got, err := c.discover(t)
			if err != nil {
				t.Fatal(err)
			}
			if m := got.Members[0]; !m.Uncertain || m.Address != vip || !m.Answered || !reflect.DeepEqual(m.Candidates, tc.want) {
				t.Errorf("%+v, want Uncertain at %s with %+v", m, vip, tc.want)
			}
		})
	}
}

// With two control-plane members the cluster's endpoint is a virtual IP and not a member's own address, so
// a member that lists only that address is asked, as the one control-plane control (a single node whose own
// address is the endpoint) is not.
func TestDiscoverASingleAddressThatIsTheEndpointOfTwoControlPlanesIsAChoice(t *testing.T) {
	c := newCluster(t)
	route(t, silent(t), map[string]string{own: c.a.Endpoint, vip: c.a.Endpoint, another: c.b.Endpoint})
	for _, n := range []*talostest.Node{c.a, c.b} {
		n.SetKubePrismEndpoints(t, talostest.Endpoint{Host: vip, Port: 6443})
	}
	c.a.SetMembers(t,
		talostest.Member{NodeID: "n1", Hostname: "cp-1", Addresses: []string{vip}, ControlPlanePort: 6443},
		talostest.Member{NodeID: "n2", Hostname: "cp-2", Addresses: []string{another}, ControlPlanePort: 6443},
	)
	got, err := c.discover(t)
	if err != nil {
		t.Fatal(err)
	}
	if m := got.Members[0]; !m.Uncertain || m.Address != vip || !reflect.DeepEqual(m.Candidates, []Candidate{{vip, true}}) {
		t.Errorf("%+v, want Uncertain at %s with the one address", m, vip)
	}
	if m := got.Members[1]; m.Address != another || m.Uncertain {
		t.Errorf("%+v, want %s, not uncertain", m, another)
	}
}
