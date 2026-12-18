// Package gr embeds oh-my-pi's Rust shell in a Go process.
package gr

/*
#include "shell.h"
*/
import "C"

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// ErrClosed is returned when a closed Shell is used.
var ErrClosed = errors.New("gr: shell is closed")

// RunOptions configures one command. Env applies only to that command.
type RunOptions struct {
	Command string
	Cwd     string
	Env     map[string]string
	Timeout time.Duration
	// OnChunk receives merged stdout/stderr while the command runs. It must
	// not call Run on the same Shell.
	OnChunk func(string)
}

// Result is the outcome of a command. Output contains merged stdout and stderr.
type Result struct {
	Output     string
	ExitCode   *int
	Cancelled  bool
	TimedOut   bool
	WorkingDir string
}

// Shell is a persistent Rust shell session. Run calls are safe for concurrent
// use and are serialized. Close waits for active calls.
type Shell struct {
	runMu  sync.Mutex
	mu     sync.RWMutex
	handle unsafe.Pointer
	nextID atomic.Uint64
	closed bool
}

// New creates a persistent shell session.
func New() *Shell {
	shell := &Shell{handle: C.gr_shell_new()}
	if shell.handle == nil {
		panic("gr: failed to create Rust shell")
	}
	return shell
}

// Run executes a complete command in Rust. It returns non-zero exit codes as a
// successful call; the Result contains the code. Context cancellation aborts
// the command and its descendants through pi-shell's cancellation machinery.
func (s *Shell) Run(ctx context.Context, options RunOptions) (Result, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if options.Timeout < 0 {
		return Result{}, fmt.Errorf("gr: negative timeout")
	}

	var envJSON []byte
	var err error
	if options.Env != nil {
		envJSON, err = json.Marshal(options.Env)
		if err != nil {
			return Result{}, fmt.Errorf("gr: marshal environment: %w", err)
		}
	}

	timeout := options.Timeout
	if deadline, ok := ctx.Deadline(); ok {
		until := time.Until(deadline)
		if until <= 0 {
			return Result{}, context.DeadlineExceeded
		}
		if timeout <= 0 || until < timeout {
			timeout = until
		}
	}
	timeoutMS := uint64(timeout / time.Millisecond)
	if timeout > 0 && timeoutMS == 0 {
		timeoutMS = 1
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return Result{}, ErrClosed
	}

	runID := s.nextID.Add(1)
	var abortDone chan struct{}
	var watcherDone chan struct{}
	if ctx.Done() != nil {
		abortDone = make(chan struct{})
		watcherDone = make(chan struct{})
		go func() {
			defer close(watcherDone)
			select {
			case <-ctx.Done():
				C.gr_shell_cancel(s.handle, C.uint64_t(runID))
			case <-abortDone:
			}
		}()
	}

	var streamDone chan struct{}
	var streamedLen int
	if options.OnChunk != nil {
		streamDone = make(chan struct{})
		go s.streamOutput(options.OnChunk, streamDone, &streamedLen)
	}
	commandPtr, commandLen := bytesArg(options.Command)
	var cwdPtr *C.char
	var cwdLen C.size_t
	if options.Cwd != "" {
		cwdPtr, cwdLen = bytesArg(options.Cwd)
	}
	var envPtr *C.char
	var envLen C.size_t
	if envJSON != nil {
		envPtr = (*C.char)(unsafe.Pointer(unsafe.SliceData(envJSON)))
		envLen = C.size_t(len(envJSON))
	}
	var out C.gr_buffer
	status := C.gr_shell_run(
		s.handle,
		C.uint64_t(runID),
		commandPtr, commandLen,
		cwdPtr, cwdLen,
		envPtr, envLen,
		C.uint64_t(timeoutMS),
		&out,
	)
	if abortDone != nil {
		close(abortDone)
		<-watcherDone
	}
	if streamDone != nil {
		<-streamDone
	}
	runtime.KeepAlive(options.Command)
	runtime.KeepAlive(options.Cwd)
	runtime.KeepAlive(envJSON)

	defer C.gr_buffer_free(out)
	length := uint64(out.len)
	if length > uint64(^uint(0)>>1) {
		return Result{}, fmt.Errorf("gr: shell result too large: %d bytes", length)
	}
	var data []byte
	if length > 0 {
		data = unsafe.Slice((*byte)(unsafe.Pointer(out.ptr)), int(length))
	}
	if status != 0 {
		return Result{}, fmt.Errorf("gr: shell execution: %s", data)
	}
	result, err := decodeResult(data)
	if err != nil {
		return Result{}, err
	}
	if options.OnChunk != nil && streamedLen < len(result.Output) {
		options.OnChunk(result.Output[streamedLen:])
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if result.TimedOut {
		return result, context.DeadlineExceeded
	}
	return result, nil
}

// Abort cancels commands currently running in this session.
func (s *Shell) Abort() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ErrClosed
	}
	if C.gr_shell_cancel(s.handle, 0) != 0 {
		return fmt.Errorf("gr: failed to abort shell")
	}
	return nil
}

// Close releases the Rust session. It is safe to call Close more than once.
func (s *Shell) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	C.gr_shell_free(s.handle)
	s.handle = nil
	s.closed = true
	return nil
}

func (s *Shell) streamOutput(onChunk func(string), done chan<- struct{}, streamedLen *int) {
	defer close(done)
	for {
		var out C.gr_buffer
		if C.gr_shell_read(s.handle, &out) != 0 {
			C.gr_buffer_free(out)
			return
		}
		if out.ptr == nil {
			return
		}
		length := uint64(out.len)
		if length > uint64(^uint(0)>>1) {
			C.gr_buffer_free(out)
			return
		}
		if length > 0 {
			chunk := string(unsafe.Slice((*byte)(unsafe.Pointer(out.ptr)), int(length)))
			*streamedLen += len(chunk)
			onChunk(chunk)
		}
		C.gr_buffer_free(out)
	}
}

func decodeResult(data []byte) (Result, error) {
	const headerLen = 20
	if len(data) < headerLen {
		return Result{}, fmt.Errorf("gr: short shell result")
	}
	cwdLen := uint64(binary.LittleEndian.Uint32(data[8:12]))
	outputLen := uint64(binary.LittleEndian.Uint32(data[12:16]))
	if cwdLen+outputLen != uint64(len(data)-headerLen) {
		return Result{}, fmt.Errorf("gr: malformed shell result")
	}
	cwdEnd := int(cwdLen)
	result := Result{
		WorkingDir: string(data[headerLen : headerLen+cwdEnd]),
		Output:     string(data[headerLen+cwdEnd:]),
		Cancelled:  binary.LittleEndian.Uint32(data[4:8])&1 != 0,
		TimedOut:   binary.LittleEndian.Uint32(data[4:8])&2 != 0,
	}
	if code := int32(binary.LittleEndian.Uint32(data[:4])); code != -2147483648 {
		value := int(code)
		result.ExitCode = &value
	}
	return result, nil
}

func bytesArg(value string) (*C.char, C.size_t) {
	if value == "" {
		var empty C.char
		return &empty, 0
	}
	return (*C.char)(unsafe.Pointer(unsafe.StringData(value))), C.size_t(len(value))
}
