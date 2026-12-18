package gr

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type commandBenchmark struct {
	name    string
	command string
	output  string
}

func BenchmarkCommandCorpus(b *testing.B) {
	dir := benchmarkCorpus(b)
	cases := []commandBenchmark{
		{"cat", `cat words.txt`, corpusWords},
		{"wc", `wc -l words.txt`, "1000"},
		{"sort_uniq", `sort words.txt | uniq -c`, corpusSorted},
		{"grep", `grep '^item000' words.txt`, corpusGrep},
		{"sed", `sed 's/item/value/g' words.txt`, corpusSed},
		{"jq", `printf '%s\n' '{"a":1,"items":[1,2,3]}' | jq -c '.items | map(. * 2)'`, "[2,4,6]\n"},
		{"find", `find tree -name '*.log' -print | sort`, "tree/a/app.log\ntree/b/app.log\n"},
		{"mixed_pipeline", `cat words.txt | grep '^item00' | sed 's/item/value/' | sort | wc -l`, "200"},
		{"external_git", `git --version`, "git version "},
		{"external_python", `python3 -c 'print(sum(range(10000)))'`, "49995000\n"},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.Run("native", func(b *testing.B) {
				benchmarkCorpusNative(b, dir, tc.command, tc.output)
			})
			b.Run("sh", func(b *testing.B) {
				benchmarkCorpusExec(b, dir, "/bin/sh", tc.command, tc.output)
			})
			b.Run("bash", func(b *testing.B) {
				benchmarkCorpusExec(b, dir, "/bin/bash", tc.command, tc.output)
			})
		})
	}
}

func benchmarkCorpus(b *testing.B) string {
	b.Helper()
	dir := b.TempDir()
	var words bytes.Buffer
	for i := range 1000 {
		fmt.Fprintf(&words, "item%04d\n", i%500)
	}
	if err := os.WriteFile(filepath.Join(dir, "words.txt"), words.Bytes(), 0o600); err != nil {
		b.Fatal(err)
	}
	for _, subdir := range []string{"tree/a", "tree/b"} {
		if err := os.MkdirAll(filepath.Join(dir, subdir), 0o700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, subdir, "app.log"), []byte("log\n"), 0o600); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, subdir, "other.txt"), []byte("text\n"), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	return dir
}

func benchmarkCorpusNative(b *testing.B, dir, command, expected string) {
	b.Helper()
	shell := New()
	b.Cleanup(func() { _ = shell.Close() })
	options := RunOptions{Command: command, Cwd: dir}
	result, err := shell.Run(context.Background(), options)
	if err != nil {
		b.Fatal(err)
	}
	assertCorpusOutput(b, result.Output, expected)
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

func benchmarkCorpusExec(b *testing.B, dir, shell, command, expected string) {
	b.Helper()
	if _, err := exec.LookPath(shell); err != nil {
		b.Skip(shell + " unavailable")
	}
	cmd := exec.Command(shell, "-c", command)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		b.Fatal(err)
	}
	assertCorpusOutput(b, string(output), expected)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		cmd := exec.Command(shell, "-c", command)
		cmd.Dir = dir
		output, err := cmd.CombinedOutput()
		if err != nil {
			b.Fatal(err)
		}
		if len(output) == 0 {
			b.Fatal("empty output")
		}
	}
}

func assertCorpusOutput(b *testing.B, actual, expected string) {
	b.Helper()
	switch expected {
	case corpusWords:
		if len(actual) != 9000 {
			b.Fatalf("unexpected cat output length: %d", len(actual))
		}
	case corpusSorted:
		if lines := strings.Split(strings.TrimSpace(actual), "\n"); len(lines) != 500 || strings.TrimSpace(lines[0]) != "2 item0000" {
			b.Fatalf("unexpected sort output: %q", actual[:min(len(actual), 100)])
		}
	case corpusGrep:
		if len(actual) != 180 {
			b.Fatalf("unexpected grep output lines: %d", len(actual))
		}
	case corpusSed:
		if len(actual) != 10000 {
			b.Fatalf("unexpected sed output length: %d", len(actual))
		}
	case "git version ":
		if len(actual) <= len(expected) || actual[:len(expected)] != expected {
			b.Fatalf("unexpected git output: %q", actual)
		}
	case "1000", "200":
		if strings.Fields(actual)[0] != expected {
			b.Fatalf("output = %q, want %s lines", actual, expected)
		}
	default:
		if actual != expected {
			b.Fatalf("output = %q, want %q", actual, expected)
		}
	}
}

const (
	corpusWords  = "1000 lines"
	corpusSorted = "500 sorted counts"
	corpusGrep   = "20 grep lines"
	corpusSed    = "1000 sed lines"
)
