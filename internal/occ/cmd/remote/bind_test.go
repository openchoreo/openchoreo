// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"bytes"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestValidateBind(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "0.0.0.0", "::", "::1", "172.17.0.1", "fd00::1"} {
		if err := validateBind(addr); err != nil {
			t.Errorf("validateBind(%q) = %v, want nil", addr, err)
		}
	}
	for _, addr := range []string{"localhost", "host.docker.internal", "172.17.0.1:8080", "[::1]"} {
		if err := validateBind(addr); err == nil || !strings.Contains(err.Error(), "not an IP address") {
			t.Errorf("validateBind(%q) = %v, want it rejected", addr, err)
		}
	}
}

func TestListenAndAdvertiseHosts(t *testing.T) {
	tests := []struct {
		name, bind, advertise     string
		wantListen, wantAdvertise string
	}{
		{name: "defaults", wantListen: "127.0.0.1", wantAdvertise: "127.0.0.1"},
		{name: "specific IPv4 bind", bind: "172.17.0.1", wantListen: "172.17.0.1", wantAdvertise: "172.17.0.1"},
		{name: "specific IPv6 bind", bind: "fd00::1", wantListen: "fd00::1", wantAdvertise: "fd00::1"},
		{name: "IPv4 wildcard", bind: "0.0.0.0", wantListen: "0.0.0.0", wantAdvertise: "127.0.0.1"},
		{name: "IPv6 wildcard", bind: "::", wantListen: "::", wantAdvertise: "127.0.0.1"},
		{name: "advertise host over bind", bind: "172.17.0.1", advertise: "host.docker.internal",
			wantListen: "172.17.0.1", wantAdvertise: "host.docker.internal"},
		{name: "advertise host alone", advertise: "host.docker.internal",
			wantListen: "127.0.0.1", wantAdvertise: "host.docker.internal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := ConnectParams{Bind: tt.bind, AdvertiseHost: tt.advertise}
			if got := p.listenHost(); got != tt.wantListen {
				t.Errorf("listenHost() = %q, want %q", got, tt.wantListen)
			}
			if got := p.advertiseHost(); got != tt.wantAdvertise {
				t.Errorf("advertiseHost() = %q, want %q", got, tt.wantAdvertise)
			}
		})
	}
}

func TestListenNetwork(t *testing.T) {
	for addr, want := range map[string]string{
		"127.0.0.1":  "tcp4",
		"0.0.0.0":    "tcp4",
		"172.17.0.1": "tcp4",
		"::":         "tcp",
		"::1":        "tcp",
		"fd00::1":    "tcp",
	} {
		if got := listenNetwork(addr); got != want {
			t.Errorf("listenNetwork(%q) = %q, want %q", addr, got, want)
		}
	}
}

func TestWarnExposedBind(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "127.0.0.2", "::1"} {
		var out bytes.Buffer
		warnExposedBind(&out, addr)
		if out.Len() != 0 {
			t.Errorf("warnExposedBind(%q) printed %q, want nothing for loopback", addr, out.String())
		}
	}
	for _, addr := range []string{"0.0.0.0", "::", "172.17.0.1"} {
		var out bytes.Buffer
		warnExposedBind(&out, addr)
		if !strings.HasPrefix(out.String(), "Warning: the tunnels listen on "+addr+",") {
			t.Errorf("warnExposedBind(%q) printed %q, want a warning", addr, out.String())
		}
	}
}

func TestConnectRefusesBindAddressNotOnThisMachine(t *testing.T) {
	d := bindingsTestRemote(t)
	d.runCommand = func(context.Context, []string, []string) error {
		t.Error("command ran despite an address this machine cannot listen on")
		return nil
	}
	p := bindingsTestParams(t)
	p.Command = []string{"app"}
	// 192.0.2.0/24 is reserved for documentation, so no interface holds it.
	p.Bind = "192.0.2.1"
	err := d.Connect(context.Background(), p, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "--bind 192.0.2.1") {
		t.Fatalf("err = %v, want the bind address refused", err)
	}
}

// A specific bind address is also what the bindings name. ::1 keeps the listener off
// the network while still exercising a non-default, bracketed address.
func TestConnectAdvertisesSpecificBindAddress(t *testing.T) {
	if ln, err := net.Listen("tcp", "[::1]:0"); err != nil {
		t.Skipf("no IPv6 loopback: %v", err)
	} else {
		_ = ln.Close()
	}
	d := bindingsTestRemote(t)
	var cmdEnv map[string]string
	var roundTripErr error
	d.runCommand = func(_ context.Context, _, env []string) error {
		cmdEnv = envToMap(env)
		roundTripErr = tunnelRoundTrip(net.JoinHostPort("::1", cmdEnv["DB_PORT"]), "hello-bind")
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := bindingsTestParams(t)
	p.Command = []string{"app"}
	p.Bind = "::1"
	var out bytes.Buffer
	if err := d.Connect(ctx, p, &out); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	port := cmdEnv["DB_PORT"]
	if cmdEnv["DB_HOST"] != "::1" {
		t.Errorf("DB_HOST = %q, want the bind address", cmdEnv["DB_HOST"])
	}
	if want := "postgres://app@[::1]:" + port + "/doclet"; cmdEnv["DB_URL"] != want {
		t.Errorf("DB_URL = %q, want %q", cmdEnv["DB_URL"], want)
	}
	if roundTripErr != nil {
		t.Errorf("round trip through the bound listener failed: %v", roundTripErr)
	}
	progress := out.String()
	if !strings.Contains(progress, "-> [::1]:"+port) {
		t.Errorf("progress does not show the listener on [::1]:\n%s", progress)
	}
	for _, unwanted := range []string{"Warning:", "Bindings point at"} {
		if strings.Contains(progress, unwanted) {
			t.Errorf("progress has %q for a loopback bind the bindings already name:\n%s", unwanted, progress)
		}
	}
}
