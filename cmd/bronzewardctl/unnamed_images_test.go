package main

import (
	"slices"
	"strings"
	"testing"
)

// ginsys/bronzeward#1212: cluster show names the machines that leave a Kubernetes image to the
// default of their Talos.
func TestClusterShowUnnamedImages(t *testing.T) {
	const path = "/api/v1/clusters/" + clusterA + "/unnamed-images"
	for _, c := range []struct {
		name, answer string
		revision     int
		args, says   []string
		silent       bool // nothing beside the table
		unasked      bool
	}{
		{name: "unnamed and unreadable", revision: 75,
			answer: `{"unnamed":[{"id":"mch_a","name":"web-1","images":["kubelet","proxy"]},{"id":"mch_b","name":null,"images":["scheduler"]}],` +
				`"unreadable":[{"id":"mch_c","name":"db-1"}]}`,
			says: []string{"mch_a (web-1): kubelet, proxy", "mch_b: scheduler", "Before you upgrade",
				"Bronzeward cannot show the configuration of mch_c (db-1). Check on each machine that its configuration names its Kubernetes images"}},
		{name: "machines share a line and a sentence", revision: 75,
			answer: `{"unnamed":[{"id":"mch_a","name":"web-1","images":["kubelet","proxy"]},{"id":"mch_b","name":"web-2","images":["kubelet","proxy"]}],` +
				`"unreadable":[{"id":"mch_c","name":"db-1"},{"id":"mch_d","name":null},{"id":"mch_e","name":"db-3"}]}`,
			says: []string{"  mch_a (web-1) and mch_b (web-2): kubelet, proxy\n",
				"\nBronzeward cannot show the configuration of mch_c (db-1), mch_d and mch_e (db-3). Check on each machine that its " +
					"configuration names its Kubernetes images before you upgrade its Talos.\n"}},
		{name: "none", revision: 75, answer: `{"unnamed":[],"unreadable":[]}`, silent: true},
		{name: "a name that is no name", revision: 75,
			answer: `{"unnamed":[{"id":"mch_a","name":"web\u001b[31m","images":["proxy"]}],"unreadable":[]}`,
			says:   []string{": proxy"}},
		{name: "a failed read", revision: 75, says: []string{"Which machines leave a Kubernetes image unnamed could not be read: "}},
		{name: "an earlier server", revision: 74, silent: true, unasked: true},
		{name: "json", revision: 75, args: []string{"-o", "json"}, silent: true, unasked: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			setServerFacts(t, c.revision, nil)
			answers := clusterAnswers()
			if c.answer != "" {
				answers["GET "+path] = c.answer
			}
			seen := recoveryServer(t, answers, "")
			code, out, errOut := runDrift(t, append([]string{"cluster", "show", "alpha"}, c.args...)...)
			if code != 0 || !strings.Contains(out, "alpha") {
				t.Fatalf("exit %d, out %q, stderr %q; want the cluster and exit 0", code, out, errOut)
			}
			for _, want := range c.says {
				if !strings.Contains(out, want) {
					t.Errorf("out %q does not say %q", out, want)
				}
			}
			if c.silent && (strings.Contains(out, "unnamed") || strings.Contains(out, "Talos:")) {
				t.Errorf("out %q says something of images", out)
			}
			if strings.Contains(out, "\x1b") {
				t.Errorf("out %q holds an escape", out)
			}
			if got := slices.Contains(seen(), "GET "+path); got == c.unasked {
				t.Errorf("asked %v of %v", got, seen())
			}
		})
	}
}
