// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	authz "github.com/openriti-platform/openriti/internal/authz/core"
	gatewayClient "github.com/openriti-platform/openriti/internal/clients/gateway"
	"github.com/openriti-platform/openriti/internal/controller"
	svcpkg "github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/releaseline"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

// responseWriterUnwrapper is implemented by a ResponseWriter wrapper that
// exposes the writer it wraps — the same interface http.ResponseController
// looks for (net/http.rwUnwrapper), duplicated here since it's unexported.
type responseWriterUnwrapper interface {
	Unwrap() http.ResponseWriter
}

// findFlusher walks w's Unwrap() chain looking for an http.Flusher, without
// invoking it — the same lookup http.ResponseController performs internally
// for Flush(), exposed here as a pure capability check so callers can fail
// fast before writing any response header.
func findFlusher(w http.ResponseWriter) (http.Flusher, bool) {
	for {
		if f, ok := w.(http.Flusher); ok {
			return f, true
		}
		u, ok := w.(responseWriterUnwrapper)
		if !ok {
			return nil, false
		}
		w = u.Unwrap()
	}
}

// RFC1123 DNS label (the k8s name form accepted by the gateway).
var wirelogsNameRE = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

const wirelogsMaxNameLen = 63

var errWirelogsReleaseLineNotFound = errors.New("release line not found")

// wirelogsFilter holds the optional filters of a wirelogs request.
type wirelogsFilter struct {
	project         string
	component       string
	releaseLine     string
	allReleaseLines bool
}

// WirelogsHandler streams Cilium Hubble flow events for an environment (optionally filtered by project/component)
// as a Server-Sent Events response.
type WirelogsHandler struct {
	k8sClient      client.Client
	gatewayClient  *gatewayClient.Client
	gatewayURL     string
	gatewayTLSConf *tls.Config
	authzChecker   *svcpkg.AuthzChecker
	httpClient     *http.Client
	logger         *slog.Logger
}

