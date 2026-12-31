//go:build linux

package netguard

import "syscall"

// BindControl returns a net.Dialer Control function that binds outbound
// sockets to the named Linux network interface (SO_BINDTODEVICE). An empty
// interface name returns nil, leaving the default route unchanged.
func BindControl(iface string) func(network, address string, c syscall.RawConn) error {
	if iface == "" {
		return nil
	}
	return func(_, _ string, c syscall.RawConn) error {
		var sockErr error
		if err := c.Control(func(fd uintptr) {
			sockErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, iface)
		}); err != nil {
			return err
		}
		return sockErr
	}
}
