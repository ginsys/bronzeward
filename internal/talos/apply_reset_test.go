package talos

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/talos/talostest"
	"golang.org/x/net/http2"
	"google.golang.org/grpc/codes"
)

// resetNode is a TLS endpoint in front of a stand-in node. It passes every HTTP/2 frame through,
// the identity reads included, except the apply's own request body: that it reads and answers with
// nothing but a RST_STREAM carrying code, no HEADERS, no trailers, no gRPC status. It is what a
// middlebox or a failing proxy in front of apid can do, and the gRPC client then synthesises a
// status of its own from the HTTP/2 error code. The counts are the apply's body bytes it read and
// the number of complete apply requests it saw: a client that replays a refused stream sends a
// second one.
func resetNode(t *testing.T, p talostest.PKI, code http2.ErrCode) (endpoint string, received *resetCounts) {
	t.Helper()
	node := applyNode(t, p, "node-a")
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{p.Server}, ClientCAs: p.Pool, ClientAuth: tls.RequireAndVerifyClientCert,
		MinVersion: tls.VersionTLS12, NextProtos: []string{"h2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	dial := &tls.Config{Certificates: []tls.Certificate{p.ClientCertificate(t)}, RootCAs: p.Pool,
		MinVersion: tls.VersionTLS12, NextProtos: []string{"h2"}}
	received = new(resetCounts)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				n, err := tls.Dial("tcp", node.Endpoint, dial)
				if err != nil {
					return
				}
				defer n.Close()
				serveReset(c, n, code, received)
			}()
		}
	}()
	return l.Addr().String(), received
}

type resetCounts struct {
	bytes    atomic.Int64
	requests atomic.Int64
}

// frame is one HTTP/2 frame as read, header and payload.
func frame(r io.Reader) ([]byte, error) {
	h := make([]byte, 9)
	if _, err := io.ReadFull(r, h); err != nil {
		return nil, err
	}
	f := append(h, make([]byte, int(h[0])<<16|int(h[1])<<8|int(h[2]))...)
	_, err := io.ReadFull(r, f[9:])
	return f, err
}

func serveReset(c, n net.Conn, code http2.ErrCode, received *resetCounts) {
	deadline := time.Now().Add(30 * time.Second)
	c.SetDeadline(deadline) //nolint:errcheck // a test stand-in
	n.SetDeadline(deadline) //nolint:errcheck // a test stand-in
	preface := make([]byte, len(http2.ClientPreface))
	if _, err := io.ReadFull(c, preface); err != nil || !bytes.Equal(preface, []byte(http2.ClientPreface)) {
		return
	}
	if _, err := n.Write(preface); err != nil {
		return
	}
	var toClient sync.Mutex // the node's frames and the reset share the client's connection
	reset := http2.NewFramer(c, nil)
	go func() {
		defer c.Close()
		for {
			f, err := frame(n)
			if err != nil {
				return
			}
			toClient.Lock()
			_, err = c.Write(f)
			toClient.Unlock()
			if err != nil {
				return
			}
		}
	}()
	for {
		f, err := frame(c)
		if err != nil {
			return
		}
		const data, endStream = 0x0, 0x1
		if f[3] == data && bytes.Contains(f[9:], []byte(applyConfig)) {
			received.bytes.Add(int64(len(f) - 9))
			if f[4]&endStream != 0 {
				received.requests.Add(1)
				toClient.Lock()
				err = reset.WriteRSTStream(binary.BigEndian.Uint32(f[5:9])&0x7fffffff, code)
				toClient.Unlock()
				if err != nil {
					return
				}
			}
			continue
		}
		if _, err := n.Write(f); err != nil {
			return
		}
	}
}

// A stream reset after the whole request was received is no answer from the node: the client
// synthesises a gRPC status from the HTTP/2 error code (INADEQUATE_SECURITY becomes PermissionDenied,
// ENHANCE_YOUR_CALM ResourceExhausted, REFUSED_STREAM Unavailable, others Internal), and none of them
// shows what the node did with the configuration. Each accounts for nothing, and each is sent once:
// grpc-go replays a stream reset with REFUSED_STREAM on its own, as unprocessed, whatever the dial
// options say, which would put two mutating requests under one recorded attempt.
func TestApplyStreamResetIsNoAnswer(t *testing.T) {
	cases := []struct {
		name string
		code http2.ErrCode
		want codes.Code
	}{
		{"inadequate security", http2.ErrCodeInadequateSecurity, codes.PermissionDenied},
		{"enhance your calm", http2.ErrCodeEnhanceYourCalm, codes.ResourceExhausted},
		{"refused stream", http2.ErrCodeRefusedStream, codes.Unavailable},
		{"internal error", http2.ErrCodeInternal, codes.Internal},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := talostest.NewPKI(t)
			endpoint, received := resetNode(t, p, c.code)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			a, err := DialApplier(ctx, p.Talosconfig("", "", ""), endpoint)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			r, err := a.ApplyNoReboot(ctx, []byte(applyConfig), admitAll)
			if err != nil {
				t.Fatal(err)
			}
			// A replay would follow the reset at once: give it time to arrive before the count.
			time.Sleep(200 * time.Millisecond)
			if got := received.bytes.Load(); got < int64(len(applyConfig)) {
				t.Fatalf("the node read %d request bytes, want the whole request (%d): the control that the reset followed a complete request failed", got, len(applyConfig))
			}
			if got := received.requests.Load(); got != 1 {
				t.Fatalf("the node saw %d complete requests, want exactly 1: the client replayed the apply", got)
			}
			if r.Class != ClassTransport || r.Accounts() || r.Code != c.want {
				t.Fatalf("%+v; want a transport outcome with %s, accounting for nothing", r, c.want)
			}
		})
	}
}
