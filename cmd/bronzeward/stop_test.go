package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/server"
)

// The background work is waited for also when the HTTP shutdown failed, and work that ignores its
// context does not hold the exit past the bound.
func TestStopServingIsBounded(t *testing.T) {
	t.Parallel()
	refused := errors.New("requests still open")
	var waited bool
	var logged []string
	never := make(chan struct{})
	started := time.Now()
	err := stopServing(
		func(context.Context) error { return refused },
		func(ctx context.Context) error {
			waited = true
			select {
			case <-never:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		200*time.Millisecond,
		func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) })
	if !errors.Is(err, refused) || !waited {
		t.Fatalf("error %v, waited %v", err, waited)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("stopping took %s", took)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "still runs after 200ms") {
		t.Fatalf("logged %q", logged)
	}
}

// served is serveUntilStopped on two loopback listeners, serving once it answers.
type served struct {
	api, health net.Listener
	ctx         context.Context
	signal      context.CancelFunc
	ended       chan error
}

func serveBoth(t *testing.T, api http.HandlerFunc, wait func(context.Context) error, bound time.Duration) served {
	t.Helper()
	parent, signal := context.WithCancel(t.Context())
	ctx, end := context.WithCancel(parent)
	t.Cleanup(signal)
	s := served{ctx: ctx, signal: signal, ended: make(chan error, 1)}
	var err error
	if s.api, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if s.health, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	probes := server.Health(readiness(ctx, nil, func(context.Context) error { return nil }))
	go func() {
		s.ended <- serveUntilStopped(ctx, end, listening{server.NewHTTP("", api), s.api},
			listening{server.NewHTTP("", probes), s.health}, wait, bound, t.Logf)
	}()
	want(t, "http://"+s.health.Addr().String()+"/readyz", http.StatusNoContent)
	return s
}

// held is a wait for background work that lasts until release is closed, and says it has begun.
func held(release <-chan struct{}) (func(context.Context) error, <-chan time.Time) {
	begun := make(chan time.Time, 1) // the deadline it was given
	return func(ctx context.Context) error {
		deadline, _ := ctx.Deadline()
		begun <- deadline
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}, begun
}

// A signal and a failed listener stop the server the same way: the background work is ended and
// waited for, and until that wait is over the probes answer, unready and alive. Only a listener's
// failure makes the exit non-zero.
func TestStopWaitsForTheBackgroundWork(t *testing.T) {
	t.Parallel()
	for _, cause := range []string{"signal", "API listener", "health listener"} {
		t.Run(cause, func(t *testing.T) {
			t.Parallel()
			release := make(chan struct{})
			wait, begun := held(release)
			s := serveBoth(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }, wait, time.Minute)
			switch cause {
			case "signal":
				s.signal()
			case "API listener":
				_ = s.api.Close()
			case "health listener":
				_ = s.health.Close()
			}
			select {
			case <-begun:
			case err := <-s.ended:
				t.Fatalf("ended without waiting for the background work: %v", err)
			case <-time.After(10 * time.Second):
				t.Fatal("the background work was not waited for")
			}
			if s.ctx.Err() == nil {
				t.Error("the background work was not told to stop")
			}
			if cause != "health listener" {
				health := "http://" + s.health.Addr().String()
				want(t, health+"/readyz", http.StatusServiceUnavailable)
				want(t, health+"/livez", http.StatusNoContent)
			}
			select {
			case err := <-s.ended:
				t.Fatalf("ended while the background work ran: %v", err)
			default:
			}
			close(release)
			err := ended(t, s.ended)
			switch {
			case cause == "signal":
				if err != nil {
					t.Errorf("a stop on a signal: %v", err)
				}
			case !errors.Is(err, net.ErrClosed) || !strings.Contains(err.Error(), cause+": "):
				t.Errorf("a failed %s: %v", cause, err)
			}
		})
	}
}

// ended is the result of a stop, which a test waits for no longer than this.
func ended(t *testing.T, c <-chan error) error {
	t.Helper()
	select {
	case err := <-c:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("the stop never ended")
		return nil
	}
}

// Both listeners' failures and the requests that would not end are all in the result, and the wait
// for the background work shares the one bound with the requests.
func TestStopReportsEveryCauseWithinOneBound(t *testing.T) {
	t.Parallel()
	release, entered := make(chan struct{}), make(chan struct{})
	defer close(release)
	wait, begun := held(release)
	const bound = 2 * time.Second
	s := serveBoth(t, func(http.ResponseWriter, *http.Request) { close(entered); <-release }, wait, bound)
	go answers(http.MethodGet, "http://"+s.api.Addr().String()+"/")
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("the request never reached the handler")
	}
	started := time.Now()
	_ = s.api.Close()
	select {
	case <-s.ctx.Done(): // that failure was received, so the next one is the second
	case <-time.After(30 * time.Second):
		t.Fatal("the first failure ended nothing")
	}
	_ = s.health.Close()
	var err error
	select {
	case deadline := <-begun:
		if deadline.After(started.Add(bound + time.Second)) {
			t.Errorf("the wait may last until %s after the failure, want %s", deadline.Sub(started), bound)
		}
		err = ended(t, s.ended)
	case err = <-s.ended:
		t.Error("ended without waiting for the background work")
	case <-time.After(30 * time.Second):
		t.Fatal("neither waited nor ended")
	}
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "API listener: ") || !strings.Contains(err.Error(), "health listener: ") {
		t.Errorf("the result: %v", err)
	}
	// The held request ends the stop at the bound; a shutdown with 10 s of its own would not.
	if took := time.Since(started); took > bound+5*time.Second {
		t.Errorf("the stop took %s, want about %s", took, bound)
	}
}

// A second signal ends the process at once: a stop may take as long as a send.
func TestSecondSignalEndsTheProcess(t *testing.T) {
	t.Parallel()
	if os.Getenv("BW_TEST_SECOND_SIGNAL") == "1" {
		ctx, stop := signalContext()
		defer stop()
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		<-ctx.Done()
		for range 100 { // until the signals are no longer caught
			time.Sleep(50 * time.Millisecond)
			_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		}
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestSecondSignalEndsTheProcess$")
	cmd.Env = append(os.Environ(), "BW_TEST_SECOND_SIGNAL=1")
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || !exit.Sys().(syscall.WaitStatus).Signaled() {
		t.Fatalf("the second signal did not end the process: %v", err)
	}
}
