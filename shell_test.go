package gr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuiltinPipeline(t *testing.T) {
	shell := New()
	defer shell.Close()
	result, err := shell.Run(context.Background(), RunOptions{
		Command: `printf 'b\na\nb\n' | sort | uniq -c`,
		Env:     map[string]string{"PATH": ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode == nil || *result.ExitCode != 0 {
		t.Fatalf("exit code = %v, output = %q", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "2 b") || !strings.Contains(result.Output, "1 a") {
		t.Fatalf("unexpected pipeline output: %q", result.Output)
	}
}

func TestPersistentStateAndCommandEnv(t *testing.T) {
	shell := New()
	defer shell.Close()
	dir := t.TempDir()

	if _, err := shell.Run(context.Background(), RunOptions{
		Command: "export TOKEN=session",
	}); err != nil {
		t.Fatal(err)
	}
	result, err := shell.Run(context.Background(), RunOptions{
		Command: `cd "$WORK"; printf '%s:%s:%s' "$TOKEN" "$LOCAL" "$PWD"`,
		Env:     map[string]string{"WORK": dir, "LOCAL": "once"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "session:once:"+dir {
		t.Fatalf("unexpected state: %q", result.Output)
	}
	if result.WorkingDir != dir {
		t.Fatalf("working dir = %q, want %q", result.WorkingDir, dir)
	}
	result, err = shell.Run(context.Background(), RunOptions{
		Command: `printf '%s:%s' "$TOKEN" "${LOCAL-unset}"`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "session:unset" {
		t.Fatalf("command-scoped env leaked: %q", result.Output)
	}
}

func TestExitAndCancellation(t *testing.T) {
	shell := New()
	defer shell.Close()
	result, err := shell.Run(context.Background(), RunOptions{Command: "exit 7"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode == nil || *result.ExitCode != 7 {
		t.Fatalf("exit code = %v", result.ExitCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	result, err = shell.Run(ctx, RunOptions{Command: "sleep 10"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want deadline exceeded", err)
	}
	if !result.TimedOut && !result.Cancelled {
		t.Fatalf("result does not report cancellation: %+v", result)
	}
}

func TestCancelDuringInitialization(t *testing.T) {
	shell := New()
	defer shell.Close()
	marker := filepath.Join(t.TempDir(), "must-not-exist")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// Bypass the inexpensive pre-check with a context that cancels immediately
	// after it, exercising the run-specific token before session registration.
	ctx = &cancelAfterCheckContext{Context: ctx}
	if _, err := shell.Run(ctx, RunOptions{
		Command: "printf bad > \"$MARKER\"; sleep 10",
		Env:     map[string]string{"MARKER": marker},
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context canceled", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled command changed filesystem: %v", err)
	}
	result, err := shell.Run(context.Background(), RunOptions{Command: "printf healthy"})
	if err != nil || result.Output != "healthy" {
		t.Fatalf("next run = %+v, %v", result, err)
	}
}

type cancelAfterCheckContext struct {
	context.Context
	checked bool
}

func (c *cancelAfterCheckContext) Err() error {
	if c.checked {
		return context.Canceled
	}
	c.checked = true
	return nil
}

func TestExplicitAbort(t *testing.T) {
	shell := New()
	defer shell.Close()
	started := time.Now()
	done := make(chan error, 1)
	go func() {
		result, err := shell.Run(context.Background(), RunOptions{Command: "sleep 10"})
		if err == nil && !result.Cancelled {
			done <- errors.New("result is not cancelled")
			return
		}
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	if err := shell.Abort(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("abort took %v", elapsed)
	}
}

func TestRunStreamsOutput(t *testing.T) {
	shell := New()
	defer shell.Close()
	var chunks []string
	result, err := shell.Run(context.Background(), RunOptions{
		Command: `printf first; sleep 0.05; printf second`,
		OnChunk: func(chunk string) { chunks = append(chunks, chunk) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(chunks, "") != result.Output || result.Output != "firstsecond" {
		t.Fatalf("stream = %q, result = %q", chunks, result.Output)
	}
}

func TestBinaryResultBoundaries(t *testing.T) {
	shell := New()
	defer shell.Close()
	large := strings.Repeat("x\\\"\n", 20000)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "large.txt"), []byte(large), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := shell.Run(context.Background(), RunOptions{Command: "cat large.txt; exit 23", Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != large || result.WorkingDir != dir {
		t.Fatalf("large result corrupted: output=%d cwd=%q", len(result.Output), result.WorkingDir)
	}
	if result.ExitCode == nil || *result.ExitCode != 23 {
		t.Fatalf("exit code = %v", result.ExitCode)
	}
}

func TestClose(t *testing.T) {
	shell := New()
	if err := shell.Close(); err != nil {
		t.Fatal(err)
	}
	if err := shell.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := shell.Run(context.Background(), RunOptions{Command: "true"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("error = %v, want ErrClosed", err)
	}
}
