// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusteragent

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"

	"github.com/openriti-platform/openriti/internal/cluster-agent/messaging"
)

// mockConnection implements the Connection interface for testing.
type mockConnection struct {
	mu           sync.Mutex
	readMessages [][]byte // pre-loaded messages for ReadMessage()
	readIndex    int
	writtenMsgs  [][]byte // captured messages from WriteMessage()
	writeErr     error    // error to return from WriteMessage()
	closed       bool
	// writeDeadlines records every write deadline the agent set.
	writeDeadlines []time.Time
}

func (m *mockConnection) ReadMessage() (int, []byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.readIndex >= len(m.readMessages) {
		// No more messages — simulate connection close
		return 0, nil, fmt.Errorf("mock connection closed")
	}
	msg := m.readMessages[m.readIndex]
	m.readIndex++
	return websocket.TextMessage, msg, nil
}

func (m *mockConnection) WriteMessage(_ int, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.writeErr != nil {
		return m.writeErr
	}
	m.writtenMsgs = append(m.writtenMsgs, data)
	return nil
}

func (m *mockConnection) WriteControl(_ int, _ []byte, _ time.Time) error {
	return nil
}

func (m *mockConnection) SetPingHandler(_ func(string) error) {}

func (m *mockConnection) SetWriteDeadline(t time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writeDeadlines = append(m.writeDeadlines, t)
	return nil
}

func (m *mockConnection) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

func (m *mockConnection) getWrittenMessages() [][]byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([][]byte, len(m.writtenMsgs))
	copy(result, m.writtenMsgs)
	return result
}

func (m *mockConnection) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

// newTestWSServer creates an httptest WebSocket server with a custom handler.
// Used only for TestAgent_Connect which tests the real connect() method.
func newTestWSServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(handler))
}

// toWSURL converts an http:// URL to ws:// for WebSocket dialing.
func toWSURL(httpURL string) string {
	return "ws" + strings.TrimPrefix(httpURL, "http")
}

// newTestAgent creates an Agent configured for testing with a given server URL and router.
func newTestAgent(t *testing.T, serverURL string, router *Router) *Agent {
	t.Helper()
	return &Agent{
		config: &Config{
			ServerURL:      serverURL,
			PlaneType:      "dataplane",
			PlaneID:        "test-plane",
			TLSEnabled:     false,
			ReconnectDelay: 100 * time.Millisecond,
		},
		router:   router,
		logger:   testLogger(),
		stopChan: make(chan struct{}),
	}
}

// --- Tests using mockConnection (no real WebSocket) ---

func TestAgent_CloseConnection(t *testing.T) {
	mock := &mockConnection{}
	agent := newTestAgent(t, "ws://unused", nil)
	agent.conn = mock

	assert.NotNil(t, agent.conn)

	agent.closeConnection()
	assert.Nil(t, agent.conn)
	assert.True(t, mock.isClosed())

	// Safe to call again
	agent.closeConnection()
	assert.Nil(t, agent.conn)
}

func TestAgent_SendHTTPTunnelResponse_NotConnected(t *testing.T) {
	agent := newTestAgent(t, "ws://localhost:0", nil)

	resp := &messaging.HTTPTunnelResponse{
		RequestID:  "req-1",
		StatusCode: 200,
	}

	err := agent.sendHTTPTunnelResponse(resp)
	assert.ErrorIs(t, err, messaging.ErrNotConnected)
}

func TestAgent_SendHTTPTunnelResponse_Success(t *testing.T) {
	mock := &mockConnection{}
	agent := newTestAgent(t, "ws://unused", nil)
	agent.conn = mock

	resp := &messaging.HTTPTunnelResponse{
		RequestID:  "req-123",
		StatusCode: 200,
		Body:       []byte(`{"ok":true}`),
	}

	err := agent.sendHTTPTunnelResponse(resp)
	require.NoError(t, err)

	written := mock.getWrittenMessages()
	require.Len(t, written, 1)

	var got messaging.HTTPTunnelResponse
	require.NoError(t, json.Unmarshal(written[0], &got))
	assert.Equal(t, "req-123", got.RequestID)
	assert.Equal(t, 200, got.StatusCode)
}

func TestAgent_SendHTTPTunnelResponse_WriteError(t *testing.T) {
	mock := &mockConnection{writeErr: fmt.Errorf("write failed")}
	agent := newTestAgent(t, "ws://unused", nil)
	agent.conn = mock

	resp := &messaging.HTTPTunnelResponse{
		RequestID:  "req-1",
		StatusCode: 200,
	}

	err := agent.sendHTTPTunnelResponse(resp)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to write message")
}

