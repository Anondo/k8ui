//go:build !windows

package service

import "syscall"

// addrInUse is the error the OS gives when a port is already bound.
var addrInUse error = syscall.EADDRINUSE
