// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package service

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/openchoreo/openchoreo/internal/observer/config"
	"github.com/openchoreo/openchoreo/internal/releaseline"
)

// tokenCache holds the OAuth2 access token with its expiration
type tokenCache struct {
	token     string
	expiresAt time.Time
}

var (
	ErrResourceNotFound = errors.New("resource not found")
	ErrScopeAuthFailed  = errors.New("observer scope resolution auth failed")
)

// clientAssertionType is the RFC 7523 assertion type for JWT client authentication.
const clientAssertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

// NotFoundError names a search scope resource that does not exist. It matches ErrResourceNotFound.
type NotFoundError struct {
	// Kind is the resource kind, such as "component" or "release line".
	Kind string
	Name string
}

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("%s %q not found", e.Kind, e.Name)
}

// Is reports a NotFoundError as ErrResourceNotFound.
func (e *NotFoundError) Is(target error) bool {
	return target == ErrResourceNotFound
}

// namedNotFound puts the kind and name of a missing resource in front of a not found error.
func namedNotFound(err error, kind, name string) error {
	if !errors.Is(err, ErrResourceNotFound) {
		return err
	}
	return fmt.Errorf("%w: %w", &NotFoundError{Kind: kind, Name: name}, err)
}

// ResourceUIDResolver provides methods to resolve resource names to UIDs
// by calling the openchoreo-api with OAuth2 client credentials authentication.
type ResourceUIDResolver struct {
	config     *config.UIDResolverConfig
	httpClient *http.Client
	logger     *slog.Logger

	// Token cache (thread-safe)
	tokenMu    sync.RWMutex
	tokenEntry *tokenCache
}

// NewResourceUIDResolver creates a new ResourceUIDResolver instance
func NewResourceUIDResolver(cfg *config.UIDResolverConfig, logger *slog.Logger) *ResourceUIDResolver {
	if cfg == nil {
		cfg = &config.UIDResolverConfig{}
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 30 * time.Second
	}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: cfg.TLSInsecureSkipVerify, //nolint:gosec // G402: Configurable for development
		},
	}

	return &ResourceUIDResolver{
		config: cfg,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   cfg.Timeout,
		},
		logger: logger,
	}
}

// GetNamespaceUID resolves a namespace name to its UID.
func (r *ResourceUIDResolver) GetNamespaceUID(ctx context.Context, namespaceName string) (string, error) {
	if namespaceName == "" {
		return "", nil
	}

	// Call API: GET /api/v1/namespaces/{namespaceName}
	path := fmt.Sprintf("/api/v1/namespaces/%s", url.PathEscape(namespaceName))
	uid, err := r.fetchResourceUID(ctx, path)
	if err != nil {
		return "", fmt.Errorf("failed to resolve namespace UID for namespace %q: %w", namespaceName,
			namedNotFound(err, "namespace", namespaceName))
	}

	return uid, nil
}

// GetProjectUID resolves a project name to its UID within a namespace.
func (r *ResourceUIDResolver) GetProjectUID(ctx context.Context, namespaceName, projectName string) (string, error) {
	if projectName == "" {
		return "", nil
	}

	// Call API: GET /api/v1/namespaces/{ns}/projects/{projectName}
	path := fmt.Sprintf("/api/v1/namespaces/%s/projects/%s",
		url.PathEscape(namespaceName),
		url.PathEscape(projectName))
	uid, err := r.fetchResourceUID(ctx, path)
	if err != nil {
		return "", fmt.Errorf(
			"failed to resolve project UID for namespace %q project %q: %w",
			namespaceName,
			projectName,
			namedNotFound(err, "project", projectName),
		)
	}

	return uid, nil
}

