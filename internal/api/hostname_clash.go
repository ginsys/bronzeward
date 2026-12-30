package api

import (
	"fmt"
	"net/http"

	"github.com/ginsys/bronzeward/internal/compile"
)

// ruleHostname is the rule of the `422 validation-failed` a hostname clash is refused with
// (compilation.md §6.1 item 6, persistence-api.md §9.2).
const ruleHostname = "hostname"

// nodeClaim is one covered machine's Kubernetes node name as the clash check reads it: the one the
// release records for it (compile.Compiled.RecordedNodeName), so only a name that may be compared, with
// whether the hostname is filled from the machine's name.
type nodeClaim struct {
	machine string // the identifier
	name    string // the stored name, "" for none
	node    string
	filled  bool
}

// machineLabel names a machine in words: by name where it has one, by identifier only where it has none.
func machineLabel(name, machine string) string {
	if name != "" {
		return name
	}
	return machine
}

func (c nodeClaim) label() string { return machineLabel(c.name, c.machine) }

// claimOf is the claim a built machine makes, and whether it makes one: a machine with no recorded node
// name (no hostname, an empty derived name, an input held by a secret reference or hidden by the review)
// makes none, since comparing it would make the refusal an equality test on a secret.
func claimOf(m unitMachine) (nodeClaim, bool) {
	if m.nodeName == nil {
		return nodeClaim{}, false
	}
	return nodeClaim{machine: m.machine, name: m.name, node: *m.nodeName, filled: m.hostname.Source == compile.HostnameMachineName}, true
}

// hostnameClash refuses the first pair of machines of one release that would register one Kubernetes
// node name where at least one hostname is filled from a name: two explicit hostnames that were already
// equal are not new and are not refused here. A filled machine is named first, since renaming it helps.
// The text names both machines and prints no configured value: an explicit hostname may hold a secret
// reference, and a filled one is the machine's name.
func hostnameClash(claims []nodeClaim) *refusal {
	for i, a := range claims {
		for _, b := range claims[i+1:] {
			if a.node != b.node || !(a.filled || b.filled) {
				continue
			}
			if !a.filled {
				a, b = b, a
			}
			var detail string
			if b.filled {
				detail = fmt.Sprintf("Machine %s and machine %s would both register the Kubernetes node name %s. "+
					"Rename one of them, or set `registerWithFQDN` on both.", a.label(), b.label(), a.node)
			} else {
				detail = fmt.Sprintf("Machine %s would take the hostname %s from its name, but the hostname configured on machine %s "+
					"gives the same Kubernetes node name. Rename machine %s, or change the hostname in the configuration of machine %s.",
					a.label(), a.name, b.label(), a.label(), b.label())
			}
			return refuse(http.StatusUnprocessableEntity, "validation-failed", detail).
				with("rule", ruleHostname).with("machine", a.machine).with("other", b.machine)
		}
	}
	return nil
}
