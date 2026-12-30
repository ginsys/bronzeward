package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// TestReadAsPlacesManySettings: a machine's read, where two texts disagree at very many settings and
// today's order decides each, takes time that does not grow with the square of their number. The limit
// is far above what it takes, and far below what taking the settings one by one took.
func TestReadAsPlacesManySettings(t *testing.T) {
	const n, limit = 16000, 25 * time.Second
	text := func(value string) placedText {
		var b strings.Builder
		b.WriteString("machine:\n  env:\n")
		for i := range n {
			fmt.Fprintf(&b, "    K%05d: %s\n", i, value)
		}
		s, err := ingest.Stored(b.String(), ingest.Declarations{})
		if err != nil {
			t.Fatal(err)
		}
		return placedText{Text: places.Text{At: places.Place{Kind: places.All}, Body: s}}
	}
	texts := []placedText{text("aa"), text("bb")}
	start := time.Now()
	read, err := readAsPlaces(places.Machine{Name: "walnut", Role: "worker"}, texts)
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(took.Round(10 * time.Millisecond))
	if read.unread != "" || len(read.by) != n {
		t.Fatalf("unread %q, %d settings decided by the order, want %d", read.unread, len(read.by), n)
	}
	if took > limit {
		t.Errorf("read in %v, want %v at most", took, limit)
	}
}
