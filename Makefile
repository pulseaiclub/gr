CARGO ?= cargo
GO ?= go
GOOS ?= $(shell $(GO) env GOOS)
GOARCH ?= $(shell $(GO) env GOARCH)

PLATFORM := $(GOOS)/$(GOARCH)
ifeq ($(PLATFORM),darwin/amd64)
RUST_TARGET ?= x86_64-apple-darwin
else ifeq ($(PLATFORM),darwin/arm64)
RUST_TARGET ?= aarch64-apple-darwin
else ifeq ($(PLATFORM),linux/amd64)
RUST_TARGET ?= x86_64-unknown-linux-gnu
else ifeq ($(PLATFORM),linux/arm64)
RUST_TARGET ?= aarch64-unknown-linux-gnu
else ifeq ($(PLATFORM),windows/amd64)
# Go uses a MinGW-w64 C toolchain on Windows, so the Rust static library must
# use the GNU target as well.
RUST_TARGET ?= x86_64-pc-windows-gnu
else ifeq ($(RUST_TARGET),)
$(error unsupported platform $(PLATFORM))
endif

ifeq ($(GOOS),windows)
ifeq ($(origin CC),default)
CC := x86_64-w64-mingw32-gcc
endif
ifeq ($(origin CXX),default)
CXX := x86_64-w64-mingw32-g++
endif
CARGO_TARGET_X86_64_PC_WINDOWS_GNU_LINKER ?= $(CC)
export CC CXX CARGO_TARGET_X86_64_PC_WINDOWS_GNU_LINKER
endif

LIB := lib/libgr_shell_ffi.a
TARGET_DIR := ffi/target/$(RUST_TARGET)/release
# Build native dependencies into the archive instead of selecting shared
# libraries through pkg-config on the build host.
export PCRE2_SYS_STATIC := 1
export RUSTONIG_STATIC_LIBONIG := 1

.PHONY: all native test race stress clean FORCE
all: test

native: $(LIB)

$(LIB): FORCE
	@mkdir -p lib
	$(CARGO) build --manifest-path ffi/Cargo.toml --release --target $(RUST_TARGET)
	cp $(TARGET_DIR)/libgr_shell_ffi.a $(LIB)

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
