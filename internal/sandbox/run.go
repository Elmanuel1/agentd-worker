package sandbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

// Syncer is what RunWorker syncs while the worker runs and once more after it exits.
type Syncer interface {
	Sync(ctx context.Context)
}

// RunWorker runs Anthropic's script as a child with env and syncs each of syncs, in order, every
// interval while it runs and once more after it exits. SIGTERM and SIGINT reach the script. It
// returns the script's exit status: its code, or 128 plus the signal that ended it, as a shell
// reports one.
func RunWorker(ctx context.Context, worker string, args, env []string, interval time.Duration, syncs ...Syncer) (int, error) {
	cmd := exec.Command(worker, args...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	syncCtx, stopSync := context.WithCancel(ctx)
	synced := make(chan struct{})
	go func() {
		defer close(synced)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-syncCtx.Done():
				return
			case <-t.C:
				syncAll(syncCtx, syncs)
			}
		}
	}()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	for waiting := true; waiting; {
		select {
		case s := <-signals:
			_ = cmd.Process.Signal(s)
		case err = <-done:
			waiting = false
		}
	}
	stopSync()
	<-synced
	// The last sync outlives the session's context: a stopped session's outputs are still saved.
	final, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	syncAll(final, syncs)
	return exitStatus(err)
}

func syncAll(ctx context.Context, syncs []Syncer) {
	for _, s := range syncs {
		s.Sync(ctx)
	}
}

func exitStatus(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return 0, err
	}
	if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal()), nil
	}
	return exit.ExitCode(), nil
}
