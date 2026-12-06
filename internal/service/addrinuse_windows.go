package service

import "golang.org/x/sys/windows"

// addrInUse is the error Winsock gives when a port is already bound.
var addrInUse error = windows.WSAEADDRINUSE
