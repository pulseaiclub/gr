//go:build linux && (amd64 || arm64)

package gr

/*
#cgo CFLAGS: -I${SRCDIR}/ffi
#cgo LDFLAGS: -L${SRCDIR}/lib -lgr_shell_ffi
#cgo linux LDFLAGS: -lpthread -ldl -lm -lutil
#include "shell.h"
*/
import "C"
