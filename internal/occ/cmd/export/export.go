// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/openriti-platform/openriti/internal/occ/auth"
	"github.com/openriti-platform/openriti/internal/occ/cmd/config"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
)

var errExportPermissionDenied = errors.New("your role does not have enough permission to perform export")

// Run collects resources and synchronizes managed export files.
func Run(ctx context.Context, c client.Interface, params Params) (*ExportResult, error) {
	if err := params.validate(); err != nil {
		return nil, err
	}
	directory, err := getCanonicalOutputDir(params.OutputDir)
	if err != nil {
		return nil, fmt.Errorf("resolve output directory: %w", err)
	}
	if err := checkExportPermissions(ctx, c); err != nil {
		return nil, err
	}
	fetched, err := Fetch(ctx, c, params.AllReleases)
	if err != nil {
		return nil, err
	}
	filtered, err := Filter(ctx, fetched.Resources)
	if err != nil {
		return nil, err
	}
	files, err := Serialize(ctx, filtered)
	if err != nil {
		return nil, err
	}
	preservedPaths := fetched.PreservedPaths
	if params.MultiRepo {
		files, err = getMultiRepoFiles(files)
		if err != nil {
			return nil, err
		}
		preservedPaths, err = getMultiRepoPaths(preservedPaths)
		if err != nil {
			return nil, err
		}
	}
	options := writeOptions{
		preservedPaths: preservedPaths,
	}
	counts, err := writeFiles(ctx, directory, files, options)
	if err != nil {
		return nil, err
	}
	return &ExportResult{
		OutputDir: directory, Files: files, Counts: counts, ReleaseCutoff: fetched.ReleaseCutoff,
		Warnings: fetched.Warnings,
	}, nil
}

func needsLayoutSwitchConfirmation(ctx context.Context, outputDir string, multiRepo bool) (bool, error) {
	directory, err := getCanonicalOutputDir(outputDir)
	if err != nil {
		return false, fmt.Errorf("resolve output directory: %w", err)
	}
	info, err := os.Stat(directory)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect output directory: %w", err)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("output path %q is not a directory", directory)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return false, fmt.Errorf("open output directory: %w", err)
	}
	defer root.Close()
	managed, err := findManagedFiles(ctx, root, nil)
	if err != nil {
		return false, err
	}
	for name := range managed {
		if strings.HasPrefix(name, "platform/") || strings.HasPrefix(name, "applications/") {
			if !multiRepo {
				return true, nil
			}
		} else if multiRepo {
			return true, nil
		}
	}
	return false, nil
}

// checkExportPermissions requires unrestricted access to every supported kind
// when control plane security is enabled.
func checkExportPermissions(ctx context.Context, c client.Interface) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c == nil {
		return fmt.Errorf("API client is required")
	}
	controlPlane, err := config.GetCurrentControlPlane()
	if err != nil {
		return fmt.Errorf("cannot determine control plane security setting: %w", err)
	}
	if controlPlane == nil {
		return fmt.Errorf("cannot determine control plane security setting: control plane is not configured")
	}
	oidcConfig, err := auth.FetchOIDCConfig(controlPlane.URL)
	if err != nil {
		return fmt.Errorf("cannot determine control plane security setting: %w", err)
	}
	if !oidcConfig.SecurityEnabled {
		return nil
	}
	profile, err := getExportProfile(ctx, c)
	if err != nil {
		if errors.Is(err, errExportPermissionDenied) {
			return errExportPermissionDenied
		}
		return fmt.Errorf("cannot verify full-cluster export permissions: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if profile == nil || profile.Capabilities == nil {
		return fmt.Errorf("cannot verify full-cluster export permissions: authorization capabilities are missing")
	}
	// Check the view action for every supported kind.
	for kind := range resourceLayouts {
		action := strings.ToLower(kind) + ":view"
		if !hasUnrestrictedAccess(*profile.Capabilities, action) {
			return errExportPermissionDenied
		}
	}
	return nil
}

// generatedClientProvider exposes the generated client for profile and raw list calls.
type generatedClientProvider interface {
	GetClient() *gen.ClientWithResponses
}

func getExportProfile(ctx context.Context, c client.Interface) (*gen.UserCapabilitiesResponse, error) {
	provider, ok := c.(generatedClientProvider)
	if !ok {
		return nil, fmt.Errorf("API client does not expose the generated client required to verify export permissions")
	}
	api := provider.GetClient()
	if api == nil {
		return nil, fmt.Errorf("generated API client is missing")
	}
	resp, err := api.GetSubjectProfileWithResponse(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("get authorization profile: %w", err)
	}
	if resp == nil {
		return nil, fmt.Errorf("authorization profile response is missing")
	}
	if resp.StatusCode() == http.StatusForbidden {
		return nil, errExportPermissionDenied
	}
	if resp.JSON200 == nil {
		var problem gen.ErrorResponse
		if err := json.Unmarshal(resp.Body, &problem); err == nil && problem.Error != "" {
			return nil, fmt.Errorf("authorization profile request failed (HTTP %d): %s", resp.StatusCode(), problem.Error)
		}
		return nil, fmt.Errorf("authorization profile request failed (HTTP %d)", resp.StatusCode())
	}
	return resp.JSON200, nil
}

func hasUnrestrictedAccess(capabilities map[string]gen.ActionCapability, action string) bool {
	allowed := false
	// Check wildcard grants while preserving explicit action denials.
	for _, name := range []string{action, "*"} {
		capability := capabilities[name]
		if capability.Denied != nil && len(*capability.Denied) != 0 {
			return false
		}
		if capability.Allowed == nil {
			continue
		}
		for _, resource := range *capability.Allowed {
			if resource.Path == nil || *resource.Path != "*" {
				continue
			}
			constraints := resource.Constraints
			if constraints == nil || constraints.Expressions == nil || len(*constraints.Expressions) == 0 {
				allowed = true
			}
		}
	}
	return allowed
}

// getCanonicalOutputDir resolves an absolute output path through existing symlinks.
func getCanonicalOutputDir(directory string) (string, error) {
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return "", err
	}
	ancestor := absolute
	for {
		resolved, err := filepath.EvalSymlinks(ancestor)
		if err == nil {
			relative, err := filepath.Rel(ancestor, absolute)
			if err != nil {
				return "", err
			}
			return filepath.Join(resolved, relative), nil
		}
		if !os.IsNotExist(err) || filepath.Dir(ancestor) == ancestor {
			return "", err
		}
		ancestor = filepath.Dir(ancestor)
	}
}