func TestAgent_HandleHTTPTunnelRequest(t *testing.T) {
	mock := &mockConnection{}

	mockRoute := newMockRoute("k8s", "https://kubernetes.svc", func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"items":[]}`)),
		}, nil
	})
	router := newTestRouter(t, map[string]*Route{"k8s": mockRoute})

	agent := newTestAgent(t, "ws://unused", router)
	agent.conn = mock

	tunnelReq := &messaging.HTTPTunnelRequest{
		RequestID: "req-handle-1",
		Target:    "k8s",
		Method:    "GET",
		Path:      "/api/v1/pods",
	}

	agent.handleHTTPTunnelRequest(tunnelReq)

	written := mock.getWrittenMessages()
	require.Len(t, written, 1)

	var got messaging.HTTPTunnelResponse
	require.NoError(t, json.Unmarshal(written[0], &got))
	assert.Equal(t, "req-handle-1", got.RequestID)
	assert.Equal(t, http.StatusOK, got.StatusCode)
}

func TestAgent_HandleConnection(t *testing.T) {
	tunnelReq := &messaging.HTTPTunnelRequest{
		RequestID: "req-conn-1",
		Target:    "k8s",
		Method:    "GET",
		Path:      "/api/v1/pods",
	}
	reqData, _ := json.Marshal(tunnelReq)

	mock := &mockConnection{
		readMessages: [][]byte{reqData},
	}

	mockRoute := newMockRoute("k8s", "https://kubernetes.svc", func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
		}, nil
	})
	router := newTestRouter(t, map[string]*Route{"k8s": mockRoute})

	agent := newTestAgent(t, "ws://unused", router)
	agent.conn = mock

	// handleConnection blocks until ReadMessage returns error (no more messages)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent.handleConnection(ctx)

	// Give goroutine time to write response
	time.Sleep(50 * time.Millisecond)

	written := mock.getWrittenMessages()
	require.Len(t, written, 1)

	var got messaging.HTTPTunnelResponse
	require.NoError(t, json.Unmarshal(written[0], &got))
	assert.Equal(t, "req-conn-1", got.RequestID)
	assert.Equal(t, http.StatusOK, got.StatusCode)
}

// A GOAWAY is a planned handover, so it must be reported as graceful: Start()
// uses that to reconnect immediately rather than serving out the reconnect
// backoff, which would otherwise leave the plane unroutable for the whole
// delay while a healthy replica is already waiting.
func TestAgent_HandleConnection_GoAwayIsGraceful(t *testing.T) {
	goAway, err := json.Marshal(messaging.GoAway{
		Type:   messaging.MessageTypeGoAway,
		Reason: "gateway draining",
	})
	require.NoError(t, err)

	mock := &mockConnection{readMessages: [][]byte{goAway}}
	agent := newTestAgent(t, "ws://unused", newTestRouter(t, map[string]*Route{}))
	agent.conn = mock

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	assert.True(t, agent.handleConnection(ctx),
		"GOAWAY must be reported as graceful so the reconnect backoff is skipped")
}

// An unexpected drop must NOT be reported as graceful: backing off there is
// what stops the agent hammering a gateway that is genuinely unhealthy.
func TestAgent_HandleConnection_DropIsNotGraceful(t *testing.T) {
	// No messages queued: ReadMessage fails immediately, as on a dropped socket.
	mock := &mockConnection{}
	agent := newTestAgent(t, "ws://unused", newTestRouter(t, map[string]*Route{}))
	agent.conn = mock

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	assert.False(t, agent.handleConnection(ctx),
		"an unexpected disconnect must keep the reconnect backoff")
}

func TestAgent_HandleConnection_InvalidMessage(t *testing.T) {
	mock := &mockConnection{
		readMessages: [][]byte{[]byte("not json")},
	}

	router := newTestRouter(t, map[string]*Route{})
	agent := newTestAgent(t, "ws://unused", router)
	agent.conn = mock

	// Should not panic on invalid message — just skips it and exits when no more messages
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent.handleConnection(ctx)
}

func TestAgent_HandleConnection_MissingRequestID(t *testing.T) {
	req := &messaging.HTTPTunnelRequest{
		Target: "k8s",
		Method: "GET",
		Path:   "/api/v1/pods",
		// No RequestID
	}
	reqData, _ := json.Marshal(req)

	mock := &mockConnection{
		readMessages: [][]byte{reqData},
	}

	router := newTestRouter(t, map[string]*Route{})
	agent := newTestAgent(t, "ws://unused", router)
	agent.conn = mock

	// Should skip message without requestID and exit when no more messages
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent.handleConnection(ctx)

	// No response should have been written
	assert.Empty(t, mock.getWrittenMessages())
}

// --- Tests that use real WebSocket (testing connect() itself) ---

func TestAgent_Connect(t *testing.T) {
	var capturedPlaneType, capturedPlaneID string

	srv := newTestWSServer(t, func(w http.ResponseWriter, r *http.Request) {
		capturedPlaneType = r.URL.Query().Get("planeType")
		capturedPlaneID = r.URL.Query().Get("planeID")
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	defer srv.Close()

	agent := newTestAgent(t, toWSURL(srv.URL), nil)
	err := agent.connect()
	require.NoError(t, err)
	defer agent.closeConnection()

	assert.Equal(t, "dataplane", capturedPlaneType)
	assert.Equal(t, "test-plane", capturedPlaneID)
}

func TestAgent_Connect_InvalidURL(t *testing.T) {
	agent := newTestAgent(t, "://invalid-url", nil)

	err := agent.connect()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid server URL")
}

func TestAgent_Connect_ServerUnavailable(t *testing.T) {
	// With heartbeats on the agent dials through its own activity-tracking
	// dialer; a refused dial must still surface as a dial failure.
	for _, interval := range []time.Duration{0, 30 * time.Second} {
		agent := newTestAgent(t, "ws://localhost:1", nil)
		agent.config.HeartbeatInterval = interval

		err := agent.connect()
		assert.Error(t, err, "heartbeat interval %s", interval)
		assert.Contains(t, err.Error(), "dial failed", "heartbeat interval %s", interval)
		assert.Nil(t, agent.conn, "heartbeat interval %s", interval)
	}
}

// --- Tests for Start/Stop lifecycle ---

func TestAgent_HandleHTTPTunnelRequest_SendError(t *testing.T) {
	mock := &mockConnection{writeErr: fmt.Errorf("connection lost")}

	mockRoute := newMockRoute("k8s", "https://kubernetes.svc", func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{}`)),
		}, nil
	})
	router := newTestRouter(t, map[string]*Route{"k8s": mockRoute})

	agent := newTestAgent(t, "ws://unused", router)
	agent.conn = mock

	// Should not panic even when sending fails
	agent.handleHTTPTunnelRequest(&messaging.HTTPTunnelRequest{
		RequestID: "req-err",
		Target:    "k8s",
		Method:    "GET",
		Path:      "/api/v1/pods",
	})
}