// GetComponentUID resolves a component name to its UID within a namespace and
// project. A component the named project does not own is not found, the same as
// one that does not exist.
func (r *ResourceUIDResolver) GetComponentUID(
	ctx context.Context,
	namespaceName, projectName, componentName string,
) (string, error) {
	if componentName == "" {
		return "", nil
	}

	// Call API: GET /api/v1/namespaces/{ns}/components/{componentName}
	path := fmt.Sprintf("/api/v1/namespaces/%s/components/%s",
		url.PathEscape(namespaceName),
		url.PathEscape(componentName))
	res, err := r.fetchResource(ctx, path)
	if err != nil {
		return "", fmt.Errorf(
			"failed to resolve component UID for namespace %q project %q component %q: %w",
			namespaceName,
			projectName,
			componentName,
			namedNotFound(err, "component", componentName),
		)
	}

	// This resolves a component "within a namespace and project", and components
	// are namespace-scoped -- the name alone addresses one whatever project the
	// caller named. Returning a component owned by a different project than the one
	// asked for would not answer the question, so projectName is checked rather
	// than carried only into the error message.
	//
	// It matters beyond tidiness because callers pass the pair through from a
	// request, and the authorization decision is made on that same unverified pair:
	// a project-scoped grant matches every component path beneath it by prefix. A
	// resolver that ignored the project would hand back a UID the grant never
	// covered.
	if owner := strings.TrimSpace(res.ownerProject); owner != "" &&
		projectName != "" && owner != projectName {
		return "", fmt.Errorf(
			"%w: component %q in namespace %q belongs to project %q, not %q",
			&NotFoundError{Kind: "component", Name: componentName}, componentName, namespaceName, owner, projectName,
		)
	}

	return res.uid, nil
}

// GetResourceUID resolves a Resource name to its UID within a namespace and project. A Resource
// the named project does not own is not found, the same as one that does not exist, for the
// reason GetComponentUID gives.
func (r *ResourceUIDResolver) GetResourceUID(
	ctx context.Context,
	namespaceName, projectName, resourceName string,
) (string, error) {
	if resourceName == "" {
		return "", nil
	}

	// Call API: GET /api/v1/namespaces/{ns}/resources/{resourceName}
	path := fmt.Sprintf("/api/v1/namespaces/%s/resources/%s",
		url.PathEscape(namespaceName),
		url.PathEscape(resourceName))
	res, err := r.fetchResource(ctx, path)
	if err != nil {
		return "", fmt.Errorf(
			"failed to resolve resource UID for namespace %q project %q resource %q: %w",
			namespaceName,
			projectName,
			resourceName,
			namedNotFound(err, "resource", resourceName),
		)
	}

	// Compared as stored: the schema accepts a whitespace-only owner, which trimming would
	// turn into "no owner" and so into a match for every project.
	if owner := res.ownerProject; owner != "" &&
		projectName != "" && owner != projectName {
		return "", fmt.Errorf(
			"%w: resource %q in namespace %q belongs to project %q, not %q",
			&NotFoundError{Kind: "resource", Name: resourceName}, resourceName, namespaceName, owner, projectName,
		)
	}

	return res.uid, nil
}

// GetEnvironmentUID resolves an environment name to its UID within a namespace.
func (r *ResourceUIDResolver) GetEnvironmentUID(ctx context.Context, namespaceName, environmentName string) (string, error) {
	if environmentName == "" {
		return "", nil
	}

	// Call API: GET /api/v1/namespaces/{ns}/environments/{environmentName}
	path := fmt.Sprintf("/api/v1/namespaces/%s/environments/%s",
		url.PathEscape(namespaceName),
		url.PathEscape(environmentName))
	uid, err := r.fetchResourceUID(ctx, path)
	if err != nil {
		return "", fmt.Errorf(
			"failed to resolve environment UID for namespace %q environment %q: %w",
			namespaceName,
			environmentName,
			namedNotFound(err, "environment", environmentName),
		)
	}

	return uid, nil
}

// Environment is one environment of a namespace, as a caller choosing which
// environment to report on needs it.
type Environment struct {
	Name         string
	IsProduction bool
}

// environmentListPageSize is the API's maximum page size, and
// environmentListMaxPages bounds the paging so a cursor that never ends cannot
// spin the request. Running out of pages is an error rather than a short list: a
// production environment on a page not read would go unnoticed.
const (
	environmentListPageSize = 100
	environmentListMaxPages = 10
)

