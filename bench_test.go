package gr

import (
	"context"
	"os"
	"os/exec"
	"testing"
)

func BenchmarkNativeBuiltinPipeline(b *testing.B) {
	benchmarkNative(b, `printf 'b\na\nb\n' | sort | uniq -c`)
}

func BenchmarkExecBuiltinPipeline(b *testing.B) {
	benchmarkExec(b, `printf 'b\na\nb\n' | sort | uniq -c`)
}

func BenchmarkNativeShortCommand(b *testing.B) {
	benchmarkNative(b, `printf hello`)
}

func BenchmarkExecShortCommand(b *testing.B) {
	benchmarkExec(b, `printf hello`)
}

func BenchmarkNativeExternalCommand(b *testing.B) {
	benchmarkNative(b, `/bin/echo hello`)
}

func BenchmarkExecExternalCommand(b *testing.B) {
	benchmarkExec(b, `/bin/echo hello`)
}

func BenchmarkExecDirectExternalCommand(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		output, err := exec.Command("/bin/echo", "hello").Output()
		if err != nil {
			b.Fatal(err)
		}
		if string(output) != "hello\n" {
			b.Fatalf("unexpected output: %q", output)
		}
	}
}

func benchmarkNative(b *testing.B, command string) {
	b.Helper()
	shell := New()
	b.Cleanup(func() { _ = shell.Close() })
	dir := b.TempDir()
	options := RunOptions{Command: command, Cwd: dir}
	if _, err := shell.Run(context.Background(), options); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		result, err := shell.Run(context.Background(), options)
		if err != nil {
			b.Fatal(err)
		}
		if result.ExitCode == nil || *result.ExitCode != 0 {
			b.Fatalf("unexpected exit code: %v", result.ExitCode)
		}
	}
}

func benchmarkExec(b *testing.B, command string) {
	b.Helper()
	dir := b.TempDir()
	b.ReportAllocs()
	for b.Loop() {
		cmd := exec.Command("/bin/sh", "-c", command)
		cmd.Dir = dir
		cmd.Env = os.Environ()
		output, err := cmd.CombinedOutput()
		if err != nil {
			b.Fatal(err)
		}
		if len(output) == 0 {
			b.Fatal("empty output")
		}
	}
}