func TestAgent_HandleConnection_ContextCancellation(t *testing.T) {
	// Mock that blocks on ReadMessage until context is canceled
	blockingMock := &blockingConnection{
		readCh: make(chan struct{}),
	}

	router := newTestRouter(t, map[string]*Route{})
	agent := newTestAgent(t, "ws://unused", router)
	agent.conn = blockingMock

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})
	go func() {
		agent.handleConnection(ctx)
		close(done)
	}()

	// Give handleConnection time to start the ctx watcher goroutine
	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("handleConnection did not exit after context cancellation")
	}
}

func TestAgent_Start_ConnectAndReconnect(t *testing.T) {
	// Server that accepts connection then immediately closes it
	var connectCount int32
	srv := newTestWSServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&connectCount, 1)
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		// Close immediately to trigger reconnection
		conn.Close()
	})
	defer srv.Close()

	router := newTestRouter(t, map[string]*Route{})
	agent := newTestAgent(t, toWSURL(srv.URL), router)
	agent.config.ReconnectDelay = 50 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- agent.Start(ctx)
	}()

	// Wait deterministically for at least 2 connections (reconnect happened)
	require.Eventually(t, func() bool {
		return atomic.LoadInt32(&connectCount) > 1
	}, 5*time.Second, 20*time.Millisecond, "expected at least 2 connections")

	cancel()

	select {
	case err := <-done:
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return")
	}
}

func TestAgent_Stop(t *testing.T) {
	router := newTestRouter(t, map[string]*Route{})

	// Use an unreachable server so Start blocks on reconnect
	agent := newTestAgent(t, "ws://localhost:1", router)

	ctx := context.Background()
	done := make(chan error, 1)
	go func() {
		done <- agent.Start(ctx)
	}()

	// Give it a moment to start, then stop
	time.Sleep(50 * time.Millisecond)
	agent.Stop()

	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after Stop")
	}
}

func TestAgent_Start_ContextCancellation(t *testing.T) {
	router := newTestRouter(t, map[string]*Route{})

	agent := newTestAgent(t, "ws://localhost:1", router)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- agent.Start(ctx)
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after context cancellation")
	}
}

