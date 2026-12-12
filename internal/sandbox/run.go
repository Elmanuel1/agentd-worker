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

// RunWorker runs Anthropic's script as a child with env, so outputs are saved while it runs, every
// interval, and once more after it exits. SIGTERM and SIGINT reach the script. It returns the
// script's exit status: its code, or 128 plus the signal that ended it, as a shell reports one.
func RunWorker(ctx context.Context, worker string, args, env []string, outputs *Outputs, interval time.Duration) (int, error) {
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
		outputs.Every(syncCtx, interval)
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
	outputs.Sync(final)
	return exitStatus(err)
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
