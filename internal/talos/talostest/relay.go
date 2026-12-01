package talostest

import (
	"io"
	"net"
	"sync"
	"testing"
)

// Relay is one loopback address that forwards each TCP connection to a node, for a test of an
// address that moves to another machine, as a shared virtual IP does: the address stays, TLS runs
// end to end with whichever node a connection reached, and the connections made after a move reach
// the other node.
type Relay struct {
	// Endpoint is the relay's host:port on 127.0.0.1.
	Endpoint string

	mu       sync.Mutex
	to       string
	next     string // where connections go once left more have been forwarded to `to`
	left     int
	accepted int
	open     []net.Conn
}

// NewRelay forwards to the node at endpoint to until the test moves it, and ends with the test.
func NewRelay(t testing.TB, to string) *Relay {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("talostest: the relay cannot listen: %v", err)
	}
	r := &Relay{Endpoint: l.Addr().String(), to: to}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			r.forward(c, &wg)
		}
	}()
	t.Cleanup(func() {
		l.Close()
		r.Cut()
		wg.Wait()
	})
	return r
}

func (r *Relay) forward(c net.Conn, wg *sync.WaitGroup) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.next != "" {
		if r.left == 0 {
			r.to, r.next = r.next, ""
		} else {
			r.left--
		}
	}
	r.accepted++
	n, err := net.Dial("tcp", r.to)
	if err != nil {
		c.Close()
		return
	}
	r.open = append(r.open, c, n)
	pipe := func(dst, src net.Conn) {
		defer wg.Done()
		io.Copy(dst, src) //nolint:errcheck // either side ending ends both
		dst.Close()
		src.Close()
	}
	wg.Add(2)
	go pipe(n, c)
	go pipe(c, n)
}

// MoveAfter sends the next n connections where they go now, and every later one to endpoint to.
func (r *Relay) MoveAfter(n int, to string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next, r.left = to, n
}

// Cut closes every connection the relay holds open.
func (r *Relay) Cut() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.open {
		c.Close()
	}
	r.open = nil
}

// Accepted is how many connections reached the relay.
func (r *Relay) Accepted() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.accepted
}
