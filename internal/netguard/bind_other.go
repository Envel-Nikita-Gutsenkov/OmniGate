//go:build !linux

package netguard

import (
	"errors"
	"syscall"
)

// BindControl is only supported on Linux; configuring an interface on other
// platforms fails explicitly instead of silently following the default route.
func BindControl(iface string) func(network, address string, c syscall.RawConn) error {
	if iface == "" {
		return nil
	}
	return func(_, _ string, _ syscall.RawConn) error {
		return errors.New("network interface binding is supported on Linux only")
	}
}
