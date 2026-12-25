# gr

Embed [oh-my-pi](https://github.com/can1357/oh-my-pi)'s Rust native shell in a Go process.

Licensed under the [MIT License](LICENSE). Vendored third-party sources retain their
original license and notice files under `ffi/oh-my-pi/`.

It is not an `os/exec` wrapper: shell parsing, the execution loop, and the builtins
(`cat`, `grep`, `sed`, `jq`, `sort`, `find`, …) all run in Rust. Every command crosses
the Go/Rust boundary once; external programs still spawn a process as usual.

## Build

Requirements: Go 1.25+, Cargo, a C compiler, and Rust `nightly-2026-08-12`.
Supported build targets are macOS and Linux on amd64/arm64, and Windows on
amd64. PCRE2 and Oniguruma are compiled into the Rust archive; they are not
runtime system dependencies.

```sh
make native
go test ./...
```

On Windows, install MinGW-w64 (`x86_64-w64-mingw32-gcc`) and the GNU Rust
target, then run `make native` from a shell that has the MinGW toolchain on
`PATH`:

```sh
rustup target add x86_64-pc-windows-gnu
```

The Rust sources are already copied into `ffi/oh-my-pi/`, so the build does not depend
on a sibling directory or the original repository. Only the crates needed to compile
these bindings are kept; the upstream commit is recorded in
`ffi/oh-my-pi/UPSTREAM_COMMIT`.

`brush-core/src/sys/unix/signal.rs` carries one Go-compatibility patch: it sets
`SA_ONSTACK` on Tokio's `SIGCHLD`/`SIGTSTP` handlers, which avoids tripping the Go
runtime's signal stack checks when used alongside Go `os/exec`. `lib/` holds the
generated static library is not committed; run `make native` to create it locally.

## Usage

Install the SDK:

```sh
go get github.com/pulseaiclub/gr@latest
```

A release publishes platform-specific Rust static libraries as GitHub Release assets.
When developing from a source checkout, run `make native` before `go test` or `go build`.

## Release

Push a semantic version tag to trigger `.github/workflows/release.yml`:

```sh
git tag v0.1.0
git push origin v0.1.0
```

The workflow validates macOS/Linux on amd64/arm64 and Windows on amd64, uploads
platform-specific Rust static libraries named `libgr_shell_ffi-<goos>-<goarch>.a`,
and creates a GitHub Release. Go SDK versions are distributed through the same module tags.

```go
import "github.com/pulseaiclub/gr"

shell := gr.New()
defer shell.Close()

result, err := shell.Run(ctx, gr.RunOptions{
    Command: `printf 'b\na\nb\n' | sort | uniq -c`,
    Cwd:     "/workspace",
    Env:     map[string]string{"TOKEN": "value"}, // this command only
    Timeout: 10 * time.Second,
})
if err != nil {
    // Rust init/parse/execution error, or context timeout/cancellation
}
fmt.Print(result.Output)       // merged stdout/stderr
fmt.Println(*result.ExitCode)  // available on a normal exit; non-zero exit is not an error
fmt.Println(result.WorkingDir)
```

`Shell` keeps the cwd, variables, and other session state. `Run` calls on one `Shell`
execute serially; `Abort` may be called concurrently; `Close` waits for active calls to
finish before releasing resources.

`RunOptions.OnChunk` streams merged stdout/stderr while a command runs. The returned
`Result.Output` still contains the complete output, including chunks produced by very
short commands before the reader starts. There is no PTY. The build depends on upstream
sources, so this is not yet a standalone Go module shipping a precompiled library.

## Performance boundaries

- The hot path for the shell and its builtins lives entirely in Rust.
- Go calls `gr_shell_run` once per command; it does not cross the FFI per pipeline stage.
- Results use a flat binary header and are copied once into Go-owned strings; they are not zero-allocation.
- No process is created per builtin, but non-builtin external commands such as `git` still require `fork/exec`.

## Benchmark

Environment: Apple M4, macOS, arm64, Go 1.27.3. Rust uses release + fat LTO; each group
warms up the session, then runs 5 times for 300 ms, and the result is the approximate
median.

| Scenario | Rust native | `/bin/sh -c` + `os/exec` | Speedup |
| --- | ---: | ---: | ---: |
| Short builtin `printf hello` | 0.047 ms | 3.04 ms | ~64× |
| Builtin pipeline `printf ... \| sort \| uniq -c` | 0.28 ms | 5.32 ms | ~19× |
| `/bin/echo` from the shell | 1.74 ms | 4.40 ms | ~2.5× |
| Direct `exec.Command("/bin/echo")` | 1.70 ms | n/a | about the same |

Reproduce:

```sh
go test -run '^$' -bench . -benchmem -benchtime=300ms -count=5 .
```

The short builtin is about 128 B/op and 4 allocs/op; the `/bin/sh -c` baseline is about
10 KB/op and 43 allocs/op. External commands still create a process, so their gap is
much smaller than the builtins'. This measures repeated calls against a warm session and
excludes the first shell initialization.

The flat binary result path reduced 9 KB `cat` output from 19.8 KB/op and 112 µs to
9.6 KB/op and 84 µs. A 10 KB `sed` result dropped from 22.6 KB/op to 10.4 KB/op. Large
outputs now have one Go-side copy rather than a JSON decode plus a second string copy.
