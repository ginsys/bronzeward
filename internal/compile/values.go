package compile

import (
	"fmt"

	"github.com/ginsys/bronzeward/internal/contract"
)

// A library a minor above a cluster's Talos contract also accepts values, in fields the node has,
// that the node does not know (compilation.md §10.2). The decode walk judges no value, so those are
// refused from a second set of data.

// RuleValue refuses a value the library knows and the cluster's contract does not.
const RuleValue Rule = "contract-value"

// ValueTable is what one newer library minor adds to the values of one contract's schema: by
// document kind, then by path ("*" for a list row or a free map key), each added value and the first
// minor whose schema holds it.
type ValueTable map[string]map[string]map[string]string

// ValueTables are the tables by contract, written by hand. At each library move a person reads the
// difference between the two published schemas, which the test of package schemadiff holds, and adds
// here what a field newly accepts. A test narrows them.
var ValueTables = map[string]ValueTable{
	"v1.14": {
		"ExternalVolumeConfig": {"filesystemType": {"nfs": "v1.15"}},
		"UserVolumeConfig":     {"volumeType": {"tmpfs": "v1.15"}},
	},
}

// LibraryVersion is the machinery module version of the build. A test replaces it to stand for a
// newer library.
var LibraryVersion = func() (string, error) {
	version, _, err := Machinery()
	return version, err
}

// refusedValues is what a compile for contract c refuses by value: nothing while the library is of
// the contract's own minor.
func refusedValues(c string) (map[string]map[string]map[string]string, error) {
	version, err := LibraryVersion()
	if err != nil || !contract.Newer(version, c) {
		return nil, err
	}
	t, ok := ValueTables[c]
	if !ok {
		return nil, &Error{Rule: RuleContract, Message: "this build holds no table of the values its Talos library adds to the cluster's contract"}
	}
	return t, nil
}

// valueError is the refusal of places, values contract c does not know: each named by its
// document's kind, its path and the minor that has the value. A value that holds or spells a
// resolved one is left out, as decodeError leaves a path out (§8.3).
func valueError(c string, places []place, red redactor) *Error {
	e := &Error{Rule: RuleValue}
	var said []string
	for _, p := range places {
		path := red.path(p.path.String())
		e.Paths = append(e.Paths, path)
		value := p.value
		if red.opaque || red.renders(value) {
			value = "its value"
		}
		said = append(said, fmt.Sprintf("%s at %s: %s needs Talos %s", saidKind(p.kind, red), path, value, p.since))
	}
	e.say(fmt.Sprintf("a Talos %s node does not know a value of this configuration", c), said, red)
	return e
}
