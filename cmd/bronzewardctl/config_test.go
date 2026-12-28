package main

import (
	"slices"
	"strings"
	"testing"
)

// configServer answers the two reads of a configuration and serves the revision.
func configServer(t *testing.T, revision int, answer string) {
	t.Helper()
	setServerFacts(t, revision, nil)
	answers := clusterAnswers()
	answers["GET /api/v1/clusters/"+clusterA+"/configuration"] = answer
	recoveryServer(t, answers, "")
	resetPosted()
}

const (
	sideWide  = `"place":"all","own":false,"fragment":"wide","revision":"frv_a","layer":"global"`
	sideRole  = `"place":"role","own":false,"fragment":"pool","revision":"frv_b","layer":"role","profile":"workers"`
	sideOwn   = `"place":"machine","own":true,"revision":"ibr_a"`
	maxPods   = `"document":"","pointer":"/machine/kubelet/extraConfig/maxPods"`
	tierLabel = `"document":"KubeNodeConfig","pointer":"/labels/tier"`
	machineA  = `"machine":{"id":"mch_a","name":"web-1","role":"worker"}`
	notAll    = "A machine's own settings are not read here, and can give another value. What one machine gets: --machine <machine>.\n"
)

// machineAnswer is an answer about one machine, with more members in extra.
func machineAnswer(settings string, extra ...string) string {
	m := map[string]string{"ownText": `"read"`, "ownTextNotRead": "false", "readable": "true", "reason": "null", "at": "[]", "compared": "true", "twoForms": "[]",
		"refused": "[]", "release": `{"id":"rel_a","sameTexts":true}`, "hostname": "null"}
	for i := 0; i < len(extra); i += 2 {
		m[extra[i]] = extra[i+1]
	}
	out := machineA
	for k, v := range m {
		out += `,"` + k + `":` + v
	}
	return "{" + out + `,"settings":[` + settings + "]}"
}

func placeAnswer(place, machines, settings, more string) string {
	return `{"place":"` + place + `","machines":[` + machines + `],"withoutRole":[],"ownTextNotRead":true,"compared":false,"settings":[` + settings + "]," + more + "}"
}

const placeRead = `"readable":true,"reason":null,"notRead":[],"refused":[]`

