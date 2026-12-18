// Package pure implements the native shell without cgo.
package gr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

var ErrClosed = errors.New("gr: shell is closed")

type RunOptions struct {
	Command string
	Cwd     string
	Env     map[string]string
	Timeout time.Duration
	OnChunk func(string)
}

type Result struct {
	Output     string
	ExitCode   *int
	Cancelled  bool
	TimedOut   bool
	WorkingDir string
}

type Shell struct {
	mu      sync.RWMutex
	runMu   sync.Mutex
	env     map[string]string
	cancel  context.CancelFunc
	aborted atomic.Bool
	closed  bool
}

func New() *Shell {
	return &Shell{env: processEnv()}
}

func (s *Shell) Run(ctx context.Context, options RunOptions) (Result, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if options.Timeout < 0 {
		return Result{}, errors.New("gr: negative timeout")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return Result{}, ErrClosed
	}
	sessionEnv := make(map[string]string, len(s.env))
	for key, value := range s.env {
		sessionEnv[key] = value
	}
	if options.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, options.Timeout)
		defer cancel()
	}
	ctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		s.cancel = nil
		s.mu.Unlock()
	}()

	cwd := options.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return Result{}, err
	}
	env := make(map[string]string, len(sessionEnv)+len(options.Env))
	for key, value := range sessionEnv {
		env[key] = value
	}
	for key, value := range options.Env {
		env[key] = value
	}
	output := &streamWriter{onChunk: options.OnChunk}
	parser := syntax.NewParser(syntax.KeepComments(false))
	program, err := parser.Parse(strings.NewReader(options.Command), "")
	if err != nil {
		return Result{}, fmt.Errorf("gr: parse shell: %w", err)
	}
	runner, err := interp.New(
		interp.Env(expandEnv(env)),
		interp.Dir(abs),
		interp.StdIO(nil, output, output),
		interp.CallHandler(func(_ context.Context, args []string) ([]string, error) {
			if args[0] == "printf" {
				args = append([]string{"__gr_printf"}, args[1:]...)
			}
			return args, nil
		}),
		interp.ExecHandler(execBuiltin),
	)
	if err != nil {
		return Result{}, fmt.Errorf("gr: create shell: %w", err)
	}
	runErr := runner.Run(ctx, program)
	runner.WaitBackground()
	code := 0
	if runErr != nil {
		var status interp.ExitStatus
		if errors.As(runErr, &status) {
			code = int(status)
		} else if ctx.Err() == nil {
			return Result{}, fmt.Errorf("gr: shell execution: %w", runErr)
		}
	}
	result := Result{Output: output.String(), ExitCode: &code, WorkingDir: runner.Dir}
	s.mu.Lock()
	for key, value := range runner.Vars {
		_, commandScoped := options.Env[key]
		if value.Exported && value.Kind == expand.String && !commandScoped {
			s.env[key] = value.Str
		}
	}
	s.mu.Unlock()
	if ctx.Err() != nil {
		result.ExitCode = nil
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			result.TimedOut = true
		} else {
			result.Cancelled = true
		}
		if s.aborted.Load() {
			return result, nil
		}
		return result, ctx.Err()
	}
	return result, nil
}

func (s *Shell) Abort() error {
	s.mu.RLock()
	cancel := s.cancel
	s.mu.RUnlock()
	if cancel != nil {
		s.aborted.Store(true)
		cancel()
	}
	return nil
}

func (s *Shell) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.closed = true
	return nil
}

type streamWriter struct {
	mu      sync.Mutex
	buf     strings.Builder
	onChunk func(string)
}

func (w *streamWriter) Write(p []byte) (int, error) {
	chunk := string(p)
	w.mu.Lock()
	w.buf.WriteString(chunk)
	onChunk := w.onChunk
	w.mu.Unlock()
	if onChunk != nil {
		onChunk(chunk)
	}
	return len(p), nil
}

func (w *streamWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func processEnv() map[string]string {
	env := make(map[string]string)
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			env[key] = value
		}
	}
	return env
}

func expandEnv(env map[string]string) expand.Environ {
	pairs := make([]string, 0, len(env))
	for key, value := range env {
		pairs = append(pairs, key+"="+value)
	}
	return expand.ListEnviron(pairs...)
}

var _ io.Writer = (*streamWriter)(nil)
