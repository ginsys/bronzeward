package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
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
