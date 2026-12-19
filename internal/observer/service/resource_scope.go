// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/openriti-platform/openriti/internal/observer/types"
)

// ErrResourceScopeNotSupported indicates the adapter cannot query the signals of a Resource.
var ErrResourceScopeNotSupported = errors.New("the adapter does not support resource scopes")

// resolvedResourceScope is a resource search scope resolved to UIDs.
type resolvedResourceScope struct {
	NamespaceName  string
	ProjectUID     string
	ResourceUID    string
	EnvironmentUID string
}

// resolveResourceScope resolves the names of a resource search scope to UIDs. The Resource must
// belong to the named project.
func resolveResourceScope(
	ctx context.Context,
	resolver *ResourceUIDResolver,
	scope *types.ResourceSearchScope,
) (*resolvedResourceScope, error) {
	if resolver == nil {
		return nil, fmt.Errorf("resource UID resolver is not initialized")
	}
	projectUID, err := resolver.GetProjectUID(ctx, scope.Namespace, scope.Project)
	if err != nil {
		return nil, err
	}
	resourceUID, err := resolver.GetResourceUID(ctx, scope.Namespace, scope.Project, scope.Resource)
	if err != nil {
		return nil, err
	}
	environmentUID, err := resolver.GetEnvironmentUID(ctx, scope.Namespace, scope.Environment)
	if err != nil {
		return nil, err
	}
	// Each UID is a filter, so an empty one would widen the query beyond the Resource.
	if projectUID == "" || resourceUID == "" || environmentUID == "" {
		return nil, fmt.Errorf("resource search scope requires project, resource and environment")
	}
	return &resolvedResourceScope{
		NamespaceName:  scope.Namespace,
		ProjectUID:     projectUID,
		ResourceUID:    resourceUID,
		EnvironmentUID: environmentUID,
	}, nil
}

// resourceScopeHTTPError maps a non-2xx adapter response to an error. 404 and 405 come from an
// adapter without the resource endpoints, and 501 from one that declines them.
func resourceScopeHTTPError(resp *http.Response, adapterName string) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return fmt.Errorf("%w: %s", ErrResourceScopeNotSupported, adapterName)
	default:
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%s returned HTTP %d: %s", adapterName, resp.StatusCode, string(body))
	}
}
