package migrate

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"testing"
	"testing/fstest"
)

func file(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

// §11 rule 6: the schema froze at v0.1.0-alpha.1 as this one migration. A change adds another and
// extends this test; it never edits this one.
func TestEmbeddedLoads(t *testing.T) {
	ms, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 6 || ms[0].Version != 1 || ms[0].Name != "schema" || ms[1].Version != 2 || ms[1].Name != "restore_keeps_rights" ||
		ms[2].Version != 3 || ms[2].Name != "waiting_change" || ms[3].Version != 4 || ms[3].Name != "saved_cluster" ||
		ms[4].Version != 5 || ms[4].Name != "no_change" || ms[5].Version != 6 || ms[5].Name != "versions" {
		t.Fatalf("got %+v", ms)
	}
}

func TestChecksumIsFileSHA256(t *testing.T) {
	ms, err := load(fstest.MapFS{"m/0001_a.sql": file("SELECT 1")}, "m")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("SELECT 1"))
	if ms[0].Checksum != hex.EncodeToString(sum[:]) || ms[0].SQL != "SELECT 1" || ms[0].Name != "a" {
		t.Fatalf("got %+v", ms[0])
	}
}

func TestLoadRefuses(t *testing.T) {
	for name, fsys := range map[string]fstest.MapFS{
		"short number": {"m/1_a.sql": file("SELECT 1")},
		"no name":      {"m/0001_.sql": file("SELECT 1")},
		"not sql":      {"m/0001_a.txt": file("SELECT 1")},
		"zero":         {"m/0000_a.sql": file("SELECT 1")},
		"gap":          {"m/0001_a.sql": file("SELECT 1"), "m/0003_c.sql": file("SELECT 1")},
		"duplicate":    {"m/0001_a.sql": file("SELECT 1"), "m/0001_b.sql": file("SELECT 1")},
		"empty":        {"m": &fstest.MapFile{Mode: fs.ModeDir}},
	} {
		if _, err := load(fsys, "m"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