// NewWirelogsHandler creates a new wirelogs handler and uses its own *http.Client
// (rather than the shared gatewayClient httpClient)
// because the gateway client applies a request-level timeout that is incompatible with the long-lived SSE stream
func NewWirelogsHandler(k8sClient client.Client, gwClient *gatewayClient.Client, gatewayURL string, gwTLSConf *tls.Config, authzChecker *svcpkg.AuthzChecker, logger *slog.Logger) *WirelogsHandler {
	return &WirelogsHandler{
		k8sClient:      k8sClient,
		gatewayClient:  gwClient,
		gatewayURL:     gatewayURL,
		gatewayTLSConf: gwTLSConf,
		authzChecker:   authzChecker,
		httpClient: &http.Client{
			// No Client.Timeout: SSE streams are long-lived and a request-level deadline
			// would abort them mid-stream. Bound the pre-stream phases via Transport timeouts.
			Transport: &http.Transport{
				TLSClientConfig: gwTLSConf,
				DialContext: (&net.Dialer{
					Timeout:   5 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				TLSHandshakeTimeout:   5 * time.Second,
				ResponseHeaderTimeout: 30 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
				IdleConnTimeout:       90 * time.Second,
			},
		},
		logger: logger.With("component", "wirelogs-handler"),
	}
}

// ServeHTTP authorizes the caller, resolves the target data plane, and proxies
// the gateway's SSE stream to the client.
// URL: /api/v1/namespaces/{namespace}/environments/{environment}/wirelogs?project=&component=&releaseLine=&allReleaseLines=
func (h *WirelogsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	namespace, environment, ok := parseWirelogsPath(r)
	if !ok {
		http.Error(w, "invalid wirelogs URL: expected /api/v1/namespaces/{namespace}/environments/{environment}/wirelogs", http.StatusBadRequest)
		return
	}

	filter, err := parseWirelogsFilter(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !isWirelogsName(namespace) {
		http.Error(w, "invalid namespace parameter", http.StatusBadRequest)
		return
	}
	if !isWirelogsName(environment) {
		http.Error(w, "invalid environment parameter", http.StatusBadRequest)
		return
	}
	project, component, releaseLine := filter.project, filter.component, filter.releaseLine

	checkReq := wirelogsCheckRequest(namespace, environment, project, component, releaseLine)

	// The middleware's pre-handler seed can't fill resource.namespace for
	// this route (its path parameter isn't "namespaceName"), so set it here
	// — after validation, so a malformed value never reaches the record.
	//
	// The environment is this route's scope rather than the target object's
	// name, so it goes in the hierarchy. Taken from the check request so both
	// carry one value, and written before the ownership 403 below, which is a
	// denial that never reaches the check that would otherwise record it.
	audit.SetResource(r.Context(), &audit.Resource{Namespace: namespace})
	audit.SetHierarchy(r.Context(), audit.Hierarchy{
		Namespace:   namespace,
		Environment: checkReq.Context.Resource.Environment,
		ReleaseLine: checkReq.Context.Resource.ReleaseLine,
	})

	ctx := r.Context()
	logger := h.logger.With(
		"namespace", namespace,
		"environment", environment,
		"project", project,
		"component", component,
		"releaseLine", releaseLine,
		"allReleaseLines", filter.allReleaseLines,
	)

	if h.authzChecker == nil {
		logger.Error("Authorization checker not configured")
		http.Error(w, "authorization not configured", http.StatusInternalServerError)
		return
	}

	// When a component filter is supplied, require it to be owned by the requested
	// project and authorize against the component's real owning project.
	if component != "" {
		ownerProject, err := h.resolveComponentProject(ctx, namespace, component)
		if err != nil {
			logger.Warn("Failed to resolve component for wirelogs", "error", err)
			http.Error(w, fmt.Sprintf("failed to resolve component: %v", err), http.StatusBadRequest)
			return
		}
		if ownerProject != project {
			logger.Warn("requested project does not own the target component; denying",
				"requestedProject", project, "ownerProject", ownerProject)
			http.Error(w, "you do not have permission to view wirelogs for this scope", http.StatusForbidden)
			return
		}
	}

	if err := h.authzChecker.Check(ctx, checkReq); err != nil {
		if errors.Is(err, svcpkg.ErrForbidden) {
			http.Error(w, "you do not have permission to view wirelogs for this scope", http.StatusForbidden)
			return
		}
		logger.Error("Authorization check failed", "error", err)
		http.Error(w, "authorization check failed", http.StatusInternalServerError)
		return
	}

	// After authz, so unauthorized callers can't probe which lines exist.
	if releaseLine != "" {
		if err := h.checkReleaseLine(ctx, namespace, project, component, releaseLine); err != nil {
			if errors.Is(err, errWirelogsReleaseLineNotFound) {
				http.Error(w, fmt.Sprintf("release line %q not found for component %q", releaseLine, component), http.StatusNotFound)
				return
			}
			logger.Error("Failed to look up release line for wirelogs", "error", err)
			http.Error(w, "failed to look up release line", http.StatusInternalServerError)
			return
		}
	}

	h.proxyWirelogsStream(ctx, w, logger, namespace, environment, filter)
}

// parseWirelogsFilter reads and validates the filters of a wirelogs request.
func parseWirelogsFilter(query url.Values) (wirelogsFilter, error) {
	filter := wirelogsFilter{project: query.Get("project"), component: query.Get("component")}
	rawReleaseLine := query.Get("releaseLine")
	if v := query.Get("allReleaseLines"); v != "" {
		all, err := strconv.ParseBool(v)
		if err != nil {
			return filter, errors.New("invalid allReleaseLines parameter")
		}
		filter.allReleaseLines = all
	}

	switch {
	case filter.component != "" && filter.project == "":
		return filter, errors.New("component filter requires project filter")
	case (rawReleaseLine != "" || filter.allReleaseLines) && filter.component == "":
		return filter, errors.New("releaseLine and allReleaseLines require component filter")
	case rawReleaseLine != "" && filter.allReleaseLines:
		return filter, errors.New("set releaseLine or allReleaseLines, not both")
	}
	filter.releaseLine = releaseline.Normalize(rawReleaseLine)

	for _, p := range []struct{ name, value string }{
		{"project", filter.project},
		{"component", filter.component},
		{"releaseLine", filter.releaseLine},
	} {
		if p.value != "" && !isWirelogsName(p.value) {
			return filter, fmt.Errorf("invalid %s parameter", p.name)
		}
	}
	return filter, nil
}

// isWirelogsName reports whether s is a k8s name the gateway accepts.
func isWirelogsName(s string) bool {
	return len(s) <= wirelogsMaxNameLen && wirelogsNameRE.MatchString(s)
}

// proxyWirelogsStream resolves the target data plane and proxies the gateway's
// SSE stream to the client.
func (h *WirelogsHandler) proxyWirelogsStream(ctx context.Context, w http.ResponseWriter, logger *slog.Logger, namespace, environment string, filter wirelogsFilter) {
	plane, err := h.resolvePlane(ctx, namespace, environment)
	if err != nil {
		logger.Error("Failed to resolve data plane for wirelogs", "error", err)
		http.Error(w, fmt.Sprintf("failed to resolve data plane: %v", err), http.StatusBadRequest)
		return
	}

	logger = logger.With("planeType", plane.planeType, "planeID", plane.planeID)

	flusher, ok := findFlusher(w)
	if !ok {
		logger.Error("ResponseWriter does not support flushing; cannot stream SSE")
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	rc := http.NewResponseController(w)
	// The http.Server's WriteTimeout is an absolute deadline from when request
	// headers are read; for a long-lived SSE stream it would kill the connection
	// after that deadline regardless of activity. Hence, clear the deadline on this connection only
	// Other endpoints keep the server's default protection.
	if err := rc.SetWriteDeadline(time.Time{}); err != nil {
		logger.Warn("Failed to disable write deadline for SSE stream", "error", err)
	}

	gwURL, err := h.buildGatewayWirelogsURL(plane, namespace, environment, filter)
	if err != nil {
		logger.Error("Failed to build gateway wirelogs URL", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	gwReq, err := http.NewRequestWithContext(ctx, http.MethodGet, gwURL, nil)
	if err != nil {
		logger.Error("Failed to build gateway request", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	gwReq.Header.Set("Accept", "text/event-stream")

	resp, err := h.httpClient.Do(gwReq)
	if err != nil {
		logger.Error("Failed to connect to gateway wirelogs endpoint", "error", err)
		http.Error(w, fmt.Sprintf("failed to connect to data plane: %v", err), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		logger.Error("Gateway returned non-OK status", "status", resp.StatusCode, "body", string(body))
		status := resp.StatusCode
		if status < 400 || status >= 600 {
			status = http.StatusBadGateway
		}
		http.Error(w, fmt.Sprintf("gateway error: %s", strings.TrimSpace(string(body))), status)
		return
	}

	// Commit to SSE: write headers (no Content-Length, force flush on each chunk).
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-cache, no-transform")
	hdr.Set("Connection", "keep-alive")
	hdr.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	logger.Info("Wirelogs SSE stream started")

	// The gateway already emits valid SSE framing; flush after every chunk so events arrive without buffering.
	if _, err := io.Copy(&sseFlushingWriter{w: w, flusher: flusher}, resp.Body); err != nil {
		if !errors.Is(err, context.Canceled) {
			logger.Debug("Wirelogs stream ended with error", "error", err)
		}
	}
}

// sseFlushingWriter flushes the underlying ResponseWriter after each write.
type sseFlushingWriter struct {
	w       http.ResponseWriter
	flusher http.Flusher
}

func (fw *sseFlushingWriter) Write(p []byte) (int, error) {
	n, err := fw.w.Write(p)
	if err == nil {
		fw.flusher.Flush()
	}
	return n, err
}

// wirelogsCheckRequest derives the most-specific authz scope from the supplied filters. The environment
// is always exposed via Context so CEL policies can scope per-environment.
func wirelogsCheckRequest(namespace, environment, project, component, releaseLine string) svcpkg.CheckRequest {
	envAttr := svcpkg.FormatDualScopedResourceName(namespace, environment, false)
	authzCtx := authz.Context{Resource: authz.ResourceAttribute{Environment: envAttr, ReleaseLine: releaseLine}}

	switch {
	case component != "":
		return svcpkg.CheckRequest{
			Action:       authz.ActionViewWirelogs,
			ResourceType: "component",
			ResourceID:   component,
			Hierarchy: authz.ResourceHierarchy{
				Namespace: namespace,
				Project:   project,
				Component: component,
			},
			Context: authzCtx,
		}
	case project != "":
		return svcpkg.CheckRequest{
			Action:       authz.ActionViewWirelogs,
			ResourceType: "project",
			ResourceID:   project,
			Hierarchy: authz.ResourceHierarchy{
				Namespace: namespace,
				Project:   project,
			},
			Context: authzCtx,
		}
	default:
		return svcpkg.CheckRequest{
			Action:       authz.ActionViewWirelogs,
			ResourceType: "environment",
			ResourceID:   environment,
			Hierarchy:    authz.ResourceHierarchy{Namespace: namespace},
			Context:      authzCtx,
		}
	}
}

// resolveComponentProject returns the owning project of the named component.
func (h *WirelogsHandler) resolveComponentProject(ctx context.Context, namespace, component string) (string, error) {
	comp := &openritiv1alpha1.Component{}
	if err := h.k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: component}, comp); err != nil {
		if apierrors.IsNotFound(err) {
			return "", fmt.Errorf("component %q not found in namespace %q", component, namespace)
		}
		return "", fmt.Errorf("failed to look up component %q: %w", component, err)
	}
	if comp.Spec.Owner.ProjectName == "" {
		return "", fmt.Errorf("component %q has no owning project", component)
	}
	return comp.Spec.Owner.ProjectName, nil
}

// checkReleaseLine returns errWirelogsReleaseLineNotFound unless releaseLine is a line of the component.
func (h *WirelogsHandler) checkReleaseLine(ctx context.Context, namespace, project, component, releaseLine string) error {
	rl := &openritiv1alpha1.ReleaseLine{}
	if err := h.k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: releaseLine}, rl); err != nil {
		if apierrors.IsNotFound(err) {
			return errWirelogsReleaseLineNotFound
		}
		return fmt.Errorf("failed to look up release line %q: %w", releaseLine, err)
	}
	if rl.Spec.Owner.ProjectName != project || rl.Spec.Owner.ComponentName != component {
		return errWirelogsReleaseLineNotFound
	}
	return nil
}

// resolvePlane resolves the data plane for an environment.
func (h *WirelogsHandler) resolvePlane(ctx context.Context, namespace, environment string) (execPlaneInfo, error) {
	env := &openritiv1alpha1.Environment{}
	if err := h.k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: environment}, env); err != nil {
		return execPlaneInfo{}, fmt.Errorf("environment %q not found: %w", environment, err)
	}
	if env.Spec.DataPlaneRef == nil {
		return execPlaneInfo{}, fmt.Errorf("environment %q has no data plane reference", environment)
	}

	dpResult, err := controller.GetDataPlaneFromRef(ctx, h.k8sClient, env.Namespace, env.Spec.DataPlaneRef)
	if err != nil {
		return execPlaneInfo{}, fmt.Errorf("failed to resolve data plane: %w", err)
	}

	plane := resolveExecPlaneInfo(dpResult)
	if plane.planeID == "" {
		return execPlaneInfo{}, fmt.Errorf("failed to determine plane ID for environment %q", environment)
	}
	return plane, nil
}

// buildGatewayWirelogsURL constructs the HTTPS URL for the gateway wirelogs SSE endpoint.
func (h *WirelogsHandler) buildGatewayWirelogsURL(plane execPlaneInfo, namespace, environment string, filter wirelogsFilter) (string, error) {
	u, err := url.Parse(h.gatewayURL)
	if err != nil {
		return "", err
	}

	// Normalize any leftover ws/wss schemes to their HTTP equivalents so callers
	// passing the gateway base URL in either form Just Work.
	switch u.Scheme {
	case "wss":
		u.Scheme = "https"
	case "ws":
		u.Scheme = "http"
	}

	u.Path = fmt.Sprintf("/api/wirelogs/%s/%s/%s/%s",
		plane.planeType, plane.planeID, plane.crNamespace, plane.crName)

	q := u.Query()
	q.Set("namespace", namespace)
	q.Set("environment", environment)
	if filter.project != "" {
		q.Set("project", filter.project)
	}
	if filter.component != "" {
		q.Set("component", filter.component)
	}
	if filter.releaseLine != "" {
		q.Set("releaseLine", filter.releaseLine)
	}
	if filter.allReleaseLines {
		q.Set("allReleaseLines", "true")
	}
	u.RawQuery = q.Encode()

	return u.String(), nil
}

// parseWirelogsPath extracts (namespace, environment) from the request path.
// Expected form: /api/v1/namespaces/{namespace}/environments/{environment}/wirelogs
func parseWirelogsPath(r *http.Request) (namespace, environment string, ok bool) {
	namespace = r.PathValue("namespace")
	environment = r.PathValue("environment")
	if namespace != "" && environment != "" {
		return namespace, environment, true
	}

	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 7 {
		return "", "", false
	}
	if parts[0] != "api" || parts[1] != "v1" || parts[2] != "namespaces" || parts[4] != "environments" || parts[6] != "wirelogs" {
		return "", "", false
	}
	if parts[3] == "" || parts[5] == "" {
		return "", "", false
	}
	return parts[3], parts[5], true
}
