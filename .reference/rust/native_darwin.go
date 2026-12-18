//go:build darwin && (amd64 || arm64)

package gr

/*
#cgo CFLAGS: -I${SRCDIR}/ffi
#cgo LDFLAGS: -L${SRCDIR}/lib -lgr_shell_ffi
#cgo darwin LDFLAGS: -framework Security -framework CoreFoundation
#include "shell.h"
*/
import "C"
