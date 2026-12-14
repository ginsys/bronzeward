package client

import (
	"net/http"
	"testing"
	"time"
)

// A check waits for the route's own 60 s deadline: the transport made for it waits longer, and the one every other
// request uses keeps its 30 s.
func TestSlowWaitsForACheck(t *testing.T) {
	hc, err := httpClient(&Context{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{hc: hc}
	long := c.slow()
	lt, ok := long.Transport.(*http.Transport)
	if !ok || lt.ResponseHeaderTimeout <= 60*time.Second || long.Timeout <= lt.ResponseHeaderTimeout {
		t.Fatalf("the check's wait: %+v %v", lt, long.Timeout)
	}
	if st := c.hc.Transport.(*http.Transport); st.ResponseHeaderTimeout != 30*time.Second || c.hc.Timeout != time.Minute {
		t.Fatalf("the ordinary wait changed: %v %v", st.ResponseHeaderTimeout, c.hc.Timeout)
	}
	// A transport this package did not make is kept as it is.
	own := &Client{hc: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, nil })}}
	if own.slow() != own.hc {
		t.Fatal("a test's transport was replaced")
	}
}