func TestAgent_Start_StopDuringReconnectWait(t *testing.T) {
	// Server that accepts then closes, triggering the reconnect wait path
	srv := newTestWSServer(t, func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		conn.Close()
	})
	defer srv.Close()

	router := newTestRouter(t, map[string]*Route{})
	agent := newTestAgent(t, toWSURL(srv.URL), router)
	agent.config.ReconnectDelay = 10 * time.Second // Long delay

	done := make(chan error, 1)
	go func() {
		done <- agent.Start(context.Background())
	}()

	// Wait for it to connect, lose connection, and enter reconnect wait
	time.Sleep(200 * time.Millisecond)
	agent.Stop()

	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after Stop during reconnect wait")
	}
}

func TestAgent_New_TLSDisabled(t *testing.T) {
	cfg := &Config{
		ServerURL:  "ws://localhost:8443",
		PlaneType:  "dataplane",
		PlaneID:    "test",
		TLSEnabled: false,
	}

	// NewRouter needs a rest.Config — provide a minimal one
	k8sConfig := &rest.Config{Host: "https://kubernetes.default.svc"}

	agent, err := New(cfg, nil, k8sConfig, nil, testLogger())
	require.NoError(t, err)
	assert.NotNil(t, agent)
	assert.NotNil(t, agent.router)
	assert.NotNil(t, agent.stopChan)
	assert.Equal(t, "dataplane", agent.config.PlaneType)
}

func TestAgent_New_TLSEnabled_BadCert(t *testing.T) {
	cfg := &Config{
		ServerURL:      "wss://localhost:8443",
		PlaneType:      "dataplane",
		PlaneID:        "test",
		TLSEnabled:     true,
		ClientCertPath: "/nonexistent/cert.pem",
		ClientKeyPath:  "/nonexistent/key.pem",
	}

	k8sConfig := &rest.Config{Host: "https://kubernetes.default.svc"}

	_, err := New(cfg, nil, k8sConfig, nil, testLogger())
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load client certificate")
}

