// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package mcpaudit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
	"github.com/openriti-platform/openriti/pkg/mcp/tools"
)

// methodCallTool is the MCP method name for tool invocation.
const methodCallTool = "tools/call"

// resourceTypeReleaseLine is the audit resource type of release line operations.
const resourceTypeReleaseLine = "releaseline"

// newAuditMiddleware returns the mcp.Middleware that emits one audit event
// per tools/call on a bound tool. Everything else — initialize, ping,
// tools/list, notifications, and calls to unbound tools — passes through
// untouched and emits nothing; an unbound tool is expected today (not every
// tool is bound to an audit operation yet), not a gap to patch here.
//
// bindings is read-only from here on — required because concurrent
// tools/call invocations on one MCP session run in parallel goroutines
// (verified: mcp/server.go calls jsonrpc2.Async for every tools/call).
func newAuditMiddleware(
	emitter *audit.Emitter, bindings map[audit.MCPBindingKey]audit.MCPBinding, config audit.MiddlewareConfig,
) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (res mcp.Result, err error) {
			if !config.Enabled || method != methodCallTool {
				return next(ctx, method, req)
			}

			toolName := callToolName(req)
			args := parseCallArguments(req)
			binding, bound := resolveBinding(bindings, toolName, args)
			if !bound {
				return next(ctx, method, req)
			}
			op := binding.Operation

			// Seed a placeholder resource (namespace and name) before calling
			// next: a denial never reaches the handler that would set the
			// real UID, so this is the only source of resource.namespace/name
			// on a denied call. Every bound tool takes a namespace_name
			// argument (the same convention pkg/mcp/tools' callToolScope
			// relies on), so it needs no per-operation config. resource.type
			// needs no seed here — it is stamped from op.ResourceType at emit
			// time regardless (see buildEvent).
			resourceName := argFromParsed(args, binding.ResourceArg)
			namespaceName := argFromParsed(args, "namespace_name")
			// nil HTTPInfo: one HTTP request can carry several tools/calls, so
			// the transport's method and path describe none of them.
			ctx, auditData := audit.NewAuditContext(
				ctx, &audit.Resource{Namespace: namespaceName, Name: resourceName}, audit.NewRequestInfo(nil),
			)
			if client := clientInfo(req); client != nil {
				audit.SetMCPClient(ctx, client.Name, client.Version)
			}

			// Seed the hierarchy from the same namespace_name/project_name/
			// component_name/resource_name convention callToolScope uses
			// (pkg/mcp/tools/filter.go), so the audit seed and the MCP authz
			// scope can't drift apart. This is a claim, not a resolved
			// decision — it's what covers a filter-layer denial, which never
			// reaches AuthzChecker.Check (and thus audit.SetHierarchy) at
			// all. A service-layer Check later overrides it with the
			// resolved hierarchy — see audit.SeedHierarchy's doc comment.
			releaseLine := firstArg(args, "release_line", "release_line_name")
			// A release line is its own line, whichever argument names it (create_release_line uses "name").
			if op.ResourceType == resourceTypeReleaseLine && resourceName != "" {
				releaseLine = resourceName
			}
			audit.SeedHierarchy(ctx, audit.Hierarchy{
				Namespace:   namespaceName,
				Project:     argFromParsed(args, "project_name"),
				Component:   argFromParsed(args, "component_name"),
				Resource:    argFromParsed(args, "resource_name"),
				ReleaseLine: releaseLine,
			})

			// A panic in next must still produce an audit record — recover just
			// long enough to emit as a failure, then re-panic. Named returns let
			// this closure see next's real res/err on the non-panic path.
			defer func() {
				if p := recover(); p != nil {
					audit.EmitFromContext(
						ctx, emitter, config.ActorIDClaim, op, audit.SurfaceMCP, audit.ResultFailure,
						auditData, requestHeader(req), "",
					)
					panic(p)
				}
				audit.EmitFromContext(
					ctx, emitter, config.ActorIDClaim, op, audit.SurfaceMCP, resultFor(auditData, res, err),
					auditData, requestHeader(req), "",
				)
			}()

			res, err = next(ctx, method, req)
			return res, err
		}
	}
}

// resultFor classifies a tools/call outcome, letting a handler that called
// audit.SetResult override it, the same precedence the REST middleware applies.
//
// The override exists because classifyResult only sees what survives the
// go-sdk's tools/call dispatch, which turns a handler-returned error into
// CallToolResult.IsError and discards its identity. A server whose only authz
// check lives inside the tool handler (observer's) would otherwise record every
// policy denial as "failure", indistinguishable from a backend outage.
func resultFor(auditData *audit.AuditData, res mcp.Result, err error) audit.Result {
	if auditData.Result != nil {
		return *auditData.Result
	}
	return classifyResult(res, err)
}

