//go:build windows && amd64

package gr

/*
#cgo CFLAGS: -I${SRCDIR}/ffi
#cgo LDFLAGS: -L${SRCDIR}/lib -lgr_shell_ffi
#cgo windows LDFLAGS: -lws2_32 -luserenv -lbcrypt -lntdll -lole32 -loleaut32 -luuid -lshell32 -ladvapi32 -lkernel32 -luser32 -lmsvcrt -lwsock32 -lwinmm -ldbghelp -lpsapi -lshlwapi -liphlpapi -lsecur32 -lcrypt32 -lsetupapi -lversion
#include "shell.h"
*/
import "C"