// generateTestCertFiles creates ephemeral cert, key, and CA files in t.TempDir().
func generateTestCertFiles(t *testing.T) (certPath, keyPath, caPath string) {
	t.Helper()
	dir := t.TempDir()

	// Generate CA
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	require.NoError(t, err)

	// Generate client cert signed by CA
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	clientTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "Test Client"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, caTemplate, &clientKey.PublicKey, caKey)
	require.NoError(t, err)

	// Write cert PEM
	certPath = filepath.Join(dir, "cert.pem")
	certFile, err := os.Create(certPath)
	require.NoError(t, err)
	require.NoError(t, pem.Encode(certFile, &pem.Block{Type: "CERTIFICATE", Bytes: clientDER}))
	certFile.Close()

	// Write key PEM
	keyPath = filepath.Join(dir, "key.pem")
	keyFile, err := os.Create(keyPath)
	require.NoError(t, err)
	keyDER, err := x509.MarshalECPrivateKey(clientKey)
	require.NoError(t, err)
	require.NoError(t, pem.Encode(keyFile, &pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	keyFile.Close()

	// Write CA PEM
	caPath = filepath.Join(dir, "ca.pem")
	caFile, err := os.Create(caPath)
	require.NoError(t, err)
	require.NoError(t, pem.Encode(caFile, &pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
	caFile.Close()

	return certPath, keyPath, caPath
}

func TestAgent_New_TLSEnabled_Success(t *testing.T) {
	certPath, keyPath, caPath := generateTestCertFiles(t)

	cfg := &Config{
		ServerURL:      "wss://localhost:8443",
		PlaneType:      "dataplane",
		PlaneID:        "test",
		TLSEnabled:     true,
		ClientCertPath: certPath,
		ClientKeyPath:  keyPath,
		ServerCAPath:   caPath,
	}

	k8sConfig := &rest.Config{Host: "https://kubernetes.default.svc"}

	agent, err := New(cfg, nil, k8sConfig, nil, testLogger())
	require.NoError(t, err)
	assert.NotNil(t, agent)
	assert.NotNil(t, agent.serverCA)
	assert.NotNil(t, agent.router)
}

func TestAgent_New_TLSEnabled_BadServerCA(t *testing.T) {
	certPath, keyPath, _ := generateTestCertFiles(t)

	// Write invalid PEM to a file
	badCAPath := filepath.Join(t.TempDir(), "bad-ca.pem")
	require.NoError(t, os.WriteFile(badCAPath, []byte("not valid pem"), 0o600))

	cfg := &Config{
		ServerURL:      "wss://localhost:8443",
		PlaneType:      "dataplane",
		PlaneID:        "test",
		TLSEnabled:     true,
		ClientCertPath: certPath,
		ClientKeyPath:  keyPath,
		ServerCAPath:   badCAPath,
	}

	k8sConfig := &rest.Config{Host: "https://kubernetes.default.svc"}

	agent, err := New(cfg, nil, k8sConfig, nil, testLogger())
	// Fail closed: an unparsable CA must not silently downgrade to an
	// unverified tunnel, which any host answering the gateway's address
	// could then impersonate.
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to parse server CA certificate")
	assert.Nil(t, agent)
}

func TestAgent_New_TLSEnabled_MissingServerCA(t *testing.T) {
	certPath, keyPath, _ := generateTestCertFiles(t)

	cfg := &Config{
		ServerURL:      "wss://localhost:8443",
		PlaneType:      "dataplane",
		PlaneID:        "test",
		TLSEnabled:     true,
		ClientCertPath: certPath,
		ClientKeyPath:  keyPath,
		ServerCAPath:   "/nonexistent/ca.pem",
	}

	k8sConfig := &rest.Config{Host: "https://kubernetes.default.svc"}

	agent, err := New(cfg, nil, k8sConfig, nil, testLogger())
	// Fail closed: an unreadable CA path is a misconfiguration, not a
	// reason to drop server verification.
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to read server CA certificate")
	assert.Nil(t, agent)
}

// TLS on with no CA configured at all is the same misconfiguration: it must
// be rejected rather than connecting unverified.
func TestAgent_New_TLSEnabled_NoServerCAConfigured(t *testing.T) {
	certPath, keyPath, _ := generateTestCertFiles(t)

	cfg := &Config{
		ServerURL:      "wss://localhost:8443",
		PlaneType:      "dataplane",
		PlaneID:        "test",
		TLSEnabled:     true,
		ClientCertPath: certPath,
		ClientKeyPath:  keyPath,
		ServerCAPath:   "",
	}

	agent, err := New(cfg, nil, &rest.Config{Host: "https://kubernetes.default.svc"}, nil, testLogger())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no server CA is configured")
	assert.Nil(t, agent)
}

func TestAgent_HandleConnection_UnexpectedCloseError(t *testing.T) {
	// Return a CloseError with a code NOT in the expected list (GoingAway, AbnormalClosure)
	// so websocket.IsUnexpectedCloseError returns true
	mock := &closeErrorConnection{
		closeErr: &websocket.CloseError{
			Code: websocket.CloseInternalServerErr,
			Text: "internal server error",
		},
	}

	router := newTestRouter(t, map[string]*Route{})
	agent := newTestAgent(t, "ws://unused", router)
	agent.conn = mock

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Should log "websocket error" (unexpected close) and return
	agent.handleConnection(ctx)
}

// closeErrorConnection returns a specific websocket close error from ReadMessage.
type closeErrorConnection struct {
	closeErr error
}

func (c *closeErrorConnection) ReadMessage() (int, []byte, error) {
	return 0, nil, c.closeErr
}
func (c *closeErrorConnection) WriteMessage(_ int, _ []byte) error              { return nil }
func (c *closeErrorConnection) WriteControl(_ int, _ []byte, _ time.Time) error { return nil }
func (c *closeErrorConnection) SetPingHandler(_ func(string) error)             {}
func (c *closeErrorConnection) SetWriteDeadline(_ time.Time) error              { return nil }
func (c *closeErrorConnection) Close() error                                    { return nil }

// blockingConnection blocks on ReadMessage until Close is called.
type blockingConnection struct {
	readCh chan struct{}
	closed bool
	mu     sync.Mutex
}

func (b *blockingConnection) ReadMessage() (int, []byte, error) {
	<-b.readCh
	return 0, nil, fmt.Errorf("connection closed")
}

func (b *blockingConnection) WriteMessage(_ int, _ []byte) error { return nil }
func (b *blockingConnection) WriteControl(_ int, _ []byte, _ time.Time) error {
	return nil
}
func (b *blockingConnection) SetPingHandler(_ func(string) error) {}
func (b *blockingConnection) SetWriteDeadline(_ time.Time) error  { return nil }
func (b *blockingConnection) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.closed {
		b.closed = true
		close(b.readCh)
	}
	return nil
}

// TLS on with a ws:// URL must be rejected: the websocket dialer picks the
// transport from the scheme, so the agent would load its certificates and then
// tunnel the plane's Kubernetes API over plaintext, unauthenticated in both
// directions, while its logs claim TLS is configured.
func TestAgent_New_TLSEnabled_PlaintextURLFailsClosed(t *testing.T) {
	certPath, keyPath, caPath := generateTestCertFiles(t)

	cfg := &Config{
		ServerURL:      "ws://localhost:8443",
		PlaneType:      "dataplane",
		PlaneID:        "test",
		TLSEnabled:     true,
		ClientCertPath: certPath,
		ClientKeyPath:  keyPath,
		ServerCAPath:   caPath,
	}

	k8sConfig := &rest.Config{Host: "https://kubernetes.default.svc"}

	agent, err := New(cfg, nil, k8sConfig, nil, testLogger())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "use wss://")
	assert.Nil(t, agent)
}

// When handleConnection returns, its context watcher must be gone. A watcher
// left parked on the agent's context outlives the connection it was started
// for and fires at shutdown against whatever socket is current by then — so a
// healthy session inherits the closes owed to sessions that ended long ago.
func TestAgent_HandleConnection_CancelWatcherRetiredOnExit(t *testing.T) {
	// No queued messages: ReadMessage fails at once, as on a dropped socket.
	agent := newTestAgent(t, "ws://unused", newTestRouter(t, map[string]*Route{}))
	agent.conn = &mockConnection{}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent.handleConnection(ctx)

	// Stand in the next session's connection, then cancel: only a watcher that
	// outlived the first connection could reach this one.
	current := &mockConnection{}
	agent.conn = current
	cancel()
	time.Sleep(50 * time.Millisecond)

	assert.False(t, current.isClosed(),
		"a watcher from an ended connection must not close the current one")
}

// Start must not dial at all once it has already been told to stop. Without
// the pre-dial check, a Stop that lands between iterations would still open one
// more connection to a gateway the agent is walking away from.
func TestAgent_Start_StopBeforeFirstDial(t *testing.T) {
	var dials int32
	srv := newTestWSServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&dials, 1)
	})
	defer srv.Close()

	agent := newTestAgent(t, toWSURL(srv.URL), newTestRouter(t, map[string]*Route{}))
	agent.Stop() // already stopped before Start runs

	done := make(chan error, 1)
	go func() { done <- agent.Start(context.Background()) }()

	select {
	case err := <-done:
		assert.NoError(t, err, "a stopped agent must exit cleanly")
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return for an already-stopped agent")
	}
	assert.Zero(t, atomic.LoadInt32(&dials), "a stopped agent must not dial")
}