// TestConfigShow: each sentence of an answer, and its table, on made-up answers. The output is pinned whole.
func TestConfigShow(t *testing.T) {
	const top = "Configuration of machine mch_a (web-1), worker, in cluster alpha.\n"
	two := `{"id":"mch_a","name":"web-1","role":"worker"},{"id":"mch_b","name":null,"role":"worker"}`
	long := strings.Repeat("x", 60)
	again := func(rest string) string {
		return "A long value is cut (...), and many names are only counted. The whole answer: bronzewardctl --context 'lab' -o yaml config show '" + clusterA + "' " + rest + "\n"
	}
	for _, c := range []struct{ name, flags, answer, want string }{
		{"what wins, a secret, a setting taken out and a long value", "--machine web-1", machineAnswer(
			`{` + maxPods + `,"value":"200","decidedBy":"place","from":{` + sideOwn + `,` + maxPods + `,"value":"200"},"beats":[{` + sideRole + `,` + maxPods + `,"value":"110"}]},` +
				`{` + tierLabel + `,"deleted":true,"decidedBy":"place","from":{` + sideRole + `,"document":"KubeNodeConfig","pointer":"/labels","deleted":true},"beats":[{` + sideWide + `,` + tierLabel + `,"deleted":true}]},` +
				`{"document":"","pointer":"/machine/token","secret":true,"decidedBy":"place","from":{` + sideOwn + `,"document":"","pointer":"/machine/token","secret":true}},` +
				`{"document":"","pointer":"/machine/files","value":"- path: /etc/a\n  op: create\n","decidedBy":"place","from":{` + sideOwn + `,"document":"","pointer":"/machine/files"},"beats":[{` + sideWide + `,"document":"","pointer":"/machine/files","value":"` + long + `"}]},` +
				`{"document":"","pointer":"/machine/ca","value":"|-\n  first line\n  second line","decidedBy":"place","from":{` + sideOwn + `,"document":"","pointer":"/machine/ca"}}`),
			top + again("--machine 'mch_a'") + `
DOCUMENT        SETTING                               VALUE                    FROM                                                             BEATS
v1alpha1        /machine/kubelet/extraConfig/maxPods  200                      its own settings                                                 workers, fragment pool of profile workers: 110
KubeNodeConfig  /labels/tier                          left out here            workers, fragment pool of profile workers at KubeNodeConfig /labels  all machines, fragment wide leaves it out
v1alpha1        /machine/token                        secret, kept in OpenBao  its own settings                                                 -
v1alpha1        /machine/files                        - path: /etc/a...        its own settings                                                 all machines, fragment wide: ` + long[:48] + `...
v1alpha1        /machine/ca                           first line...            its own settings                                                 -
`},
		{"decided by order, put together, two forms, another release", "--machine mch_a", machineAnswer(
			`{`+maxPods+`,"value":"110","decidedBy":"order","from":{`+sideRole+`,`+maxPods+`,"value":"110"},"beats":[{`+sideWide+`,`+maxPods+`,"value":"90"}]},`+
				`{"document":"","pointer":"/machine/certSANs","value":"[a, b]","decidedBy":"together","sides":[{`+sideOwn+`,"document":"","pointer":"/machine/certSANs","value":"[a]"},{`+sideWide+`,"document":"","pointer":"/machine/certSANs","value":"[b]"}]}`,
			"hostname", `"web-1"`, "release", `{"id":"rel_a","sameTexts":false}`, "twoForms", `[{"old":"/machine/time","kind":"TimeSyncConfig","oldIn":[{`+sideOwn+`}],"newerIn":[{`+sideWide+`}]}]`),
			top + `This machine runs release rel_a, which was made from other revisions than these. It may run something else than the table shows.
Decided by the order in which the texts are put together today, not by their place: v1alpha1 /machine/kubelet/extraConfig/maxPods.
Put together by Talos from more than one text: v1alpha1 /machine/certSANs.
/machine/time stands in two forms: the old field, in its own settings, and the document TimeSyncConfig, in all machines, fragment wide.
No text gives a host name. A release made now fills in the machine's name: web-1.

DOCUMENT  SETTING                               VALUE   FROM                                                      BEATS
v1alpha1  /machine/kubelet/extraConfig/maxPods  110     workers, fragment pool of profile workers                 all machines, fragment wide: 90
v1alpha1  /machine/certSANs                     [a, b]  its own settings: [a]; all machines, fragment wide: [b]  -
`},
		{"a caller who may not read the machine's own settings", "--machine mch_a", machineAnswer(
			`{`+maxPods+`,"decidedBy":"withheld","sides":[{`+sideOwn+`,`+maxPods+`,"withheld":true},{`+sideWide+`,`+maxPods+`,"value":"90"}]}`,
			"ownText", `"keys"`, "ownTextNotRead", "true", "readable", "null", "at", "null", "twoForms", "null", "compared", "false"),
			top + `You may not read this machine's own settings. Only those that its release shows are named below.
They can give more settings than are named below, and other values than the fragments give.
Not checked, since that needs its own settings: whether these texts give what the machine gets.

DOCUMENT  SETTING                               VALUE             FROM                                               BEATS
v1alpha1  /machine/kubelet/extraConfig/maxPods  not shown to you  its own settings; all machines, fragment wide: 90  -
`},
		{"a hidden copy and no table", "--machine mch_a", machineAnswer("", "ownText", `"hidden"`, "ownTextNotRead", "true", "readable", "null", "at", "null", "twoForms", "null",
			"release", "null", "refused", `[{"cause":"no-revision","fragment":"lost","layer":"site"},{"cause":"pin-moved","fragment":"pool","profile":"workers"}]`),
			top + `No release is applied to this machine yet.
You may not read this machine's own settings: a warden hid them. None is named below.
They can give more settings than are named below, and other values than the fragments give.
Not checked, since that needs its own settings: whether these texts give what the machine gets.
Not complete, and a publication would refuse it: fragment lost is selected and has no revision.
Not complete, and a publication would refuse it: fragment pool has a newer revision than the one in profile workers.
No setting is named.
`},
		{"a machine that cannot be read", "--machine mch_a", machineAnswer("", "readable", "false", "reason", `"differs"`, "at", `[{`+maxPods+`},{`+tierLabel+`}]`, "twoForms", "null"),
			top + `This machine cannot be read setting by setting: read by place, its texts would give another configuration than today.
This is about: v1alpha1 /machine/kubelet/extraConfig/maxPods, KubeNodeConfig /labels/tier.
`},
		{"a place whose machines differ", "", placeAnswer("all", two,
			`{`+tierLabel+`,"value":"a","decidedBy":"place","from":{`+sideWide+`,`+tierLabel+`,"value":"a"},"machines":["mch_a"],"overriddenBy":[{`+sideRole+`,`+tierLabel+`,"value":"c","machines":["mch_a"]}]},`+
				`{`+tierLabel+`,"decidedBy":"undecided","sides":[{`+sideWide+`,`+tierLabel+`,"value":"a"},{`+strings.Replace(sideWide, "wide", "other", 1)+`,`+tierLabel+`,"value":"b"}],"machines":["mch_b"],"overriddenBy":[]}`, placeRead),
			"Configuration of all machines of cluster alpha: 2 machines.\n" + notAll + `
DOCUMENT        SETTING       VALUE             FROM                                                         BEATS  MACHINES  SET OTHERWISE BY
KubeNodeConfig  /labels/tier  a                 all machines, fragment wide                                  -      web-1     workers, fragment pool of profile workers: c (web-1)
KubeNodeConfig  /labels/tier  not decided here  all machines, fragment wide: a; all machines, fragment other: b  -      mch_b     -
`},
		{"a place that beats a wider one", "--place worker", placeAnswer("worker", two,
			`{`+tierLabel+`,"value":"c","decidedBy":"place","from":{`+sideRole+`,`+tierLabel+`,"value":"c"},"beats":[{`+sideWide+`,`+tierLabel+`,"value":"a"}],"machines":["mch_a","mch_b"],"overriddenBy":[]}`, placeRead),
			"Configuration of the workers of cluster alpha: 2 machines.\n" + notAll + `
DOCUMENT        SETTING       VALUE  FROM                                       BEATS
KubeNodeConfig  /labels/tier  c      workers, fragment pool of profile workers  all machines, fragment wide: a
`},
		{"a place with no fragment", "--place controlplane", placeAnswer("controlplane", `{"id":"mch_a","name":"web-1","role":"controlplane"}`, "",
			strings.Replace(placeRead, `"refused":[]`, `"refused":[{"cause":"two-revisions","fragment":"pool","machines":["mch_a"]}]`, 1)),
			"Configuration of the control planes of cluster alpha: 1 machine.\n" + notAll +
				"Not complete, and a publication would refuse it: fragment pool is there in two revisions (web-1).\nNo fragment gives a setting here.\n"},
		{"a place that cannot be read", "--place all", strings.Replace(placeAnswer("all", two, "", `"readable":false,"reason":"not-settings","refused":[],"notRead":[`+
			`{"fragments":[{"fragment":"odd","layer":"site","revision":"frv_o"}],"machines":["mch_a"]},`+
			`{"fragments":[{"fragment":"v1","layer":"site","revision":"frv_1"},{"fragment":"v2","layer":"role","revision":"frv_2"}],"machines":["mch_a","mch_b"]}]`),
			`"withoutRole":[]`, `"withoutRole":[{"id":"mch_n","name":"new","role":null}]`, 1),
			"Configuration of all machines of cluster alpha: 2 machines.\nLeft out, since no role is recorded for them: new.\n" + notAll + `What stands here cannot be read setting by setting: a text cannot be read as settings.
Not to be read: fragment odd (layer site, frv_o), at web-1.
Not to be read together: fragments v1 (layer site, frv_1) and v2 (layer role, frv_2), at web-1, mch_b.
`},
	} {
		t.Run(c.name, func(t *testing.T) {
			configServer(t, 56, c.answer)
			code, out, errOut := runDrift(t, append([]string{"config", "show", "alpha"}, strings.Fields(c.flags)...)...)
			if code != 0 || strings.Join(strings.Fields(out), " ") != strings.Join(strings.Fields(c.want), " ") || strings.Count(out, "\n") != strings.Count(c.want, "\n") {
				t.Errorf("exit %d, stderr %q, got\n%s\nwant\n%s", code, errOut, out, c.want)
			}
			query := "?place=" + strings.TrimPrefix(c.flags, "--place ")
			if c.flags == "" {
				query = "?place=all"
			} else if strings.HasPrefix(c.flags, "--machine") {
				query = "?machine=mch_a"
			}
			if want := "GET /api/v1/clusters/" + clusterA + "/configuration" + query; !slices.Contains(uris(), want) {
				t.Errorf("sent %v; want %s", uris(), want)
			}
		})
	}
}

