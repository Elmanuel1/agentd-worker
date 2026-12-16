package sandbox

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// TestHelperWorker is the worker RunWorker runs in these tests: this test binary, re-run with
// HELPER_WORKER set. It writes an output, then exits with HELPER_EXIT, or on SIGTERM writes its
// last output and exits 0.
func TestHelperWorker(t *testing.T) {
	out := os.Getenv("HELPER_WORKER")
	if out == "" {
		t.Skip("run only as RunWorker's worker")
	}
	_ = os.WriteFile(filepath.Join(out, "a.txt"), []byte("one"), 0o600)
	if os.Getenv("HELPER_KILLED") != "" {
		signal.Reset(syscall.SIGTERM)
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		time.Sleep(time.Minute)
	}
	if code := os.Getenv("HELPER_EXIT"); code != "" {
		n, _ := strconv.Atoi(code)
		os.Exit(n)
	}
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	_ = os.WriteFile(filepath.Join(out, "ready"), nil, 0o600)
	<-term
	_ = os.WriteFile(filepath.Join(out, "last.txt"), []byte("last"), 0o600)
	os.Exit(0)
}

func helper(t *testing.T, out string, env ...string) (*fakeOutputs, func() (int, error)) {
	api := &fakeOutputs{}
	outputs := &Outputs{Dir: out, API: api, Log: slog.New(slog.DiscardHandler)}
	env = append(env, "HELPER_WORKER="+out)
	return api, func() (int, error) {
		return RunWorker(context.Background(), os.Args[0], []string{"-test.run=TestHelperWorker"}, env, time.Hour, outputs)
	}
}

func TestRunWorkerKeepsItsStatusAndSavesItsOutputs(t *testing.T) {
	out := t.TempDir()
	api, run := helper(t, out, "HELPER_EXIT=3")
	if code, err := run(); err != nil || code != 3 {
		t.Fatalf("RunWorker = %d, %v, want the worker's 3", code, err)
	}
	if !slices.Equal(api.log, []string{"save a.txt file_1"}) {
		t.Fatalf("outputs = %v", api.log)
	}
}

func TestRunWorkerPassesSIGTERMAndSavesTheLastOutput(t *testing.T) {
	out := t.TempDir()
	api, run := helper(t, out)
	go func() {
		for i := 0; i < 500; i++ {
			if _, err := os.Stat(filepath.Join(out, "ready")); err == nil {
				_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	if code, err := run(); err != nil || code != 0 {
		t.Fatalf("RunWorker = %d, %v, want the stopped worker's 0", code, err)
	}
	if !slices.Contains(api.log, "save last.txt file_2") && !slices.Contains(api.log, "save last.txt file_1") {
		t.Fatalf("the last output was not saved: %v", api.log)
	}
}

func TestRunWorkerReportsASignalAsAShellDoes(t *testing.T) {
	_, run := helper(t, t.TempDir(), "HELPER_KILLED=1")
	if code, err := run(); err != nil || code != 128+int(syscall.SIGTERM) {
		t.Fatalf("RunWorker = %d, %v, want 143 for a worker ended by SIGTERM", code, err)
	}
}