// The same guard applies to a context cancelled before Start: the agent exits
// with the context error rather than opening a connection first.
func TestAgent_Start_CancelledBeforeFirstDial(t *testing.T) {
	var dials int32
	srv := newTestWSServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&dials, 1)
	})
	defer srv.Close()

	agent := newTestAgent(t, toWSURL(srv.URL), newTestRouter(t, map[string]*Route{}))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan error, 1)
	go func() { done <- agent.Start(ctx) }()

	select {
	case err := <-done:
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return for a cancelled context")
	}
	assert.Zero(t, atomic.LoadInt32(&dials), "a cancelled agent must not dial")
}

// A GOAWAY is a planned handover: the agent reconnects after a short jitter
// instead of serving the full reconnect delay, so the plane stays routable.
// With a 30s reconnect delay, only the GOAWAY path can produce a second dial
// inside this test's window.
func TestAgent_Start_GoAwayReconnectsWithoutBackoff(t *testing.T) {
	goAway, err := json.Marshal(messaging.GoAway{
		Type:   messaging.MessageTypeGoAway,
		Reason: "gateway draining",
	})
	require.NoError(t, err)

	var dials int32
	upgrader := websocket.Upgrader{}
	srv := newTestWSServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		atomic.AddInt32(&dials, 1)
		_ = conn.WriteMessage(websocket.TextMessage, goAway)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	defer srv.Close()

	agent := newTestAgent(t, toWSURL(srv.URL), newTestRouter(t, map[string]*Route{}))
	agent.config.ReconnectDelay = 30 * time.Second

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = agent.Start(ctx) }()

	require.Eventually(t, func() bool { return atomic.LoadInt32(&dials) >= 2 },
		5*time.Second, 20*time.Millisecond,
		"GOAWAY must skip the reconnect backoff; the agent never redialled")

	agent.Stop()
}

