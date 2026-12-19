// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clustergateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openriti-platform/openriti/internal/cluster-agent/messaging"
)

// wirelogsAgentConn is the subset of *AgentConnection that handleWirelogs uses.
type wirelogsAgentConn interface {
	SendRawMessage(data []byte) error
	IsValidForCR(crKey string) bool
}

// getAgentConnectionForWirelogs defers to the server's ConnectionManager.
var getAgentConnectionForWirelogs = func(s *Server, planeIdentifier, crKey string) (wirelogsAgentConn, error) {
	return s.connMgr.GetForCR(planeIdentifier, crKey)
}

// handleWirelogs handles the wirelogs (Cilium Hubble flow) Server-Sent Events endpoint.
// URL: /api/wirelogs/{planeType}/{planeID}/{crNamespace}/{crName}?environment=...&namespace=...[&project=...][&component=...][&releaseLine=...|&allReleaseLines=true]
// project and component are optional Hubble flow filters; when both are omitted
// the stream covers the entire environment.
func (s *Server) handleWirelogs(w http.ResponseWriter, r *http.Request) {
	requestID := getOrGenerateRequestID(r)
	logger := s.logger.With("requestId", requestID)

	// Parse URL: /api/wirelogs/{planeType}/{planeID}/{crNamespace}/{crName}
	path := strings.TrimPrefix(r.URL.Path, "/api/wirelogs/")
	parts := strings.SplitN(path, "/", 4)
	if len(parts) < 4 {
		http.Error(w, "invalid wirelogs URL: expected /api/wirelogs/{planeType}/{planeID}/{crNamespace}/{crName}", http.StatusBadRequest)
		return
	}
	planeType := parts[0]
	planeID := parts[1]
	crNamespace := parts[2]
	crName := parts[3]

	query := r.URL.Query()
	environment := query.Get("environment")
	namespace := query.Get("namespace")
	project := query.Get("project")
	component := query.Get("component")
	releaseLine := query.Get("releaseLine")
	allReleaseLines, _ := strconv.ParseBool(query.Get("allReleaseLines"))
	if environment == "" || namespace == "" {
		http.Error(w, "environment and namespace query parameters are required", http.StatusBadRequest)
		return
	}

	planeIdentifier := fmt.Sprintf("%s/%s", planeType, planeID)
	if crNamespace == crNamespaceClusterPlaceholder {
		crNamespace = ""
	}
	crKey := fmt.Sprintf("%s/%s", crNamespace, crName)

	logger.Info("Wirelogs request received",
		"plane", planeIdentifier,
		"cr", crKey,
		"namespace", namespace,
		"environment", environment,
		"project", project,
		"component", component,
		"releaseLine", releaseLine,
		"allReleaseLines", allReleaseLines,
	)

	flusher, ok := w.(http.Flusher)
	if !ok {
		logger.Error("ResponseWriter does not support flushing; cannot stream SSE")
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	// The http.Server's WriteTimeout is an absolute deadline from when request
	// headers are read; for a long-lived SSE stream it would kill the connection
	// after that deadline regardless of activity. Hence, clear the deadline on this connection only
	// Other endpoints keep the server's default protection.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil {
		logger.Warn("Failed to disable write deadline for SSE stream", "error", err)
	}

	conn, err := getAgentConnectionForWirelogs(s, planeIdentifier, crKey)
	if err != nil {
		logger.Warn("No agent available for wirelogs", "error", err)
		http.Error(w, fmt.Sprintf("no agent available: %v", err), http.StatusServiceUnavailable)
		return
	}

	session := &streamSession{
		requestID:       requestID,
		planeIdentifier: planeIdentifier,
		crKey:           crKey,
		fromAgent:       make(chan *messaging.HTTPTunnelStreamChunk, 256),
		done:            make(chan struct{}),
	}

	s.registerStreamSession(requestID, session)
	defer s.unregisterStreamSession(requestID)

	// Same check as in handleExec: a revocation that ran before the session
	// was registered could not close it.
	if !conn.IsValidForCR(crKey) {
		logger.Warn("CR was revoked while the wirelogs stream was starting")
		http.Error(w, "no agent available: CR is no longer authorized", http.StatusServiceUnavailable)
		return
	}

	agentQuery := wirelogsAgentQuery(namespace, environment, project, component, releaseLine, allReleaseLines)

	streamInit := &messaging.HTTPTunnelStreamInit{
		RequestID:    requestID,
		Target:       "hubble",
		Method:       "GET",
		Path:         "/wirelogs",
		Query:        agentQuery.Encode(),
		IsUpgrade:    true,
		UpgradeProto: "hubble/v1",
	}

	initData, err := json.Marshal(streamInit)
	if err != nil {
		logger.Error("Failed to marshal stream init", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	if err := conn.SendRawMessage(initData); err != nil {
		logger.Error("Failed to send stream init to agent", "error", err)
		http.Error(w, fmt.Sprintf("failed to start stream: %v", err), http.StatusBadGateway)
		return
	}

	logger.Info("Wirelogs stream init sent to agent")

	// Wait for the agent's first chunk (sentinel) before commit to a 200 SSE response.
	select {
	case chunk := <-session.fromAgent:
		if chunk == nil {
			logger.Error("Stream session closed before wirelogs started")
			http.Error(w, "stream closed before start", http.StatusBadGateway)
			return
		}
		if chunk.IsClose {
			logger.Warn("Agent closed wirelogs stream immediately", "data", string(chunk.Data))
			http.Error(w, fmt.Sprintf("agent rejected stream: %s", string(chunk.Data)), http.StatusBadGateway)
			return
		}
		// An agent without release line support ignores releaseLine and would stream every line.
		if releaseLine != "" && !slices.Contains(chunk.Applied, messaging.AppliedReleaseLine) {
			logger.Warn("Agent did not apply the release line filter; closing stream")
			closeAgentStream(conn, requestID)
			http.Error(w, "the data plane's cluster agent does not support filtering wirelogs by release line; upgrade the data plane", http.StatusNotImplemented)
			return
		}
		// Commit to SSE: write headers + flush before any data frames.
		writeSSEHeaders(w)
		flusher.Flush()
		if len(chunk.Data) > 0 {
			if !writeSSEEvent(w, flusher, chunk.Data) {
				return
			}
		}
	case <-time.After(30 * time.Second):
		logger.Error("Timeout waiting for agent to start wirelogs stream")
		http.Error(w, "timeout waiting for agent", http.StatusGatewayTimeout)
		return
	case <-r.Context().Done():
		logger.Info("Client disconnected before stream started")
		return
	case <-session.done:
		// The agent already has the stream init and may still start the
		// stream, so tell it to stop.
		closeAgentStream(conn, requestID)
		http.Error(w, "stream closed before start", http.StatusBadGateway)
		return
	}

	// Notify the agent when the client disconnects (request context canceled),
	// so it can cancel the upstream gRPC stream against hubble-relay.
	go func() {
		<-r.Context().Done()
		closeAgentStream(conn, requestID)
		session.close()
	}()

	// Agent → API server: forward each flow chunk as one SSE event.
	for {
		select {
		case chunk, ok := <-session.fromAgent:
			if !ok || chunk == nil {
				return
			}
			if chunk.IsClose {
				return
			}
			if len(chunk.Data) > 0 {
				if !writeSSEEvent(w, flusher, chunk.Data) {
					return
				}
			}
		case <-session.done:
			return
		case <-r.Context().Done():
			return
		}
	}
}

// wirelogsAgentQuery builds the query of a hubble stream init.
func wirelogsAgentQuery(namespace, environment, project, component, releaseLine string, allReleaseLines bool) url.Values {
	q := url.Values{}
	q.Set("namespace", namespace)
	q.Set("environment", environment)
	for key, value := range map[string]string{"project": project, "component": component, "releaseLine": releaseLine} {
		if value != "" {
			q.Set(key, value)
		}
	}
	if allReleaseLines {
		q.Set("allReleaseLines", strconv.FormatBool(allReleaseLines))
	}
	return q
}

// closeAgentStream asks the agent to end the hubble stream.
func closeAgentStream(conn wirelogsAgentConn, requestID string) {
	closeChunk, _ := json.Marshal(&messaging.HTTPTunnelStreamChunk{
		RequestID: requestID,
		IsClose:   true,
	})
	_ = conn.SendRawMessage(closeChunk)
}

// writeSSEHeaders sets the response headers required for a Server-Sent Events
// stream. Must be called before the first response byte is written.
func writeSSEHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	// Hint to intermediate proxies (e.g. nginx) not to buffer the stream.
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
}

// writeSSEEvent serializes a single payload as one `data:` SSE frame and flushes it.
// Returns false if the write failed and the caller should stop streaming.
func writeSSEEvent(w http.ResponseWriter, flusher http.Flusher, data []byte) bool {
	var buf bytes.Buffer
	for len(data) > 0 {
		idx := bytes.IndexByte(data, '\n')
		if idx < 0 {
			buf.WriteString("data: ")
			buf.Write(data)
			buf.WriteByte('\n')
			break
		}
		buf.WriteString("data: ")
		buf.Write(data[:idx])
		buf.WriteByte('\n')
		data = data[idx+1:]
	}
	buf.WriteByte('\n')
	if _, err := w.Write(buf.Bytes()); err != nil {
		return false
	}
	flusher.Flush()
	return true
}