// classifyResult maps a tools/call outcome to an audit Result.
// Only ErrForbidden (an authenticated subject the PDP refused) is denied —
// see ResultDenied's doc comment. ErrNoSubject, ErrPDPFailure, any other
// protocol error and a tool-execution error are all failure, so neither a
// missing subject nor a PDP outage is recorded as if the user had actually
// been denied by policy.
//
// This only recognizes denials raised by the MCP-layer authz filter (the
// default: every session unless it opts out via ?filterByAuthz=false — see
// server.QueryParamFilterByAuthz). A denial raised by the service layer
// itself — reachable in a filterByAuthz=false session, where the service
// layer is the only authz enforcement left — reaches here as "failure": the
// go-sdk's tools/call dispatch converts a handler-returned error into
// CallToolResult.IsError before this middleware sees it, discarding the
// original error's identity (e.g. services.ErrForbidden) along the way.
//
// A handler that knows better says so with audit.SetResult, which resultFor
// prefers over this classification — the escape hatch for a server whose only
// authz check is inside the tool handler.
func classifyResult(res mcp.Result, err error) audit.Result {
	switch {
	case errors.Is(err, tools.ErrForbidden):
		return audit.ResultDenied
	case err != nil:
		return audit.ResultFailure
	}
	if result, ok := res.(*mcp.CallToolResult); ok && result != nil && result.IsError {
		return audit.ResultFailure
	}
	return audit.ResultSuccess
}

// resolveBinding looks up toolName's binding, resolving scope for a
// scope-collapsed tool (one MCP tool fanning out to more than one audited
// operation, e.g. a namespace-scoped and a cluster-scoped REST operation)
// before the lookup that needs it — see audit.MCPBindingKey's doc comment.
// args is the call's arguments already parsed by parseCallArguments, shared
// with newAuditMiddleware's own resource-name lookup on the same call so the
// raw JSON is unmarshaled once, not once per argument read from it.
//
// The unscoped key (Scope: "") is tried first: it's the common case (a tool
// bound to exactly one operation), so no scope argument needs extracting for
// the vast majority of bound tools. Only a tool with no unscoped binding
// falls through to resolving scope, defaulting an absent or unrecognized
// value to tools.ScopeNamespace — matching resolveScope's own default in
// pkg/mcp/tools, so a scope-collapsed tool called without an explicit scope
// resolves to the same operation the tool itself would have run.
func resolveBinding(
	bindings map[audit.MCPBindingKey]audit.MCPBinding, toolName string, args map[string]any,
) (audit.MCPBinding, bool) {
	if b, ok := bindings[audit.MCPBindingKey{ToolName: toolName}]; ok {
		return b, true
	}
	scope := tools.ScopeNamespace
	if argFromParsed(args, "scope") == tools.ScopeCluster {
		scope = tools.ScopeCluster
	}
	b, ok := bindings[audit.MCPBindingKey{ToolName: toolName, Scope: scope}]
	return b, ok
}

// callToolName extracts the tool name from a tools/call Request. Mirrors
// pkg/mcp/tools' unexported callToolName — duplicated rather than exported
// across packages for a two-line helper.
func callToolName(req mcp.Request) string {
	if req == nil {
		return ""
	}
	if p, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && p != nil {
		return p.Name
	}
	return ""
}

// parseCallArguments unmarshals a tools/call request's raw JSON arguments
// once, so a call needing more than one argument out of it — resolveBinding's
// "scope" and newAuditMiddleware's resource-name argument both come from the
// same request — doesn't re-parse the same bytes per argument. Returns nil if
// req is nil, carries no arguments, or the arguments aren't valid JSON.
func parseCallArguments(req mcp.Request) map[string]any {
	if req == nil {
		return nil
	}
	params, ok := req.GetParams().(*mcp.CallToolParamsRaw)
	if !ok || params == nil || len(params.Arguments) == 0 {
		return nil
	}
	var raw map[string]any
	if err := json.Unmarshal(params.Arguments, &raw); err != nil {
		return nil
	}
	return raw
}

// argFromParsed reads the named field out of args, as returned by
// parseCallArguments. Returns "" if the argument is absent or not a string.
func argFromParsed(args map[string]any, argName string) string {
	if v, ok := args[argName].(string); ok {
		return v
	}
	return ""
}

// firstArg returns the first of the named string arguments that is set.
func firstArg(args map[string]any, argNames ...string) string {
	for _, name := range argNames {
		if v := argFromParsed(args, name); v != "" {
			return v
		}
	}
	return ""
}

// extractResourceArg reads the named field out of a tools/call request's raw
// JSON arguments. Returns "" if the argument is absent or not a string.
func extractResourceArg(req mcp.Request, argName string) string {
	if argName == "" {
		return ""
	}
	return argFromParsed(parseCallArguments(req), argName)
}

// clientInfo returns the calling client's self-reported identity: the
// per-request io.modelcontextprotocol/clientInfo under 2026-07-28, else the
// initialize handshake's clientInfo. Returns nil when the client sent none.
func clientInfo(req mcp.Request) *mcp.Implementation {
	r, ok := req.(interface{ ClientInfo() *mcp.Implementation })
	if !ok {
		return nil
	}
	return r.ClientInfo()
}

// requestHeader returns the HTTP header carrying this specific tools/call —
// req.GetExtra().Header is the live header map of the POST carrying that
// call, not a session-level or cached value. Returns nil (not an error) when
// unavailable, e.g. a unit test that constructs a bare *mcp.ServerRequest.
func requestHeader(req mcp.Request) http.Header {
	if req == nil {
		return nil
	}
	extra := req.GetExtra()
	if extra == nil {
		return nil
	}
	return extra.Header
}
