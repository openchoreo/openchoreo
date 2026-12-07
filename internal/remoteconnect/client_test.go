// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package remoteconnect

import (
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

// A refusal is reported as HandshakeRejectedError so callers can tell the agent's answer
// apart from a connection that has not come up yet.
func TestNewTunnelClientReportsRefusalAsTypedError(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })

	const reason = "this remote-agent is already serving its maximum number of sessions"
	go func() {
		var hello Hello
		_ = ReadMessage(server, &hello)
		_ = WriteMessage(server, HelloResult{OK: false, Error: reason})
	}()

	_, err := NewTunnelClient(client, func() string { return "capability" })
	if err == nil {
		t.Fatal("expected the handshake to be rejected")
	}
	var rejected *HandshakeRejectedError
	if !errors.As(err, &rejected) {
		t.Fatalf("error %v is not a *HandshakeRejectedError", err)
	}
	if rejected.Reason != reason {
		t.Errorf("reason = %q, want %q", rejected.Reason, reason)
	}
	if !strings.Contains(err.Error(), reason) {
		t.Errorf("error text %q does not carry the reason", err.Error())
	}
}

// A refused stream leaves the session up, while a dropped connection ends it. occ redials
// only the second, since the agent gives the same answer to a refusal on every tunnel.
func TestTunnelClientReportsAnEndedSession(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })

	go func() {
		var hello Hello
		if ReadMessage(server, &hello) != nil || WriteMessage(server, HelloResult{OK: true}) != nil {
			return
		}
		cfg := yamux.DefaultConfig()
		cfg.LogOutput = io.Discard
		session, err := yamux.Server(server, cfg)
		if err != nil {
			return
		}
		for {
			stream, err := session.AcceptStream()
			if err != nil {
				return
			}
			var open StreamOpen
			_ = ReadMessage(stream, &open)
			_ = WriteMessage(stream, StreamResult{OK: false, Error: "target not authorized"})
			_ = stream.Close()
		}
	}()

	c, err := NewTunnelClient(client, func() string { return "capability" })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })

	if _, err := c.OpenStreamWith("res/postgres/primary", "capability"); err == nil ||
		!strings.Contains(err.Error(), "rejected") {
		t.Fatalf("want the refusal, got %v", err)
	}
	if c.IsClosed() {
		t.Fatal("a refused stream ended the session")
	}

	_ = server.Close() // the agent restarted
	deadline := time.Now().Add(5 * time.Second)
	for !c.IsClosed() {
		if time.Now().After(deadline) {
			t.Fatal("the session did not end after its connection dropped")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := c.OpenStreamWith("res/postgres/primary", "capability"); err == nil {
		t.Error("a stream opened on an ended session")
	}
}