// TestConfigShowMany: many machines and many other values are counted, and the line above the table says where they stand.
func TestConfigShowMany(t *testing.T) {
	var machines, over []string
	for _, n := range strings.Fields("a b c d e f") {
		machines = append(machines, `{"id":"mch_`+n+`","name":"n`+n+`","role":"worker"}`)
		over = append(over, `{"place":"machine","own":false,"fragment":"own-`+n+`","revision":"frv_`+n+`","layer":"override",`+tierLabel+`,"value":"`+n+`","machines":["mch_`+n+`"]}`)
	}
	for _, c := range []struct{ machines, over, want string }{
		{`"mch_a","mch_b","mch_c","mch_d","mch_e"`, "", "  5 machines\n"},
		{`"mch_a"`, strings.Join(over, ","), "  6 fragments\n"},
	} {
		configServer(t, 56, placeAnswer("all", strings.Join(machines, ","), `{`+tierLabel+`,"value":"z","decidedBy":"place","from":{`+sideWide+`,`+tierLabel+`,"value":"z"},`+
			`"machines":[`+c.machines+`],"overriddenBy":[`+c.over+`]}`, placeRead))
		code, out, errOut := runDrift(t, "config", "show", "alpha")
		if code != 0 || !strings.Contains(out, c.want) || !strings.Contains(out, "many names are only counted. The whole answer: ") {
			t.Errorf("exit %d, stderr %q, want %q and where the names are, in\n%s", code, errOut, c.want, out)
		}
	}
}