// ListEnvironments lists the environments of a namespace in the order the API
// returns them. It returns an error rather than a partial or repeated list: a
// cursor that does not advance would list the same environments again, and a
// production environment listed twice reads as two of them.
func (r *ResourceUIDResolver) ListEnvironments(ctx context.Context, namespaceName string) ([]Environment, error) {
	var out []Environment
	cursor := ""
	seen := map[string]bool{}
	for page := 0; page < environmentListMaxPages; page++ {
		query := url.Values{"limit": {fmt.Sprint(environmentListPageSize)}}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		path := fmt.Sprintf("/api/v1/namespaces/%s/environments?%s",
			url.PathEscape(namespaceName), query.Encode())
		body, err := r.fetchBody(ctx, path)
		if err != nil {
			return nil, fmt.Errorf("failed to list environments of namespace %q: %w", namespaceName,
				namedNotFound(err, "namespace", namespaceName))
		}

		var response struct {
			Items []struct {
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
				Spec struct {
					IsProduction bool `json:"isProduction"`
				} `json:"spec"`
			} `json:"items"`
			Pagination struct {
				NextCursor string `json:"nextCursor"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(body, &response); err != nil {
			return nil, fmt.Errorf("failed to decode response: %w", err)
		}
		for _, item := range response.Items {
			out = append(out, Environment{Name: item.Metadata.Name, IsProduction: item.Spec.IsProduction})
		}
		next := response.Pagination.NextCursor
		if next == "" {
			return out, nil
		}
		if seen[next] {
			return nil, fmt.Errorf("failed to list environments of namespace %q: the API returned cursor %q again",
				namespaceName, next)
		}
		seen[next] = true
		cursor = next
	}
	return nil, fmt.Errorf("failed to list environments of namespace %q: more than %d pages",
		namespaceName, environmentListMaxPages)
}

// ReleaseLineScope is the release line part of a component search scope, resolved to UIDs.
// The zero value covers the component's main line, and a scope without a component covers
// every line.
type ReleaseLineScope struct {
	// UID restricts the scope to one release line.
	UID string
	// All covers every line of the component.
	All bool
}

// ResolveReleaseLineScope resolves the release line of a component search scope. Without a line, a
// component scope covers its main line, as it did before release lines, and allLines covers every
// line.
func (r *ResourceUIDResolver) ResolveReleaseLineScope(
	ctx context.Context, namespaceName, componentName, releaseLineName string, allLines bool,
) (ReleaseLineScope, error) {
	return resolveReleaseLineScope(ctx, r, namespaceName, componentName, releaseLineName, allLines)
}

// releaseLineUIDResolver resolves a component's release line name to its UID.
type releaseLineUIDResolver interface {
	GetReleaseLineUID(ctx context.Context, namespaceName, componentName, releaseLineName string) (string, error)
}

func resolveReleaseLineScope(
	ctx context.Context, r releaseLineUIDResolver, namespaceName, componentName, releaseLineName string, allLines bool,
) (ReleaseLineScope, error) {
	if releaseLineName == "" || releaseLineName == releaseline.MainLine {
		return ReleaseLineScope{All: allLines && componentName != ""}, nil
	}
	uid, err := r.GetReleaseLineUID(ctx, namespaceName, componentName, releaseLineName)
	return ReleaseLineScope{UID: uid}, err
}

// CheckReleaseLineApplied returns ErrReleaseLineNotSupported, naming the adapter, when the scope
// needs release line support that the adapter did not confirm. An adapter without it matches the
// main line only, which is still every line of a component without release lines.
func (r *ResourceUIDResolver) CheckReleaseLineApplied(
	ctx context.Context, namespaceName, componentName string, lines ReleaseLineScope, applied bool, adapter string,
) error {
	if applied || (lines.UID == "" && !lines.All) {
		return nil
	}
	if lines.UID == "" {
		hasLines, err := r.HasReleaseLines(ctx, namespaceName, componentName)
		if err != nil {
			return err
		}
		if !hasLines {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrReleaseLineNotSupported, adapter)
}

// GetReleaseLineUID resolves a component's release line name to its UID. A line of another
// component is not found, the same as one that does not exist. The main line has no UID.
func (r *ResourceUIDResolver) GetReleaseLineUID(ctx context.Context, namespaceName, componentName, releaseLineName string) (string, error) {
	if releaseLineName == "" || releaseLineName == releaseline.MainLine {
		return "", nil
	}

	// Call API: GET /api/v1/namespaces/{ns}/components/{componentName}/releaselines/{releaseLineName}
	path := fmt.Sprintf("/api/v1/namespaces/%s/components/%s/releaselines/%s",
		url.PathEscape(namespaceName),
		url.PathEscape(componentName),
		url.PathEscape(releaseLineName))
	uid, err := r.fetchResourceUID(ctx, path)
	if err != nil {
		return "", fmt.Errorf(
			"failed to resolve release line UID for namespace %q component %q release line %q: %w",
			namespaceName,
			componentName,
			releaseLineName,
			namedNotFound(err, "release line", releaseLineName),
		)
	}

	return uid, nil
}

// HasReleaseLines reports whether a component has release lines besides its main line.
func (r *ResourceUIDResolver) HasReleaseLines(ctx context.Context, namespaceName, componentName string) (bool, error) {
	// The first page lists the main line first, so a limit of one returns at most one other line.
	path := fmt.Sprintf("/api/v1/namespaces/%s/components/%s/releaselines?limit=1",
		url.PathEscape(namespaceName),
		url.PathEscape(componentName))
	body, err := r.fetchBody(ctx, path)
	if err != nil {
		return false, fmt.Errorf("failed to list release lines of component %q in namespace %q: %w", componentName, namespaceName,
			namedNotFound(err, "component", componentName))
	}

	var response struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return false, fmt.Errorf("failed to decode response: %w", err)
	}
	for _, item := range response.Items {
		if item.Metadata.Name != releaseline.MainLine {
			return true, nil
		}
	}
	return false, nil
}

// fetchResourceUID makes an HTTP GET request to the openchoreo-api and extracts data.uid
// resolvedResource is what a scope lookup reads back: the UID the store is keyed
// by, and for a component the project that owns it, which is the only authority
// on which project a component is actually in.
type resolvedResource struct {
	uid          string
	ownerProject string
}

func (r *ResourceUIDResolver) fetchResource(ctx context.Context, path string) (resolvedResource, error) {
	body, err := r.fetchBody(ctx, path)
	if err != nil {
		return resolvedResource{}, err
	}

	var response struct {
		Metadata struct {
			UID string `json:"uid"`
		} `json:"metadata"`
		Spec struct {
			Owner struct {
				ProjectName string `json:"projectName"`
			} `json:"owner"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return resolvedResource{}, fmt.Errorf("failed to decode response: %w", err)
	}
	if response.Metadata.UID == "" {
		return resolvedResource{}, fmt.Errorf("uid not found in response")
	}

	r.logger.Debug("Resolved resource UID", "path", path, "uid", response.Metadata.UID)
	return resolvedResource{
		uid:          response.Metadata.UID,
		ownerProject: response.Spec.Owner.ProjectName,
	}, nil
}

// fetchBody GETs a path of the openchoreo-api and returns the body of a 200 response.
func (r *ResourceUIDResolver) fetchBody(ctx context.Context, path string) ([]byte, error) {
	// Skip API call if not configured
	if r.config.OpenChoreoAPIURL == "" {
		return nil, fmt.Errorf("openchoreo API URL not configured")
	}

	// Build request URL
	reqURL := strings.TrimSuffix(r.config.OpenChoreoAPIURL, "/") + path
	for attempt := 0; attempt < (r.config.MaxAuthRetry + 1); attempt++ {
		body, err, retry := r.doFetch(ctx, reqURL, path, attempt)
		if retry {
			continue
		}
		return body, err
	}
	// Unreachable: every loop iteration either returns or continues (401 retry path).
	// Kept as a defensive fallback.
	return nil, fmt.Errorf("%w: retry loop exhausted", ErrScopeAuthFailed)
}

func (r *ResourceUIDResolver) fetchResourceUID(ctx context.Context, path string) (string, error) {
	res, err := r.fetchResource(ctx, path)
	return res.uid, err
}

// doFetch performs a single HTTP GET attempt and returns the body of a 200 response.
// It returns (body, err, retry) where retry=true signals the caller to retry (401 case).
func (r *ResourceUIDResolver) doFetch(
	ctx context.Context, reqURL, path string, attempt int,
) ([]byte, error, bool) {
	token, err := r.getAccessToken(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to obtain access token: %w", ErrScopeAuthFailed, err), false
	}

	reqCtx, reqCancel := context.WithTimeout(ctx, r.config.Timeout)
	defer reqCancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err), false
	}

	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err), false
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("failed to read response body: %w", err), false
		}
		r.logger.Debug("Raw UID resolver response", "path", path, "status", resp.StatusCode, "body", string(body))
		return body, nil, false

	case http.StatusNotFound:
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("%w: %s", ErrResourceNotFound, path), false

	case http.StatusUnauthorized:
		_, _ = io.Copy(io.Discard, resp.Body)

		r.tokenMu.Lock()
		r.tokenEntry = nil
		r.tokenMu.Unlock()

		remaining := r.config.MaxAuthRetry - attempt
		if remaining > 0 {
			r.logger.Debug("Received 401 from openchoreo-api; invalidating cached token and retrying",
				"path", path, "attempt", attempt+1, "remaining_retries", remaining)
			return nil, nil, true
		}

		r.logger.Error("Received 401 from openchoreo-api and retries are exhausted",
			"path", path, "max_auth_retry", r.config.MaxAuthRetry)
		return nil, fmt.Errorf("%w: received 401 after %d attempt(s)", ErrScopeAuthFailed, r.config.MaxAuthRetry+1), false

	default:
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("API returned status %d", resp.StatusCode), false
	}
}

