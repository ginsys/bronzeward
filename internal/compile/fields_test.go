package compile

import (
	"errors"
	"slices"
	"testing"
)

// What CheckFields passes in a fragment's own text is still refused in a composed configuration.
func TestComposedOutputRefusesPatchLeftOver(t *testing.T) {
	for text, want := range map[string]string{
		"machine:\n  $patch: delete\n":                 "doc[0]/machine/$patch",
		"machine:\n  $patch: delete\n  type: worker\n": "doc[0]/machine/$patch",
		"machine:\n  type:\n    $patch: delete\n":      "doc[0]/machine/type",
		"machine: {}\n---\n{}\n":                       "doc[1]",
		"machine: {}\n---\nversion: null\n":            "doc[1]",
	} {
		places, err := undecodable(DecodeData["v1.14"], nil, []byte(text))
		if err != nil || len(places) != 1 || places[0].path.String() != want {
			t.Errorf("%q: %v, %v; want one place at %s", text, places, err, want)
		}
	}
}

func TestCheckFields(t *testing.T) {
	for name, c := range map[string]struct {
		contract, text string
		rule           Rule
		paths          []string
	}{
		"known fields":        {"v1.14", "machine:\n  env:\n    A: a\n", "", nil},
		"an empty block":      {"v1.14", "machine: {}\n---\n{}\n", "", nil},
		"a delete of a map":   {"v1.14", "machine:\n  sysctls:\n    $patch: delete\n", "", nil},
		"a delete of a value": {"v1.14", "machine:\n  type:\n    $patch: delete\n", "", nil},
		"a deleted document":  {"v1.14", "apiVersion: v1alpha1\nkind: HostnameConfig\n$patch: delete\n", "", nil},
		"an unknown field": {"v1.14", "machine:\n  nonsense: 1\n---\napiVersion: v1alpha1\nkind: SideroLinkConfig\nother: 1\n",
			RuleDecode, []string{"doc[0]/machine/nonsense", "doc[1]/other"}},
		"an unknown field deleted": {"v1.14", "machine:\n  nonsense:\n    $patch: delete\n", RuleDecode, []string{"doc[0]/machine/nonsense"}},
		"an unknown kind":          {"v1.14", "apiVersion: v1alpha1\nkind: NoSuchConfig\n", RuleDecode, []string{"doc[0]"}},
		"an unrendered contract":   {"v0.1", "machine: {}\n", RuleContract, nil},
		"a version of nothing":     {"v1.14", "machine: {}\n---\nversion: null\n", "", nil},
		// Talos reads an enum in any letters, so the value table does too.
		"a newer value in capitals": {"v1.14", "apiVersion: v1alpha1\nkind: UserVolumeConfig\nname: d\nvolumeType: TmpFs\n",
			RuleDecode, []string{"doc[0]/volumeType"}},
		"a newer value in binary": {"v1.14", "apiVersion: v1alpha1\nkind: UserVolumeConfig\nname: d\nvolumeType: !!binary VG1wRnM=\n",
			RuleDecode, []string{"doc[0]/volumeType"}},
	} {
		err := CheckFields(c.contract, []byte(c.text))
		var e *Error
		if c.rule == "" {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		} else if !errors.As(err, &e) || e.Rule != c.rule || !slices.Equal(e.Paths, c.paths) {
			t.Errorf("%s: %v; want %s at %q", name, err, c.rule, c.paths)
		}
	}
}