// silentGatewayServer upgrades the agent's connection and then neither reads
// nor writes, holding the socket open. With no reads the server never answers
// the agent's pings either, so from the agent's side this is indistinguishable
// from a half-open path where a proxy or NAT has dropped the flow silently.
func silentGatewayServer(t *testing.T) *httptest.Server {
	t.Helper()
	release := make(chan struct{})
	srv := newTestWSServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		<-release
	})
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})
	return srv
}

// A gateway that goes silent must not strand the agent. Before the agent
// tracked heartbeats it blocked in ReadMessage on such a connection while the
// gateway, having timed the agent out, reported "no agents" for the plane.
func TestAgent_HandleConnection_SilentGatewayTimesOut(t *testing.T) {
	srv := silentGatewayServer(t)

	agent := newTestAgent(t, toWSURL(srv.URL), newTestRouter(t, map[string]*Route{}))
	agent.config.HeartbeatInterval = 50 * time.Millisecond
	require.NoError(t, agent.connect())
	defer agent.closeConnection()

	returned := make(chan bool, 1)
	go func() { returned <- agent.handleConnection(context.Background()) }()

	select {
	case graceful := <-returned:
		assert.False(t, graceful, "a heartbeat timeout is a lost connection, not a GOAWAY; it must back off")
	case <-time.After(2 * time.Second):
		t.Fatal("agent stayed on a connection the gateway had stopped answering")
	}
}

// The agent's own pings must keep a healthy but otherwise idle connection
// alive. Without them the read deadline would depend on the gateway pinging
// often enough, and a gateway configured with a longer ping interval than
// the agent's timeout would see every agent flap.
func TestAgent_HandleConnection_IdleHealthyConnectionStaysUp(t *testing.T) {
	// Reads (so gorilla answers the agent's pings) but never sends anything.
	srv := newTestWSServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	defer srv.Close()

	agent := newTestAgent(t, toWSURL(srv.URL), newTestRouter(t, map[string]*Route{}))
	agent.config.HeartbeatInterval = 50 * time.Millisecond
	require.NoError(t, agent.connect())

	returned := make(chan struct{})
	go func() {
		agent.handleConnection(context.Background())
		close(returned)
	}()

	// Ten intervals: over three times the read timeout.
	select {
	case <-returned:
		t.Fatal("agent dropped an idle connection whose gateway was still answering pings")
	case <-time.After(500 * time.Millisecond):
	}

	agent.closeConnection()
	<-returned
}

// Every write must carry a deadline. Writers hold a.mu, which reconnecting
// also needs, so one write stuck on a dead peer would otherwise block every
// other response and the reconnect behind it.
func TestAgent_SendHTTPTunnelResponse_SetsWriteDeadline(t *testing.T) {
	mock := &mockConnection{}
	agent := newTestAgent(t, "ws://unused", nil)
	agent.conn = mock

	before := time.Now()
	require.NoError(t, agent.sendHTTPTunnelResponse(&messaging.HTTPTunnelResponse{RequestID: "req-1", StatusCode: 200}))
	require.NoError(t, agent.sendStreamChunk(&messaging.HTTPTunnelStreamChunk{RequestID: "req-1", Data: []byte("x")}))

	mock.mu.Lock()
	defer mock.mu.Unlock()
	require.Len(t, mock.writeDeadlines, 2, "both the response and the stream writer must set a deadline")
	for _, d := range mock.writeDeadlines {
		assert.True(t, d.After(before), "write deadline must be in the future")
		assert.True(t, d.Before(before.Add(writeTimeout+time.Second)), "write deadline must be bounded")
	}
}