// TestConfigShowRefuses: a server that does not serve the read, and flags that do not go together, send no read of a configuration.
func TestConfigShowRefuses(t *testing.T) {
	for _, c := range []struct {
		revision int
		args     []string
		want     string
	}{
		{53, []string{"alpha", "--machine", "web-1"}, "the server serves API revision 53; reading a configuration by --machine needs revision 54 or later; nothing was sent"},
		{55, []string{"alpha"}, "the server serves API revision 55; reading a configuration by --place needs revision 56 or later; nothing was sent"},
		{56, []string{"alpha", "--place", "all", "--machine", "web-1"}, "--place or --machine, not both"},
		{56, []string{"alpha", "--place", "master"}, `--place is all, controlplane or worker, not "master"`},
		{56, []string{"alpha", "--machine="}, "--machine needs a machine's name or its ID"},
		{56, []string{"alpha", "--machine", "db-9"}, "no machine is named db-9"},
	} {
		configServer(t, c.revision, "{}")
		code, out, errOut := runDrift(t, append([]string{"config", "show"}, c.args...)...)
		if code != 2 || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", c.args, code, out, errOut)
		}
		if slices.ContainsFunc(uris(), func(u string) bool { return strings.Contains(u, "/configuration") }) {
			t.Errorf("%v: sent %v", c.args, uris())
		}
	}
}

// TestConfigShowStructured: -o json prints the answer as it came.
func TestConfigShowStructured(t *testing.T) {
	answer := machineAnswer("")
	configServer(t, 54, answer)
	if code, out, errOut := runDrift(t, "-o", "json", "config", "show", "alpha", "--machine", "web-1"); code != 0 || strings.TrimSpace(out) != answer {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}
