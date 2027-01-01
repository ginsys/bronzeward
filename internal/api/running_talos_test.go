package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	cfgres "github.com/siderolabs/talos/pkg/machinery/resources/config"
)

// ginsys/bronzeward#1212, step A: a machine's read and the list say the Talos version the machine ran
// when it was last read, and when. It is the read of the highest basis that got the version, whatever
// its purpose: a newer read that failed does not hide it, and one that read no configuration counts.
func TestMachineRunningTalos(t *testing.T) {
	t.Parallel()
	oe := newObsEnv(t)
	a := observer(t, oe.env, oe.x, options{nodeTimeout: 500 * time.Millisecond})
	reader := oe.human("h-importer")
	type running struct {
		Version string    `json:"version"`
		At      time.Time `json:"at"`
	}
	// shown is the member as the machine's resource and the list serve it, which must agree.
	shown := func(machine string) *running {
		t.Helper()
		get := func(path string, into any) {
			t.Helper()
			rec := oe.do(oe.api, call{method: "GET", path: prefix + path, token: reader})
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
			}
			if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
				t.Fatal(err)
			}
		}
		var one map[string]json.RawMessage
		get("/machines/"+machine, &one)
		var list struct {
			Items []map[string]json.RawMessage `json:"items"`
		}
		get("/machines", &list)
		var listed json.RawMessage
		for _, m := range list.Items {
			if string(m["id"]) == `"`+machine+`"` {
				listed = m["runningTalos"]
			}
		}
		if one["runningTalos"] == nil || string(listed) != string(one["runningTalos"]) {
			t.Fatalf("runningTalos of the resource %s, of the list %s", one["runningTalos"], listed)
		}
		var r *running
		if err := json.Unmarshal(listed, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	// observe reads the machine once and answers the time its observation was recorded at.
	observe := func(purpose string) time.Time {
		t.Helper()
		got, err := a.observe(t.Context(), oe.machine, observeFor{purpose: purpose})
		if err != nil {
			t.Fatal(err)
		}
		var at time.Time
		if err := oe.db.QueryRow(`SELECT at FROM observation WHERE id = $1`, got.ID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	want := func(version string, at time.Time) {
		t.Helper()
		if r := shown(oe.machine); r == nil || r.Version != version || !r.At.Equal(at) {
			t.Fatalf("runningTalos %+v, want %s at %s", r, version, at)
		}
	}

	if r := shown(oe.machine); r != nil {
		t.Fatalf("a machine never read: %+v", r)
	}
	want("v1.14.5", observe("drift"))

	oe.node.SetVersion("v1.15.0")
	oe.node.Fail(cfgres.MachineConfigType, codes.PermissionDenied)
	second := observe("recovery")
	want("v1.15.0", second)

	oe.node.StallVersion(true)
	observe("drift")
	want("v1.15.0", second)
}
