package service

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"syscall"
)

// CheckLocalPort reports why localhost:port can't be forwarded: it must be free on 127.0.0.1 and, where the machine has it, on ::1.
func CheckLocalPort(port int) error {

	for _, a := range []struct{ network, host string }{{"tcp4", "127.0.0.1"}, {"tcp6", "::1"}} {

		l, err := net.Listen(a.network, net.JoinHostPort(a.host, strconv.Itoa(port)))
		switch {
		case err == nil:
			_ = l.Close()
		case errors.Is(err, syscall.EADDRINUSE):
			return fmt.Errorf("localhost:%d is already in use by another program", port)
		case a.network == "tcp4":
			return fmt.Errorf("can't listen on localhost:%d: %v", port, err)
		}
		// Any other ::1 error means no IPv6 loopback here, which client-go skips too.
	}

	return nil
}
