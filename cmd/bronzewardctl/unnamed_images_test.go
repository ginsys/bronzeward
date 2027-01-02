package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

// firstWrite keeps what is written and, at the first write, whether the images were asked for by then: a
// read that hangs must find the cluster printed already.
type firstWrite struct {
	b     bytes.Buffer
	asked func() bool
	late  bool
}

func (w *firstWrite) Write(p []byte) (int, error) {
	if w.b.Len() == 0 {
		w.late = w.asked()
	}
	return w.b.Write(p)
}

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
		moves        bool // the epoch moves when the images are read
	}{
		{name: "unnamed and unreadable", revision: 76,
			answer: `{"unnamed":[{"id":"mch_a","name":"web-1","images":["kubelet","proxy"]},{"id":"mch_b","name":null,"images":["scheduler"]}],` +
				`"unreadable":[{"id":"mch_c","name":"db-1"}]}`,
			says: []string{"mch_a (web-1): kubelet, proxy", "mch_b: scheduler", "Before you upgrade", "adopt a machine that was only imported first",
				"Bronzeward cannot tell which Kubernetes images the configuration of mch_c (db-1) names. Check on each machine"}},
		{name: "machines share a line and a sentence", revision: 76,
			answer: `{"unnamed":[{"id":"mch_a","name":"web-1","images":["kubelet","proxy"]},{"id":"mch_b","name":"web-2","images":["kubelet","proxy"]}],` +
				`"unreadable":[{"id":"mch_c","name":"db-1"},{"id":"mch_d","name":null},{"id":"mch_e","name":"db-3"}]}`,
			says: []string{"  mch_a (web-1) and mch_b (web-2): kubelet, proxy\n",
				"\nBronzeward cannot tell which Kubernetes images the configuration of mch_c (db-1), mch_d and mch_e (db-3) names. " +
					"Check on each machine that its configuration names them before you upgrade its Talos.\n"}},
		{name: "none", revision: 76, answer: `{"unnamed":[],"unreadable":[]}`, silent: true},
		{name: "a name that is no name", revision: 76,
			answer: `{"unnamed":[{"id":"mch_a","name":"web\u001b[31m","images":["proxy"]}],"unreadable":[]}`,
			says:   []string{": proxy"}},
		{name: "a failed read", revision: 76, says: []string{"Which machines leave a Kubernetes image unnamed could not be read: "}},
		{name: "an answer without its lists", revision: 76, answer: `{}`,
			says: []string{"Which machines leave a Kubernetes image unnamed could not be read: "}},
		{name: "an answer with one list", revision: 76, answer: `{"unnamed":[]}`,
			says: []string{"Which machines leave a Kubernetes image unnamed could not be read: "}},
		{name: "a null entry among the unnamed", revision: 76, answer: `{"unnamed":[null],"unreadable":[]}`,
			says: []string{"Which machines leave a Kubernetes image unnamed could not be read: "}},
		{name: "a null entry among the unreadable", revision: 76, answer: `{"unnamed":[],"unreadable":[null]}`,
			says: []string{"Which machines leave a Kubernetes image unnamed could not be read: "}},
		{name: "an image that is no name", revision: 76,
			answer: `{"unnamed":[{"id":"mch_a","name":"web-1","images":[null]}],"unreadable":[]}`,
			says:   []string{"Which machines leave a Kubernetes image unnamed could not be read: "}},
		{name: "an empty image name", revision: 76,
			answer: `{"unnamed":[{"id":"mch_a","name":"web-1","images":[""]}],"unreadable":[]}`,
			says:   []string{"Which machines leave a Kubernetes image unnamed could not be read: "}},
		{name: "an unnamed machine with no component", revision: 76,
			answer: `{"unnamed":[{"id":"mch_a","name":"web-1","images":[]}],"unreadable":[]}`,
			says:   []string{"Which machines leave a Kubernetes image unnamed could not be read: "}},
		{name: "an empty machine id", revision: 76,
			answer: `{"unnamed":[{"id":"","name":"web-1","images":["proxy"]}],"unreadable":[]}`,
			says:   []string{"Which machines leave a Kubernetes image unnamed could not be read: "}},
		{name: "the epoch moved at this read", revision: 76, answer: `{"unnamed":[],"unreadable":[]}`, moves: true,
			says: []string{"Which machines leave a Kubernetes image unnamed could not be read: the epoch moved"}},
		{name: "an earlier server", revision: 75, silent: true, unasked: true},
		{name: "json", revision: 76, args: []string{"-o", "json"}, silent: true, unasked: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var epochs map[string]string
			if c.moves {
				epochs = map[string]string{path: "e-moved"}
			}
			setServerFacts(t, c.revision, epochs)
			answers := clusterAnswers()
			if c.answer != "" {
				answers["GET "+path] = c.answer
			}
			seen := recoveryServer(t, answers, "")
			var errb bytes.Buffer
			stdout := &firstWrite{asked: func() bool { return slices.Contains(seen(), "GET "+path) }}
			code := run(append([]string{"cluster", "show", "alpha"}, c.args...), stdout, &errb)
			out, errOut := stdout.b.String(), errb.String()
			if code != 0 || !strings.Contains(out, "alpha") {
				t.Fatalf("exit %d, out %q, stderr %q; want the cluster and exit 0", code, out, errOut)
			}
			if stdout.late {
				t.Errorf("the cluster was printed only after the images were asked for")
			}
			for _, want := range c.says {
				if !strings.Contains(out, want) {
					t.Errorf("out %q does not say %q", out, want)
				}
			}
			if c.silent {
				// The table alone, as a server without the route gives it.
				asked := slices.Contains(seen(), "GET "+path)
				setServerFacts(t, 75, nil)
				_, table, _ := runDrift(t, append([]string{"cluster", "show", "alpha"}, c.args...)...)
				if out != table {
					t.Errorf("out %q, want the table alone %q", out, table)
				}
				if asked == c.unasked {
					t.Errorf("asked %t", asked)
				}
				return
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
