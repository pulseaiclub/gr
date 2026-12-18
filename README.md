# gr

A persistent native shell for Go, implemented entirely in Go. No cgo, Rust toolchain,
static libraries, or system Bash is required for the built-in command set.

Licensed under the [MIT License](LICENSE). The original Rust implementation and its
third-party notices are retained under `ffi/oh-my-pi/` for comparison.

## Install

```sh
go get github.com/pulseaiclub/gr@latest
```

```go
import "github.com/pulseaiclub/gr"

shell := gr.New()
defer shell.Close()

result, err := shell.Run(ctx, gr.RunOptions{
    Command: `printf 'b\na\nb\n' | sort | uniq -c`,
    Cwd:     "/workspace",
    Env:     map[string]string{"TOKEN": "value"},
    Timeout: 10 * time.Second,
    OnChunk: func(chunk string) {
        fmt.Print(chunk)
    },
})
if err != nil {
    // Parse/execution error or context cancellation.
}
fmt.Print(result.Output)
fmt.Println(*result.ExitCode)
fmt.Println(result.WorkingDir)
```

Shell parsing and execution use `mvdan.cc/sh`. Built-ins run in-process; external
programs still use `os/exec`. `OnChunk` receives merged stdout/stderr as it arrives,
while `Result.Output` contains the complete transcript. Runs on one Shell are serial;
`Abort` may be called concurrently and `Close` waits for active work.

## Built-ins

The initial pure-Go command set includes `cat`, `printf`, `sort`, `uniq`, `wc`, `grep`,
`sed`, `jq`, `find`, `sleep`, and `tr`. Shell builtins such as `cd`, `export`, `exit`,
and `true` are supplied by the interpreter. This is not yet a complete Bash replacement;
unsupported external commands continue through the operating system.

## Build and test

Go 1.26+ is required. CGO is not used.

```sh
make test
make race
CGO_ENABLED=0 go build ./...
```

The previous Rust source tree remains under `ffi/` for reference. The historical cgo
wrapper is under `.reference/rust/`; neither is needed to build or use this module.

## Performance

Measurements on Apple M4, macOS arm64, after warming the session:

| Scenario | Pure Go | Previous Rust binding | `bash -c` + `os/exec` |
| --- | ---: | ---: | ---: |
| `printf hello` | 16 µs | 48 µs | ~3 ms |
| Small `sort \| uniq` pipeline | 59 µs | 280 µs | ~5 ms |
| `cat` 9 KB file | 30 µs | 84 µs | ~2.5 ms |
| `grep` | 59 µs | 147 µs | ~2.9 ms |
| `sed` | 229 µs | 705 µs | ~3.2 ms |
| `sort \| uniq -c` | 140 µs | 716 µs | ~3.9 ms |
| Mixed five-stage pipeline | 294 µs | 370 µs | ~4.7 ms |
| External `/bin/echo` | 1.24 ms | 1.74 ms | ~1.7 ms direct exec |

Run the benchmark suite:

```sh
go test -run '^$' -bench . -benchmem -benchtime=300ms -count=5 .
```

The pure-Go implementation uses more Go heap allocations than the Rust version in
several parser paths, but has lower command latency and no FFI or native distribution
cost. External programs retain their normal process execution cost.

## Release

Push a semantic version tag:

```sh
git tag v0.3.0
git push origin v0.3.0
```

GitHub Actions validates the SDK and creates a GitHub Release. The Go module itself is
distributed through the tag; no native assets are required.
