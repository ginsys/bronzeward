package talostest

import (
	"net"
	"sync"
	"testing"
	"time"
)

// A connection the relay has accepted but not yet registered when the test ends is cut with the rest:
// close waits for the accept loop to return before it cuts, so no pipe outlives the relay
// (ginsys/bronzeward#1372 advisory review). The loop is held between the acceptance and the
// registration of one connection, and the relay is closed meanwhile.
func TestRelayCloseCutsAConnectionBeingRegistered(t *testing.T) {
	n := Serve(t, NewPKI(t))
	r := newRelay(t, n.Endpoint)
	held, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	r.afterAccept = func() {
		once.Do(func() { close(held) })
		<-release
	}
	r.start()
	c, err := net.Dial("tcp", r.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("the relay did not accept the connection")
	}
	closed := make(chan struct{})
	go func() {
		r.close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("close returned while the accept loop still held a connection to register")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("close did not return: a pipe outlived the relay")
	}
	// The node and the client are both still up, so only the relay's own cut can end this read.
	if err := c.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(make([]byte, 1)); err == nil || isTimeout(err) {
		t.Fatalf("the connection was not closed by the relay: %v", err)
	}
}

func isTimeout(err error) bool {
	ne, ok := err.(net.Error)
	return ok && ne.Timeout()
}
