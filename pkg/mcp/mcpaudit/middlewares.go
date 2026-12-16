// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package mcpaudit

import (
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

// MiddlewareOptions carries the dependencies NewMiddleware needs.
type MiddlewareOptions struct {
	// Emitter is the single *audit.Emitter shared with the REST adapter, so
	// one policy applies regardless of which surface produced the event.
	// Must not be nil.
	Emitter *audit.Emitter
	// Bindings declares which MCP tools map onto which audited operations,
	// keyed by (tool name, scope) — see audit.MCPBindingKey. apiaudit.MCPBindings()
	// in production.
	Bindings map[audit.MCPBindingKey]audit.MCPBinding
	// When Config.Enabled is false, the returned middleware passes straight
	// through, exactly like an unbound tool.
	Config audit.MiddlewareConfig
}

// NewMiddleware returns the mcp.Middleware that emits one audit event per
// tools/call on a bound tool. This package only builds the middleware — the
// caller (pkg/mcp's NewHTTPServer) owns composing it into the receiving chain
// and must list it first so it wraps outermost (see that file for why).
//
// Returns an error rather than panicking on a misconfigured MiddlewareOptions
// so the caller can fail startup cleanly instead.
func NewMiddleware(opts MiddlewareOptions) (mcp.Middleware, error) {
	if opts.Emitter == nil {
		return nil, errors.New("audit: MiddlewareOptions.Emitter must not be nil")
	}
	for key, b := range opts.Bindings {
		if b.Operation == nil {
			return nil, fmt.Errorf("audit: MCP binding for tool %q scope %q has a nil Operation", key.ToolName, key.Scope)
		}
	}
	return newAuditMiddleware(opts.Emitter, opts.Bindings, opts.Config), nil
}
