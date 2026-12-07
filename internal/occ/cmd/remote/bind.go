// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"fmt"
	"io"
	"net"
)

// validateBind checks that --bind names an IP address, the only thing a listener binds to.
func validateBind(addr string) error {
	if net.ParseIP(addr) == nil {
		return fmt.Errorf("--bind %q is not an IP address", addr)
	}
	return nil
}

// listenNetwork keeps an IPv4 address to IPv4. Go would otherwise listen on 0.0.0.0
// dual-stack and accept IPv6 too. :: stays dual-stack, since the bindings it leaves
// on 127.0.0.1 must still connect.
func listenNetwork(addr string) string {
	if ip := net.ParseIP(addr); ip != nil && ip.To4() != nil {
		return "tcp4"
	}
	return "tcp"
}

// checkBind fails before connecting when this machine cannot listen on addr, so a
// mistyped address costs no session.
func checkBind(addr string) error {
	ln, err := net.Listen(listenNetwork(addr), net.JoinHostPort(addr, "0"))
	if err != nil {
		return fmt.Errorf("--bind %s: %w", addr, err)
	}
	return ln.Close()
}

// warnExposedBind warns when the tunnels listen outside loopback, where anything that
// reaches a port uses the tunnel with the caller's access.
func warnExposedBind(out io.Writer, addr string) {
	if ip := net.ParseIP(addr); ip == nil || ip.IsLoopback() {
		return
	}
	fmt.Fprintf(out, "Warning: the tunnels listen on %s, outside loopback. Anything that can "+
		"reach them there uses them with your access, and an HTTP endpoint without its own "+
		"auth is fully exposed.\n", addr)
}