// getAccessToken returns a valid OAuth2 access token, fetching a new one if needed
func (r *ResourceUIDResolver) getAccessToken(ctx context.Context) (string, error) {
	// If OAuth is not configured, return empty token (API might not require auth)
	if r.config.OAuthTokenURL == "" || r.config.OAuthClientID == "" {
		return "", nil
	}

	// Check cached token
	r.tokenMu.RLock()
	if r.tokenEntry != nil && time.Now().Before(r.tokenEntry.expiresAt) {
		token := r.tokenEntry.token
		r.tokenMu.RUnlock()
		return token, nil
	}
	r.tokenMu.RUnlock()

	// Fetch new token
	r.tokenMu.Lock()
	defer r.tokenMu.Unlock()

	// Double-check after acquiring write lock
	if r.tokenEntry != nil && time.Now().Before(r.tokenEntry.expiresAt) {
		return r.tokenEntry.token, nil
	}

	token, expiresIn, err := r.fetchAccessToken(ctx)
	if err != nil {
		return "", err
	}

	// Cache token with some buffer before expiry
	expiryBuffer := time.Duration(float64(expiresIn) * 0.9)
	r.tokenEntry = &tokenCache{
		token:     token,
		expiresAt: time.Now().Add(expiryBuffer),
	}

	r.logger.Debug("Fetched new OAuth2 access token", "expires_in", expiresIn)

	return token, nil
}

