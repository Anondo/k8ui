package service

import (
	"net"
	"strconv"
	"strings"
	"testing"
)

// listen holds a port on network/host for the test and returns it.
func listen(t *testing.T, network, host string, port int) (int, bool) {
	t.Helper()
	l, err := net.Listen(network, net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return 0, false
	}
	t.Cleanup(func() { _ = l.Close() })
	return l.Addr().(*net.TCPAddr).Port, true
}

func TestCheckLocalPortFree(t *testing.T) {

	// Find a free port, then let it go.
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()

	if err := CheckLocalPort(port); err != nil {
		t.Errorf("CheckLocalPort(%d) = %v, want a free port", port, err)
	}
}

func TestCheckLocalPortBusyOnIPv4Only(t *testing.T) {

	port, _ := listen(t, "tcp4", "127.0.0.1", 0)

	err := CheckLocalPort(port)
	want := "localhost:" + strconv.Itoa(port) + " is already in use by another program"
	if err == nil || err.Error() != want {
		t.Errorf("CheckLocalPort(%d) = %v, want %q", port, err, want)
	}
}

func TestCheckLocalPortBusyOnIPv6Only(t *testing.T) {

	port, ok := listen(t, "tcp6", "::1", 0)
	if !ok {
		t.Skip("no IPv6 loopback on this machine")
	}

	if err := CheckLocalPort(port); err == nil || !strings.Contains(err.Error(), "already in use") {
		t.Errorf("CheckLocalPort(%d) = %v, want an in-use error", port, err)
	}
}

func TestCheckLocalPortCantListen(t *testing.T) {

	// Port 70000 doesn't exist: the error is reported, not taken for "in use".
	err := CheckLocalPort(70000)
	if err == nil || !strings.HasPrefix(err.Error(), "can't listen on localhost:70000: ") {
		t.Errorf("CheckLocalPort(70000) = %v, want a can't-listen error", err)
	}
}
