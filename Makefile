CARGO ?= cargo
GO ?= go
LIB := lib/libgr_shell_ffi.a
# Build native dependencies into the archive instead of selecting shared
# libraries through pkg-config on the build host.
export PCRE2_SYS_STATIC := 1
export RUSTONIG_STATIC_LIBONIG := 1

.PHONY: all native test race stress clean FORCE
all: test

native: $(LIB)

$(LIB): FORCE
	@mkdir -p lib
	$(CARGO) build --manifest-path ffi/Cargo.toml --release
	cp ffi/target/release/libgr_shell_ffi.a $(LIB)

FORCE:

test: native
	$(GO) test ./...

race: native
	$(GO) test -race ./...

stress: native
	$(GO) test -run 'TestCancelDuringInitialization|TestExitAndCancellation|TestExplicitAbort' -count=20 .
	$(GO) test -run 'TestBuiltinPipeline|TestPersistentStateAndCommandEnv|TestClose' -count=20 .

clean:
	$(CARGO) clean --manifest-path ffi/Cargo.toml
	rm -rf lib