// fetchAccessToken performs the OAuth2 client credentials grant, authenticating with
// either a client secret or a JWT client assertion read from disk.
func (r *ResourceUIDResolver) fetchAccessToken(ctx context.Context) (string, time.Duration, error) {
	data := url.Values{}
	data.Set("grant_type", "client_credentials")
	data.Set("client_id", r.config.OAuthClientID)
	if err := r.setClientAuth(data); err != nil {
		return "", 0, err
	}
	if scope := strings.TrimSpace(r.config.OAuthScope); scope != "" {
		data.Set("scope", scope)
	}

	reqCtx, cancel := context.WithTimeout(ctx, r.config.Timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, r.config.OAuthTokenURL, strings.NewReader(data.Encode()))
	if err != nil {
		return "", 0, fmt.Errorf("failed to create token request: %w", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("token request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", 0, fmt.Errorf("token endpoint returned status %d: %s", resp.StatusCode, string(body))
	}

	var tokenResp struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&tokenResp); err != nil {
		return "", 0, fmt.Errorf("failed to decode token response: %w", err)
	}

	if tokenResp.AccessToken == "" {
		return "", 0, fmt.Errorf("empty access token in response")
	}

	expiresIn := time.Duration(tokenResp.ExpiresIn) * time.Second
	if expiresIn == 0 {
		expiresIn = 1 * time.Hour // Default to 1 hour if not specified
	}

	return tokenResp.AccessToken, expiresIn, nil
}

// setClientAuth adds the client authentication parameters to a token request. A configured
// client assertion file takes precedence over the client secret.
func (r *ResourceUIDResolver) setClientAuth(data url.Values) error {
	assertionFile := strings.TrimSpace(r.config.OAuthClientAssertionFile)
	if assertionFile == "" {
		data.Set("client_secret", r.config.OAuthClientSecret)
		return nil
	}

	// The path may reference an environment variable, such as ${AZURE_FEDERATED_TOKEN_FILE}:
	// Azure Workload Identity mounts the token at a per-pod path that only its injected
	// variable carries.
	path := os.ExpandEnv(assertionFile)
	if path == "" {
		return fmt.Errorf("client assertion file %q resolved to an empty path", assertionFile)
	}

	// Read on every token request rather than caching: platforms that project an identity
	// token, such as Azure Workload Identity and EKS IRSA, rotate the file in place well
	// before the pod restarts, so a cached copy would expire.
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("failed to read client assertion file %q: %w", path, err)
	}

	assertion := strings.TrimSpace(string(raw))
	if assertion == "" {
		return fmt.Errorf("client assertion file %q is empty", path)
	}

	data.Set("client_assertion_type", clientAssertionType)
	data.Set("client_assertion", assertion)
	return nil
}