// A hung backend must not pin the request goroutine forever: once the
// gateway has given up on the request, the agent should too, and answer.
func TestAgent_HandleHTTPTunnelRequest_BackendTimeout(t *testing.T) {
	mock := &mockConnection{}
	hung := newMockRoute("k8s", "https://kubernetes.svc", func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	agent := newTestAgent(t, "ws://unused", newTestRouter(t, map[string]*Route{"k8s": hung}))
	agent.config.RequestTimeout = 50 * time.Millisecond
	agent.conn = mock

	done := make(chan struct{})
	go func() {
		agent.handleHTTPTunnelRequest(&messaging.HTTPTunnelRequest{
			RequestID: "req-hung", Target: "k8s", Method: "GET", Path: "/api/v1/pods",
		})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("request to a hung backend was never abandoned")
	}

	written := mock.getWrittenMessages()
	require.Len(t, written, 1, "the gateway must still get an answer")
	var got messaging.HTTPTunnelResponse
	require.NoError(t, json.Unmarshal(written[0], &got))
	assert.Equal(t, http.StatusBadGateway, got.StatusCode)
}

// A large message that is slow to arrive is not a dead connection. The gateway
// sends each message as one frame, so no ping or pong can reach the agent
// until it ends; only the bytes arriving show the peer is alive. The frame
// here takes several heartbeat timeouts to deliver and must still be read.
func TestAgent_HandleConnection_SlowFrameDoesNotTimeOut(t *testing.T) {
	payload, err := json.Marshal(messaging.GoAway{Type: messaging.MessageTypeGoAway, Reason: "slow"})
	require.NoError(t, err)
	require.Less(t, len(payload), 126, "test frame uses the one-byte length form")

	release := make(chan struct{})
	srv := newTestWSServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		// Write one unmasked, final text frame by hand, a byte at a time.
		// Nothing else is written or read, so no control frame can refresh
		// the agent's deadline - only the trickle of bytes.
		frame := append([]byte{0x81, byte(len(payload))}, payload...) //nolint:gosec // G115: len(payload) < 126 is checked above
		for _, b := range frame {
			if _, err := conn.NetConn().Write([]byte{b}); err != nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		<-release
	})
	defer func() {
		close(release)
		srv.Close()
	}()

	agent := newTestAgent(t, toWSURL(srv.URL), newTestRouter(t, map[string]*Route{}))
	agent.config.HeartbeatInterval = 50 * time.Millisecond // 150ms timeout; delivery takes ~1s
	require.NoError(t, agent.connect())
	defer agent.closeConnection()

	graceful := agent.handleConnection(context.Background())
	assert.True(t, graceful, "agent gave up on a frame that was still arriving")
}

// failingWriteConnection blocks on reads like blockingConnection but fails
// every write, as a socket does once a write has hit a dead peer.
type failingWriteConnection struct{ blockingConnection }

func (f *failingWriteConnection) WriteMessage(_ int, _ []byte) error {
	return fmt.Errorf("write: broken pipe")
}

// A failed write means the socket can carry no more responses, so the agent
// must drop it and reconnect rather than leave the read loop parked on it.
// Heartbeats are off here, so nothing else would ever end that read.
func TestAgent_WriteFailureClosesConnection(t *testing.T) {
	conn := &failingWriteConnection{blockingConnection{readCh: make(chan struct{})}}
	agent := newTestAgent(t, "ws://unused", newTestRouter(t, map[string]*Route{}))
	agent.conn = conn

	returned := make(chan bool, 1)
	go func() { returned <- agent.handleConnection(context.Background()) }()

	err := agent.sendHTTPTunnelResponse(&messaging.HTTPTunnelResponse{RequestID: "req-1", StatusCode: 200})
	require.ErrorContains(t, err, "broken pipe", "the original write error must reach the caller")

	select {
	case graceful := <-returned:
		assert.False(t, graceful, "a failed write is a lost connection, not a GOAWAY")
	case <-time.After(2 * time.Second):
		t.Fatal("read loop stayed on a connection that can no longer be written to")
	}

	assert.ErrorIs(t, agent.sendHTTPTunnelResponse(&messaging.HTTPTunnelResponse{RequestID: "req-2"}),
		messaging.ErrNotConnected, "later writers must fail fast instead of retrying the dead socket")
}

// pingFailingConnection blocks on reads and fails every control write,
// counting the attempts.
type pingFailingConnection struct {
	blockingConnection
	pings atomic.Int32
}

func (p *pingFailingConnection) WriteControl(_ int, _ []byte, _ time.Time) error {
	p.pings.Add(1)
	return fmt.Errorf("write: broken pipe")
}

// A failed ping must not end the session on its own, nor stop the pinger. A
// ping can fail on a momentary write stall; whether the connection is dead is
// the read deadline's call, which a later successful ping and pong can still
// keep from firing.
func TestAgent_HandleConnection_FailedPingKeepsSession(t *testing.T) {
	conn := &pingFailingConnection{blockingConnection: blockingConnection{readCh: make(chan struct{})}}
	agent := newTestAgent(t, "ws://unused", newTestRouter(t, map[string]*Route{}))
	agent.config.HeartbeatInterval = 10 * time.Millisecond
	agent.conn = conn

	returned := make(chan struct{})
	go func() {
		agent.handleConnection(context.Background())
		close(returned)
	}()

	require.Eventually(t, func() bool { return conn.pings.Load() >= 3 }, 2*time.Second, 5*time.Millisecond,
		"pinger stopped after a failed ping")
	select {
	case <-returned:
		t.Fatal("a failed ping ended the session")
	default:
	}

	agent.closeConnection()
	<-returned
}
