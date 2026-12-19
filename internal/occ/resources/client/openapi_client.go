// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/openriti-platform/openriti/internal/occ/auth"
	"github.com/openriti-platform/openriti/internal/occ/cmd/config"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
)

// apiError extracts a human-readable error message from a raw API response body.
// The OpenRiti API returns structured ErrorResponse JSON on failures; this
// function parses it and falls back to the raw body when parsing fails.
func apiError(statusCode int, body []byte) error {
	var errResp gen.ErrorResponse
	if err := json.Unmarshal(body, &errResp); err == nil && errResp.Error != "" {
		msg := errResp.Error
		if errResp.Details != nil {
			for _, d := range *errResp.Details {
				if d.Field != nil && d.Message != nil {
					msg += fmt.Sprintf("; %s: %s", *d.Field, *d.Message)
				}
			}
		}
		return fmt.Errorf("%s", msg)
	}
	if len(body) > 0 {
		return fmt.Errorf("unexpected response (HTTP %d): %s", statusCode, string(body))
	}
	return fmt.Errorf("unexpected response status: %d", statusCode)
}

// newHTTPClient returns the HTTP client occ calls the API with.
func newHTTPClient() *http.Client {
	return &http.Client{Timeout: 30 * time.Second, CheckRedirect: refuseRevisionDeleteRedirects}
}

// refuseRevisionDeleteRedirects refuses to follow a redirect of a revision
// delete. A redirect can drop the dryRun query of a preview, so the redirected
// request would really delete the revision, or turn the DELETE into a GET whose
// response reads as a successful delete. occ must be pointed at the API itself.
func refuseRevisionDeleteRedirects(req *http.Request, via []*http.Request) error {
	if len(via) > 0 && via[0].Method == http.MethodDelete && strings.Contains(via[0].URL.Path, "bindingrevisions/") {
		return fmt.Errorf("refusing to follow a redirect of %s %s to %s: set the control plane URL to the API itself",
			via[0].Method, via[0].URL.Redacted(), req.URL.Redacted())
	}
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}

// Client wraps the generated OpenAPI client with token refresh functionality
type Client struct {
	client gen.ClientWithResponsesInterface
	token  string
}

func NewClient() (*Client, error) {
	controlPlane, err := config.GetCurrentControlPlane()
	if err != nil {
		return nil, fmt.Errorf("failed to get control plane: %w", err)
	}

	token := ""
	credential, err := config.GetCurrentCredential()
	if err == nil && credential != nil {
		token = credential.Token
	}

	httpClient := newHTTPClient()

	client, err := gen.NewClientWithResponses(
		controlPlane.URL,
		gen.WithHTTPClient(httpClient),
		gen.WithRequestEditorFn(func(ctx context.Context, req *http.Request) error {
			// Token refresh logic
			currentToken := token
			if currentToken != "" && auth.IsTokenExpired(currentToken) {
				newToken, err := auth.RefreshToken()
				if err != nil {
					return fmt.Errorf("failed to refresh token: %w", err)
				}
				currentToken = newToken
				token = newToken
			}
			if currentToken != "" {
				req.Header.Set("Authorization", "Bearer "+currentToken)
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}

	return &Client{
		client: client,
		token:  token,
	}, nil
}

// GetClient returns the underlying generated OpenAPI client.
func (c *Client) GetClient() *gen.ClientWithResponses {
	return c.client.(*gen.ClientWithResponses)
}

// GetMetadata retrieves how the platform is configured, such as where audit logs are served
func (c *Client) GetMetadata(ctx context.Context) (*gen.MetadataResponse, error) {
	resp, err := c.client.GetMetadataWithResponse(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get platform metadata: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListNamespaces retrieves all namespaces
func (c *Client) ListNamespaces(ctx context.Context, params *gen.ListNamespacesParams) (*gen.NamespaceList, error) {
	resp, err := c.client.ListNamespacesWithResponse(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list namespaces: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListProjects retrieves all projects for a namespace
func (c *Client) ListProjects(ctx context.Context, namespaceName string, params *gen.ListProjectsParams) (*gen.ProjectList, error) {
	resp, err := c.client.ListProjectsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list projects: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteProject deletes a project
func (c *Client) DeleteProject(ctx context.Context, namespaceName, projectName string) error {
	resp, err := c.client.DeleteProjectWithResponse(ctx, namespaceName, projectName)
	if err != nil {
		return fmt.Errorf("failed to delete project: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListComponents retrieves all components for a namespace, optionally filtered by project
func (c *Client) ListComponents(ctx context.Context, namespaceName, projectName string, params *gen.ListComponentsParams) (*gen.ComponentList, error) {
	if params == nil {
		params = &gen.ListComponentsParams{}
	}
	if projectName != "" {
		params.Project = &projectName
	}
	resp, err := c.client.ListComponentsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list components: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetComponent retrieves a specific component
func (c *Client) GetComponent(ctx context.Context, namespaceName, componentName string) (*gen.Component, error) {
	resp, err := c.client.GetComponentWithResponse(ctx, namespaceName, componentName)
	if err != nil {
		return nil, fmt.Errorf("failed to get component: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListEnvironments retrieves all environments for a namespace
func (c *Client) ListEnvironments(ctx context.Context, namespaceName string, params *gen.ListEnvironmentsParams) (*gen.EnvironmentList, error) {
	resp, err := c.client.ListEnvironmentsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListDataPlanes retrieves all data planes for a namespace
func (c *Client) ListDataPlanes(ctx context.Context, namespaceName string, params *gen.ListDataPlanesParams) (*gen.DataPlaneList, error) {
	resp, err := c.client.ListDataPlanesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list data planes: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListWorkflowPlanes retrieves all workflow planes for a namespace
func (c *Client) ListWorkflowPlanes(ctx context.Context, namespaceName string, params *gen.ListWorkflowPlanesParams) (*gen.WorkflowPlaneList, error) {
	resp, err := c.client.ListWorkflowPlanesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list workflow planes: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListObservabilityPlanes retrieves all observability planes for a namespace
func (c *Client) ListObservabilityPlanes(ctx context.Context, namespaceName string, params *gen.ListObservabilityPlanesParams) (*gen.ObservabilityPlaneList, error) {
	if params == nil {
		params = &gen.ListObservabilityPlanesParams{}
	}
	resp, err := c.client.ListObservabilityPlanesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list observability planes: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListComponentTypes retrieves all component types for a namespace
func (c *Client) ListComponentTypes(ctx context.Context, namespaceName string, params *gen.ListComponentTypesParams) (*gen.ComponentTypeList, error) {
	if params == nil {
		params = &gen.ListComponentTypesParams{}
	}
	resp, err := c.client.ListComponentTypesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list component types: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetComponentType retrieves a specific component type
func (c *Client) GetComponentType(ctx context.Context, namespaceName, ctName string) (*gen.ComponentType, error) {
	resp, err := c.client.GetComponentTypeWithResponse(ctx, namespaceName, ctName)
	if err != nil {
		return nil, fmt.Errorf("failed to get component type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateComponentType creates a new component type
func (c *Client) CreateComponentType(ctx context.Context, namespaceName string, ct gen.ComponentType) (*gen.ComponentType, error) {
	resp, err := c.client.CreateComponentTypeWithResponse(ctx, namespaceName, ct)
	if err != nil {
		return nil, fmt.Errorf("failed to create component type: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateComponentType updates an existing component type
func (c *Client) UpdateComponentType(ctx context.Context, namespaceName, ctName string, ct gen.ComponentType) (*gen.ComponentType, error) {
	resp, err := c.client.UpdateComponentTypeWithResponse(ctx, namespaceName, ctName, ct)
	if err != nil {
		return nil, fmt.Errorf("failed to update component type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteComponent deletes a component
func (c *Client) DeleteComponent(ctx context.Context, namespaceName, componentName string) error {
	resp, err := c.client.DeleteComponentWithResponse(ctx, namespaceName, componentName)
	if err != nil {
		return fmt.Errorf("failed to delete component: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// DeleteComponentType deletes a component type
func (c *Client) DeleteComponentType(ctx context.Context, namespaceName, ctName string) error {
	resp, err := c.client.DeleteComponentTypeWithResponse(ctx, namespaceName, ctName)
	if err != nil {
		return fmt.Errorf("failed to delete component type: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListClusterComponentTypes retrieves all cluster-scoped component types
func (c *Client) ListClusterComponentTypes(ctx context.Context, params *gen.ListClusterComponentTypesParams) (*gen.ClusterComponentTypeList, error) {
	if params == nil {
		params = &gen.ListClusterComponentTypesParams{}
	}
	resp, err := c.client.ListClusterComponentTypesWithResponse(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster component types: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListClusterTraits retrieves all cluster-scoped traits
func (c *Client) ListClusterTraits(ctx context.Context, params *gen.ListClusterTraitsParams) (*gen.ClusterTraitList, error) {
	if params == nil {
		params = &gen.ListClusterTraitsParams{}
	}
	resp, err := c.client.ListClusterTraitsWithResponse(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster traits: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListTraits retrieves all traits for a namespace
func (c *Client) ListTraits(ctx context.Context, namespaceName string, params *gen.ListTraitsParams) (*gen.TraitList, error) {
	if params == nil {
		params = &gen.ListTraitsParams{}
	}
	resp, err := c.client.ListTraitsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list traits: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetTrait retrieves a specific trait
func (c *Client) GetTrait(ctx context.Context, namespaceName, traitName string) (*gen.Trait, error) {
	resp, err := c.client.GetTraitWithResponse(ctx, namespaceName, traitName)
	if err != nil {
		return nil, fmt.Errorf("failed to get trait: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateTrait creates a new trait
func (c *Client) CreateTrait(ctx context.Context, namespaceName string, t gen.Trait) (*gen.Trait, error) {
	resp, err := c.client.CreateTraitWithResponse(ctx, namespaceName, t)
	if err != nil {
		return nil, fmt.Errorf("failed to create trait: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateTrait updates an existing trait
func (c *Client) UpdateTrait(ctx context.Context, namespaceName, traitName string, t gen.Trait) (*gen.Trait, error) {
	resp, err := c.client.UpdateTraitWithResponse(ctx, namespaceName, traitName, t)
	if err != nil {
		return nil, fmt.Errorf("failed to update trait: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteTrait deletes a trait
func (c *Client) DeleteTrait(ctx context.Context, namespaceName, traitName string) error {
	resp, err := c.client.DeleteTraitWithResponse(ctx, namespaceName, traitName)
	if err != nil {
		return fmt.Errorf("failed to delete trait: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListWorkflows retrieves all workflows for a namespace
func (c *Client) ListWorkflows(ctx context.Context, namespaceName string, params *gen.ListWorkflowsParams) (*gen.WorkflowList, error) {
	resp, err := c.client.ListWorkflowsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list workflows: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetWorkflow retrieves a specific workflow by name
func (c *Client) GetWorkflow(ctx context.Context, namespaceName, workflowName string) (*gen.Workflow, error) {
	resp, err := c.client.GetWorkflowWithResponse(ctx, namespaceName, workflowName)
	if err != nil {
		return nil, fmt.Errorf("failed to get workflow: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteWorkflow deletes a workflow
func (c *Client) DeleteWorkflow(ctx context.Context, namespaceName, workflowName string) error {
	resp, err := c.client.DeleteWorkflowWithResponse(ctx, namespaceName, workflowName)
	if err != nil {
		return fmt.Errorf("failed to delete workflow: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListSecretReferences retrieves all secret references for a namespace
func (c *Client) ListSecretReferences(ctx context.Context, namespaceName string, params *gen.ListSecretReferencesParams) (*gen.SecretReferenceList, error) {
	if params == nil {
		params = &gen.ListSecretReferencesParams{}
	}
	resp, err := c.client.ListSecretReferencesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list secret references: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GenerateRelease generates an immutable release snapshot via the flat K8s-native endpoint
func (c *Client) GenerateRelease(ctx context.Context, namespaceName, componentName string, req gen.GenerateReleaseRequest) (*gen.ComponentRelease, error) {
	resp, err := c.client.GenerateReleaseWithResponse(ctx, namespaceName, componentName, req)
	if err != nil {
		return nil, fmt.Errorf("failed to generate release: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// CreateComponentWorkflowRun runs the component's workflow, with the release line's overrides when set
func (c *Client) CreateComponentWorkflowRun(ctx context.Context, namespaceName, componentName string, req gen.CreateComponentWorkflowRunRequest) (*gen.WorkflowRun, error) {
	resp, err := c.client.CreateComponentWorkflowRunWithResponse(ctx, namespaceName, componentName, req)
	if err != nil {
		return nil, fmt.Errorf("failed to trigger component workflow run: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// ListComponentReleaseLines retrieves the release lines of a component
func (c *Client) ListComponentReleaseLines(ctx context.Context, namespaceName, componentName string, params *gen.ListComponentReleaseLinesParams) (*gen.ReleaseLineList, error) {
	if params == nil {
		params = &gen.ListComponentReleaseLinesParams{}
	}
	resp, err := c.client.ListComponentReleaseLinesWithResponse(ctx, namespaceName, componentName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list release lines: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetComponentReleaseLine retrieves a release line of a component
func (c *Client) GetComponentReleaseLine(ctx context.Context, namespaceName, componentName, releaseLineName string) (*gen.ReleaseLine, error) {
	resp, err := c.client.GetComponentReleaseLineWithResponse(ctx, namespaceName, componentName, releaseLineName)
	if err != nil {
		return nil, fmt.Errorf("failed to get release line: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteComponentReleaseLine deletes a release line of a component
func (c *Client) DeleteComponentReleaseLine(ctx context.Context, namespaceName, componentName, releaseLineName string) error {
	resp, err := c.client.DeleteComponentReleaseLineWithResponse(ctx, namespaceName, componentName, releaseLineName)
	if err != nil {
		return fmt.Errorf("failed to delete release line: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListReleaseBindings retrieves all release bindings for a component
func (c *Client) ListReleaseBindings(ctx context.Context, namespaceName string, params *gen.ListReleaseBindingsParams) (*gen.ReleaseBindingList, error) {
	if params == nil {
		params = &gen.ListReleaseBindingsParams{}
	}
	resp, err := c.client.ListReleaseBindingsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list release bindings: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListComponentReleases retrieves all component releases for a component
func (c *Client) ListComponentReleases(ctx context.Context, namespaceName string, params *gen.ListComponentReleasesParams) (*gen.ComponentReleaseList, error) {
	if params == nil {
		params = &gen.ListComponentReleasesParams{}
	}
	resp, err := c.client.ListComponentReleasesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list component releases: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListWorkflowRuns retrieves all workflow runs for a namespace
func (c *Client) ListWorkflowRuns(ctx context.Context, namespaceName string, params *gen.ListWorkflowRunsParams) (*gen.WorkflowRunList, error) {
	if params == nil {
		params = &gen.ListWorkflowRunsParams{}
	}
	resp, err := c.client.ListWorkflowRunsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list workflow runs: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// UpdateReleaseBinding updates a release binding
func (c *Client) UpdateReleaseBinding(ctx context.Context, namespaceName, bindingName string, req gen.ReleaseBinding) (*gen.ReleaseBinding, error) {
	resp, err := c.client.UpdateReleaseBindingWithResponse(ctx, namespaceName, bindingName, req)
	if err != nil {
		return nil, fmt.Errorf("failed to update release binding: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateReleaseBinding creates a new release binding
func (c *Client) CreateReleaseBinding(ctx context.Context, namespaceName string, req gen.ReleaseBinding) (*gen.ReleaseBinding, error) {
	resp, err := c.client.CreateReleaseBindingWithResponse(ctx, namespaceName, req)
	if err != nil {
		return nil, fmt.Errorf("failed to create release binding: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// GetProject retrieves a project by name
func (c *Client) GetProject(ctx context.Context, namespaceName, projectName string) (*gen.Project, error) {
	resp, err := c.client.GetProjectWithResponse(ctx, namespaceName, projectName)
	if err != nil {
		return nil, fmt.Errorf("failed to get project: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetProjectDeploymentPipeline retrieves a project's deployment pipeline by
// first resolving the pipeline name from the project, then fetching the pipeline.
func (c *Client) GetProjectDeploymentPipeline(ctx context.Context, namespaceName, projectName string) (*gen.DeploymentPipeline, error) {
	project, err := c.GetProject(ctx, namespaceName, projectName)
	if err != nil {
		return nil, fmt.Errorf("failed to get project: %w", err)
	}

	if project.Spec == nil || project.Spec.DeploymentPipelineRef == nil || strings.TrimSpace(project.Spec.DeploymentPipelineRef.Name) == "" {
		return nil, fmt.Errorf("project %q does not have a deployment pipeline configured", projectName)
	}
	pipelineName := strings.TrimSpace(project.Spec.DeploymentPipelineRef.Name)

	resp, err := c.client.GetDeploymentPipelineWithResponse(ctx, namespaceName, pipelineName)
	if err != nil {
		return nil, fmt.Errorf("failed to get deployment pipeline: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateWorkflowRun creates a new workflow run
func (c *Client) CreateWorkflowRun(
	ctx context.Context,
	namespace string,
	body gen.CreateWorkflowRunJSONRequestBody,
) (*gen.WorkflowRun, error) {
	resp, err := c.client.CreateWorkflowRunWithResponse(ctx, namespace, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create workflow run: %w", err)
	}

	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}

	return resp.JSON201, nil
}

// GetEnvironment retrieves an environment by name
func (c *Client) GetEnvironment(ctx context.Context, namespaceName, envName string) (*gen.Environment, error) {
	resp, err := c.client.GetEnvironmentWithResponse(ctx, namespaceName, envName)
	if err != nil {
		return nil, fmt.Errorf("failed to get environment: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetNamespace retrieves a specific namespace
func (c *Client) GetNamespace(ctx context.Context, namespaceName string) (*gen.Namespace, error) {
	resp, err := c.client.GetNamespaceWithResponse(ctx, namespaceName)
	if err != nil {
		return nil, fmt.Errorf("failed to get namespace: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteNamespace deletes a namespace
func (c *Client) DeleteNamespace(ctx context.Context, namespaceName string) error {
	resp, err := c.client.DeleteNamespaceWithResponse(ctx, namespaceName)
	if err != nil {
		return fmt.Errorf("failed to delete namespace: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// DeleteEnvironment deletes an environment
func (c *Client) DeleteEnvironment(ctx context.Context, namespaceName, envName string) error {
	resp, err := c.client.DeleteEnvironmentWithResponse(ctx, namespaceName, envName)
	if err != nil {
		return fmt.Errorf("failed to delete environment: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetDataPlane retrieves a specific data plane
func (c *Client) GetDataPlane(ctx context.Context, namespaceName, dpName string) (*gen.DataPlane, error) {
	resp, err := c.client.GetDataPlaneWithResponse(ctx, namespaceName, dpName)
	if err != nil {
		return nil, fmt.Errorf("failed to get data plane: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListClusterDataPlanes retrieves all cluster-scoped data planes
func (c *Client) ListClusterDataPlanes(ctx context.Context, params *gen.ListClusterDataPlanesParams) (*gen.ClusterDataPlaneList, error) {
	if params == nil {
		params = &gen.ListClusterDataPlanesParams{}
	}
	resp, err := c.client.ListClusterDataPlanesWithResponse(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster data planes: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetClusterDataPlane retrieves a specific cluster data plane
func (c *Client) GetClusterDataPlane(ctx context.Context, cdpName string) (*gen.ClusterDataPlane, error) {
	resp, err := c.client.GetClusterDataPlaneWithResponse(ctx, cdpName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster data plane: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteClusterDataPlane deletes a cluster data plane
func (c *Client) DeleteClusterDataPlane(ctx context.Context, cdpName string) error {
	resp, err := c.client.DeleteClusterDataPlaneWithResponse(ctx, cdpName)
	if err != nil {
		return fmt.Errorf("failed to delete cluster data plane: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// DeleteDataPlane deletes a data plane
func (c *Client) DeleteDataPlane(ctx context.Context, namespaceName, dpName string) error {
	resp, err := c.client.DeleteDataPlaneWithResponse(ctx, namespaceName, dpName)
	if err != nil {
		return fmt.Errorf("failed to delete data plane: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetWorkflowPlane retrieves a specific workflow plane
func (c *Client) GetWorkflowPlane(ctx context.Context, namespaceName, workflowPlaneName string) (*gen.WorkflowPlane, error) {
	resp, err := c.client.GetWorkflowPlaneWithResponse(ctx, namespaceName, workflowPlaneName)
	if err != nil {
		return nil, fmt.Errorf("failed to get workflow plane: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteWorkflowPlane deletes a workflow plane
func (c *Client) DeleteWorkflowPlane(ctx context.Context, namespaceName, workflowPlaneName string) error {
	resp, err := c.client.DeleteWorkflowPlaneWithResponse(ctx, namespaceName, workflowPlaneName)
	if err != nil {
		return fmt.Errorf("failed to delete workflow plane: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetObservabilityPlane retrieves a specific observability plane
func (c *Client) GetObservabilityPlane(ctx context.Context, namespaceName, observabilityPlaneName string) (*gen.ObservabilityPlane, error) {
	resp, err := c.client.GetObservabilityPlaneWithResponse(ctx, namespaceName, observabilityPlaneName)
	if err != nil {
		return nil, fmt.Errorf("failed to get observability plane: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteObservabilityPlane deletes an observability plane
func (c *Client) DeleteObservabilityPlane(ctx context.Context, namespaceName, observabilityPlaneName string) error {
	resp, err := c.client.DeleteObservabilityPlaneWithResponse(ctx, namespaceName, observabilityPlaneName)
	if err != nil {
		return fmt.Errorf("failed to delete observability plane: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetClusterComponentType retrieves a specific cluster component type
func (c *Client) GetClusterComponentType(ctx context.Context, cctName string) (*gen.ClusterComponentType, error) {
	resp, err := c.client.GetClusterComponentTypeWithResponse(ctx, cctName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster component type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteClusterComponentType deletes a cluster component type
func (c *Client) DeleteClusterComponentType(ctx context.Context, cctName string) error {
	resp, err := c.client.DeleteClusterComponentTypeWithResponse(ctx, cctName)
	if err != nil {
		return fmt.Errorf("failed to delete cluster component type: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetClusterTrait retrieves a specific cluster trait
func (c *Client) GetClusterTrait(ctx context.Context, clusterTraitName string) (*gen.ClusterTrait, error) {
	resp, err := c.client.GetClusterTraitWithResponse(ctx, clusterTraitName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster trait: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteClusterTrait deletes a cluster trait
func (c *Client) DeleteClusterTrait(ctx context.Context, clusterTraitName string) error {
	resp, err := c.client.DeleteClusterTraitWithResponse(ctx, clusterTraitName)
	if err != nil {
		return fmt.Errorf("failed to delete cluster trait: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListClusterWorkflows retrieves all cluster-scoped workflows
func (c *Client) ListClusterWorkflows(ctx context.Context, params *gen.ListClusterWorkflowsParams) (*gen.ClusterWorkflowList, error) {
	if params == nil {
		params = &gen.ListClusterWorkflowsParams{}
	}
	resp, err := c.client.ListClusterWorkflowsWithResponse(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster workflows: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetClusterWorkflow retrieves a specific cluster workflow
func (c *Client) GetClusterWorkflow(ctx context.Context, clusterWorkflowName string) (*gen.ClusterWorkflow, error) {
	resp, err := c.client.GetClusterWorkflowWithResponse(ctx, clusterWorkflowName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster workflow: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteClusterWorkflow deletes a cluster workflow
func (c *Client) DeleteClusterWorkflow(ctx context.Context, clusterWorkflowName string) error {
	resp, err := c.client.DeleteClusterWorkflowWithResponse(ctx, clusterWorkflowName)
	if err != nil {
		return fmt.Errorf("failed to delete cluster workflow: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetSecretReference retrieves a specific secret reference
func (c *Client) GetSecretReference(ctx context.Context, namespaceName, secretReferenceName string) (*gen.SecretReference, error) {
	resp, err := c.client.GetSecretReferenceWithResponse(ctx, namespaceName, secretReferenceName)
	if err != nil {
		return nil, fmt.Errorf("failed to get secret reference: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteSecretReference deletes a secret reference
func (c *Client) DeleteSecretReference(ctx context.Context, namespaceName, secretReferenceName string) error {
	resp, err := c.client.DeleteSecretReferenceWithResponse(ctx, namespaceName, secretReferenceName)
	if err != nil {
		return fmt.Errorf("failed to delete secret reference: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListSecrets lists secrets managed by the Secret API in a namespace.
func (c *Client) ListSecrets(ctx context.Context, namespaceName string, params *gen.ListSecretsParams) (*gen.ListSecretsResponse, error) {
	resp, err := c.client.ListSecretsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list secrets: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetSecret retrieves a single secret managed by the Secret API.
func (c *Client) GetSecret(ctx context.Context, namespaceName, secretName string) (*gen.Secret, error) {
	resp, err := c.client.GetSecretWithResponse(ctx, namespaceName, secretName)
	if err != nil {
		return nil, fmt.Errorf("failed to get secret: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateSecret creates a secret on the target plane via the API server.
func (c *Client) CreateSecret(ctx context.Context, namespaceName string, req gen.CreateSecretRequest) (*gen.Secret, error) {
	resp, err := c.client.CreateSecretWithResponse(ctx, namespaceName, req)
	if err != nil {
		return nil, fmt.Errorf("failed to create secret: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateSecret replaces a secret's data with the supplied final state.
func (c *Client) UpdateSecret(ctx context.Context, namespaceName, secretName string, req gen.UpdateSecretRequest) (*gen.Secret, error) {
	resp, err := c.client.UpdateSecretWithResponse(ctx, namespaceName, secretName, req)
	if err != nil {
		return nil, fmt.Errorf("failed to update secret: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteSecret deletes a secret from the control plane and the target plane.
func (c *Client) DeleteSecret(ctx context.Context, namespaceName, secretName string) error {
	resp, err := c.client.DeleteSecretWithResponse(ctx, namespaceName, secretName)
	if err != nil {
		return fmt.Errorf("failed to delete secret: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetWorkflowRun retrieves a specific workflow run
func (c *Client) GetWorkflowRun(ctx context.Context, namespaceName, runName string) (*gen.WorkflowRun, error) {
	resp, err := c.client.GetWorkflowRunWithResponse(ctx, namespaceName, runName)
	if err != nil {
		return nil, fmt.Errorf("failed to get workflow run: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetWorkload retrieves a specific workload
func (c *Client) GetWorkload(ctx context.Context, namespaceName, workloadName string) (*gen.Workload, error) {
	resp, err := c.client.GetWorkloadWithResponse(ctx, namespaceName, workloadName)
	if err != nil {
		return nil, fmt.Errorf("failed to get workload: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListWorkloads retrieves all workloads for a namespace
func (c *Client) ListWorkloads(ctx context.Context, namespaceName string, params *gen.ListWorkloadsParams) (*gen.WorkloadList, error) {
	if params == nil {
		params = &gen.ListWorkloadsParams{}
	}
	resp, err := c.client.ListWorkloadsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list workloads: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteWorkload deletes a workload
func (c *Client) DeleteWorkload(ctx context.Context, namespaceName, workloadName string) error {
	resp, err := c.client.DeleteWorkloadWithResponse(ctx, namespaceName, workloadName)
	if err != nil {
		return fmt.Errorf("failed to delete workload: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetDeploymentPipeline retrieves a specific deployment pipeline
func (c *Client) GetDeploymentPipeline(ctx context.Context, namespaceName, deploymentPipelineName string) (*gen.DeploymentPipeline, error) {
	resp, err := c.client.GetDeploymentPipelineWithResponse(ctx, namespaceName, deploymentPipelineName)
	if err != nil {
		return nil, fmt.Errorf("failed to get deployment pipeline: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListDeploymentPipelines retrieves all deployment pipelines for a namespace
func (c *Client) ListDeploymentPipelines(ctx context.Context, namespaceName string, params *gen.ListDeploymentPipelinesParams) (*gen.DeploymentPipelineList, error) {
	if params == nil {
		params = &gen.ListDeploymentPipelinesParams{}
	}
	resp, err := c.client.ListDeploymentPipelinesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list deployment pipelines: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteDeploymentPipeline deletes a deployment pipeline
func (c *Client) DeleteDeploymentPipeline(ctx context.Context, namespaceName, deploymentPipelineName string) error {
	resp, err := c.client.DeleteDeploymentPipelineWithResponse(ctx, namespaceName, deploymentPipelineName)
	if err != nil {
		return fmt.Errorf("failed to delete deployment pipeline: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetReleaseBinding retrieves a specific release binding
func (c *Client) GetReleaseBinding(ctx context.Context, namespaceName, releaseBindingName string) (*gen.ReleaseBinding, error) {
	resp, err := c.client.GetReleaseBindingWithResponse(ctx, namespaceName, releaseBindingName)
	if err != nil {
		return nil, fmt.Errorf("failed to get release binding: %w", err)
	}
	if resp.StatusCode() == http.StatusNotFound {
		return nil, nil
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetReleaseBindingResourceTree retrieves the Kubernetes resource tree for a
// release binding's rendered releases, including discovered child resources.
func (c *Client) GetReleaseBindingResourceTree(ctx context.Context, namespaceName, releaseBindingName string) (*gen.K8sResourceTreeResponse, error) {
	resp, err := c.client.GetReleaseBindingK8sResourceTreeWithResponse(ctx, namespaceName, releaseBindingName)
	if err != nil {
		return nil, fmt.Errorf("failed to get resource tree: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListReleaseBindingRevisions retrieves the revision history of a component's release bindings
func (c *Client) ListReleaseBindingRevisions(ctx context.Context, namespaceName string, params *gen.ListReleaseBindingRevisionsParams) (*gen.ReleaseBindingRevisionList, error) {
	resp, err := c.client.ListReleaseBindingRevisionsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list release binding revisions: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// RollbackReleaseBinding restores the binding spec recorded by an earlier revision
func (c *Client) RollbackReleaseBinding(ctx context.Context, namespaceName, releaseBindingName string, req gen.RollbackRequest) (*gen.RollbackResponse, error) {
	resp, err := c.client.RollbackReleaseBindingWithResponse(ctx, namespaceName, releaseBindingName, req)
	if err != nil {
		return nil, fmt.Errorf("failed to roll back release binding: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteReleaseBindingRevision deletes one revision from a binding's history, or with
// params.DryRun only checks that it may be deleted
func (c *Client) DeleteReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string, params *gen.DeleteReleaseBindingRevisionParams) (*gen.DeleteBindingRevisionResponse, error) {
	resp, err := c.client.DeleteReleaseBindingRevisionWithResponse(ctx, namespaceName, revisionName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to delete release binding revision: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListResourceReleaseBindingRevisions retrieves the revision history of a resource's release bindings
func (c *Client) ListResourceReleaseBindingRevisions(ctx context.Context, namespaceName string, params *gen.ListResourceReleaseBindingRevisionsParams) (*gen.ResourceReleaseBindingRevisionList, error) {
	resp, err := c.client.ListResourceReleaseBindingRevisionsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list resource release binding revisions: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteResourceReleaseBindingRevision deletes one revision from a binding's history, or with
// params.DryRun only checks that it may be deleted
func (c *Client) DeleteResourceReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string, params *gen.DeleteResourceReleaseBindingRevisionParams) (*gen.DeleteBindingRevisionResponse, error) {
	resp, err := c.client.DeleteResourceReleaseBindingRevisionWithResponse(ctx, namespaceName, revisionName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to delete resource release binding revision: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// RollbackResourceReleaseBinding restores the binding spec recorded by an earlier revision
func (c *Client) RollbackResourceReleaseBinding(ctx context.Context, namespaceName, bindingName string, req gen.RollbackRequest) (*gen.RollbackResponse, error) {
	resp, err := c.client.RollbackResourceReleaseBindingWithResponse(ctx, namespaceName, bindingName, req)
	if err != nil {
		return nil, fmt.Errorf("failed to roll back resource release binding: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListProjectReleaseBindingRevisions retrieves the revision history of a resource's release bindings
func (c *Client) ListProjectReleaseBindingRevisions(ctx context.Context, namespaceName string, params *gen.ListProjectReleaseBindingRevisionsParams) (*gen.ProjectReleaseBindingRevisionList, error) {
	resp, err := c.client.ListProjectReleaseBindingRevisionsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list project release binding revisions: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteProjectReleaseBindingRevision deletes one revision from a binding's history, or with
// params.DryRun only checks that it may be deleted
func (c *Client) DeleteProjectReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string, params *gen.DeleteProjectReleaseBindingRevisionParams) (*gen.DeleteBindingRevisionResponse, error) {
	resp, err := c.client.DeleteProjectReleaseBindingRevisionWithResponse(ctx, namespaceName, revisionName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to delete project release binding revision: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// RollbackProjectReleaseBinding restores the binding spec recorded by an earlier revision
func (c *Client) RollbackProjectReleaseBinding(ctx context.Context, namespaceName, bindingName string, req gen.RollbackRequest) (*gen.RollbackResponse, error) {
	resp, err := c.client.RollbackProjectReleaseBindingWithResponse(ctx, namespaceName, bindingName, req)
	if err != nil {
		return nil, fmt.Errorf("failed to roll back project release binding: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteReleaseBinding deletes a release binding
func (c *Client) DeleteReleaseBinding(ctx context.Context, namespaceName, releaseBindingName string) error {
	resp, err := c.client.DeleteReleaseBindingWithResponse(ctx, namespaceName, releaseBindingName)
	if err != nil {
		return fmt.Errorf("failed to delete release binding: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetComponentRelease retrieves a specific component release
func (c *Client) GetComponentRelease(ctx context.Context, namespaceName, componentReleaseName string) (*gen.ComponentRelease, error) {
	resp, err := c.client.GetComponentReleaseWithResponse(ctx, namespaceName, componentReleaseName)
	if err != nil {
		return nil, fmt.Errorf("failed to get component release: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateComponentRelease creates a new component release
func (c *Client) CreateComponentRelease(ctx context.Context, namespaceName string, cr gen.ComponentRelease) (*gen.ComponentRelease, error) {
	resp, err := c.client.CreateComponentReleaseWithResponse(ctx, namespaceName, cr)
	if err != nil {
		return nil, fmt.Errorf("failed to create component release: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// DeleteComponentRelease deletes a component release
func (c *Client) DeleteComponentRelease(ctx context.Context, namespaceName, componentReleaseName string) error {
	resp, err := c.client.DeleteComponentReleaseWithResponse(ctx, namespaceName, componentReleaseName)
	if err != nil {
		return fmt.Errorf("failed to delete component release: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListObservabilityAlertsNotificationChannels retrieves all observability alerts notification channels for a namespace
func (c *Client) ListObservabilityAlertsNotificationChannels(ctx context.Context, namespaceName string, params *gen.ListObservabilityAlertsNotificationChannelsParams) (*gen.ObservabilityAlertsNotificationChannelList, error) {
	if params == nil {
		params = &gen.ListObservabilityAlertsNotificationChannelsParams{}
	}
	resp, err := c.client.ListObservabilityAlertsNotificationChannelsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list observability alerts notification channels: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetObservabilityAlertsNotificationChannel retrieves a specific observability alerts notification channel
func (c *Client) GetObservabilityAlertsNotificationChannel(ctx context.Context, namespaceName, channelName string) (*gen.ObservabilityAlertsNotificationChannel, error) {
	resp, err := c.client.GetObservabilityAlertsNotificationChannelWithResponse(ctx, namespaceName, channelName)
	if err != nil {
		return nil, fmt.Errorf("failed to get observability alerts notification channel: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteObservabilityAlertsNotificationChannel deletes an observability alerts notification channel
func (c *Client) DeleteObservabilityAlertsNotificationChannel(ctx context.Context, namespaceName, channelName string) error {
	resp, err := c.client.DeleteObservabilityAlertsNotificationChannelWithResponse(ctx, namespaceName, channelName)
	if err != nil {
		return fmt.Errorf("failed to delete observability alerts notification channel: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListClusterRoles retrieves all cluster-scoped authorization roles
func (c *Client) ListClusterRoles(ctx context.Context, params *gen.ListClusterRolesParams) (*gen.ClusterAuthzRoleList, error) {
	if params == nil {
		params = &gen.ListClusterRolesParams{}
	}
	resp, err := c.client.ListClusterRolesWithResponse(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster roles: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetClusterRole retrieves a specific cluster-scoped authorization role
func (c *Client) GetClusterRole(ctx context.Context, name string) (*gen.ClusterAuthzRole, error) {
	resp, err := c.client.GetClusterRoleWithResponse(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster role: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListClusterRoleBindings retrieves all cluster-scoped role bindings
func (c *Client) ListClusterRoleBindings(ctx context.Context, params *gen.ListClusterRoleBindingsParams) (*gen.ClusterAuthzRoleBindingList, error) {
	if params == nil {
		params = &gen.ListClusterRoleBindingsParams{}
	}
	resp, err := c.client.ListClusterRoleBindingsWithResponse(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster role bindings: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetClusterRoleBinding retrieves a specific cluster-scoped role binding
func (c *Client) GetClusterRoleBinding(ctx context.Context, name string) (*gen.ClusterAuthzRoleBinding, error) {
	resp, err := c.client.GetClusterRoleBindingWithResponse(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster role binding: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListNamespaceRoles retrieves all namespace-scoped authorization roles
func (c *Client) ListNamespaceRoles(ctx context.Context, namespaceName string, params *gen.ListNamespaceRolesParams) (*gen.AuthzRoleList, error) {
	if params == nil {
		params = &gen.ListNamespaceRolesParams{}
	}
	resp, err := c.client.ListNamespaceRolesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list roles: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetNamespaceRole retrieves a specific namespace-scoped authorization role
func (c *Client) GetNamespaceRole(ctx context.Context, namespaceName, name string) (*gen.AuthzRole, error) {
	resp, err := c.client.GetNamespaceRoleWithResponse(ctx, namespaceName, name)
	if err != nil {
		return nil, fmt.Errorf("failed to get role: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListNamespaceRoleBindings retrieves all namespace-scoped role bindings
func (c *Client) ListNamespaceRoleBindings(ctx context.Context, namespaceName string, params *gen.ListNamespaceRoleBindingsParams) (*gen.AuthzRoleBindingList, error) {
	if params == nil {
		params = &gen.ListNamespaceRoleBindingsParams{}
	}
	resp, err := c.client.ListNamespaceRoleBindingsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list role bindings: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetNamespaceRoleBinding retrieves a specific namespace-scoped role binding
func (c *Client) GetNamespaceRoleBinding(ctx context.Context, namespaceName, name string) (*gen.AuthzRoleBinding, error) {
	resp, err := c.client.GetNamespaceRoleBindingWithResponse(ctx, namespaceName, name)
	if err != nil {
		return nil, fmt.Errorf("failed to get role binding: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteClusterRole deletes a cluster-scoped authorization role
func (c *Client) DeleteClusterRole(ctx context.Context, name string) error {
	resp, err := c.client.DeleteClusterRoleWithResponse(ctx, name)
	if err != nil {
		return fmt.Errorf("failed to delete cluster role: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// DeleteClusterRoleBinding deletes a cluster-scoped role binding
func (c *Client) DeleteClusterRoleBinding(ctx context.Context, name string) error {
	resp, err := c.client.DeleteClusterRoleBindingWithResponse(ctx, name)
	if err != nil {
		return fmt.Errorf("failed to delete cluster role binding: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// DeleteNamespaceRole deletes a namespace-scoped authorization role
func (c *Client) DeleteNamespaceRole(ctx context.Context, namespaceName, name string) error {
	resp, err := c.client.DeleteNamespaceRoleWithResponse(ctx, namespaceName, name)
	if err != nil {
		return fmt.Errorf("failed to delete role: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// DeleteNamespaceRoleBinding deletes a namespace-scoped role binding
func (c *Client) DeleteNamespaceRoleBinding(ctx context.Context, namespaceName, name string) error {
	resp, err := c.client.DeleteNamespaceRoleBindingWithResponse(ctx, namespaceName, name)
	if err != nil {
		return fmt.Errorf("failed to delete role binding: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetWorkflowRunLogs retrieves live logs for a workflow run from the workflow plane
func (c *Client) GetWorkflowRunLogs(ctx context.Context, namespaceName, runName string, params *gen.GetWorkflowRunLogsParams) ([]gen.WorkflowRunLogEntry, error) {
	if params == nil {
		params = &gen.GetWorkflowRunLogsParams{}
	}
	resp, err := c.client.GetWorkflowRunLogsWithResponse(ctx, namespaceName, runName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to get workflow run logs: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return *resp.JSON200, nil
}

// GetWorkflowRunStatus retrieves the status of a workflow run including live observability info
func (c *Client) GetWorkflowRunStatus(ctx context.Context, namespaceName, runName string) (*gen.WorkflowRunStatusResponse, error) {
	resp, err := c.client.GetWorkflowRunStatusWithResponse(ctx, namespaceName, runName)
	if err != nil {
		return nil, fmt.Errorf("failed to get workflow run status: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetClusterWorkflowPlane retrieves a specific cluster workflow plane
func (c *Client) GetClusterWorkflowPlane(ctx context.Context, clusterWorkflowPlaneName string) (*gen.ClusterWorkflowPlane, error) {
	resp, err := c.client.GetClusterWorkflowPlaneWithResponse(ctx, clusterWorkflowPlaneName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster workflow plane: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// ListClusterWorkflowPlanes retrieves all cluster-scoped workflow planes
func (c *Client) ListClusterWorkflowPlanes(ctx context.Context, params *gen.ListClusterWorkflowPlanesParams) (*gen.ClusterWorkflowPlaneList, error) {
	if params == nil {
		params = &gen.ListClusterWorkflowPlanesParams{}
	}
	resp, err := c.client.ListClusterWorkflowPlanesWithResponse(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster workflow planes: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteClusterWorkflowPlane deletes a cluster workflow plane
func (c *Client) DeleteClusterWorkflowPlane(ctx context.Context, clusterWorkflowPlaneName string) error {
	resp, err := c.client.DeleteClusterWorkflowPlaneWithResponse(ctx, clusterWorkflowPlaneName)
	if err != nil {
		return fmt.Errorf("failed to delete cluster workflow plane: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListClusterObservabilityPlanes retrieves all cluster-scoped observability planes
func (c *Client) ListClusterObservabilityPlanes(ctx context.Context, params *gen.ListClusterObservabilityPlanesParams) (*gen.ClusterObservabilityPlaneList, error) {
	if params == nil {
		params = &gen.ListClusterObservabilityPlanesParams{}
	}
	resp, err := c.client.ListClusterObservabilityPlanesWithResponse(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster observability planes: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetClusterObservabilityPlane retrieves a specific cluster observability plane
func (c *Client) GetClusterObservabilityPlane(ctx context.Context, clusterObservabilityPlaneName string) (*gen.ClusterObservabilityPlane, error) {
	resp, err := c.client.GetClusterObservabilityPlaneWithResponse(ctx, clusterObservabilityPlaneName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster observability plane: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteClusterObservabilityPlane deletes a cluster observability plane
func (c *Client) DeleteClusterObservabilityPlane(ctx context.Context, clusterObservabilityPlaneName string) error {
	resp, err := c.client.DeleteClusterObservabilityPlaneWithResponse(ctx, clusterObservabilityPlaneName)
	if err != nil {
		return fmt.Errorf("failed to delete cluster observability plane: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetComponentTypeSchema retrieves the parameter schema for a component type
func (c *Client) GetComponentTypeSchema(ctx context.Context, namespaceName, ctName string) (*json.RawMessage, error) {
	resp, err := c.client.GetComponentTypeSchemaWithResponse(ctx, namespaceName, ctName)
	if err != nil {
		return nil, fmt.Errorf("failed to get component type schema: %w", err)
	}
	if resp.JSON404 != nil {
		return nil, fmt.Errorf("component type %q not found", ctName)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return schemaResponseToRaw(resp.JSON200)
}

// GetTraitSchema retrieves the parameter schema for a trait
func (c *Client) GetTraitSchema(ctx context.Context, namespaceName, traitName string) (*json.RawMessage, error) {
	resp, err := c.client.GetTraitSchemaWithResponse(ctx, namespaceName, traitName)
	if err != nil {
		return nil, fmt.Errorf("failed to get trait schema: %w", err)
	}
	if resp.JSON404 != nil {
		return nil, fmt.Errorf("trait %q not found", traitName)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return schemaResponseToRaw(resp.JSON200)
}

// GetWorkflowSchema retrieves the parameter schema for a workflow
func (c *Client) GetWorkflowSchema(ctx context.Context, namespaceName, workflowName string) (*json.RawMessage, error) {
	resp, err := c.client.GetWorkflowSchemaWithResponse(ctx, namespaceName, workflowName)
	if err != nil {
		return nil, fmt.Errorf("failed to get workflow schema: %w", err)
	}
	if resp.JSON404 != nil {
		return nil, fmt.Errorf("workflow %q not found", workflowName)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return schemaResponseToRaw(resp.JSON200)
}

// GetClusterComponentTypeSchema retrieves the parameter schema for a cluster-scoped component type
func (c *Client) GetClusterComponentTypeSchema(ctx context.Context, cctName string) (*json.RawMessage, error) {
	resp, err := c.client.GetClusterComponentTypeSchemaWithResponse(ctx, cctName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster component type schema: %w", err)
	}
	if resp.JSON404 != nil {
		return nil, fmt.Errorf("cluster component type %q not found", cctName)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return schemaResponseToRaw(resp.JSON200)
}

// GetClusterTraitSchema retrieves the parameter schema for a cluster-scoped trait
func (c *Client) GetClusterTraitSchema(ctx context.Context, clusterTraitName string) (*json.RawMessage, error) {
	resp, err := c.client.GetClusterTraitSchemaWithResponse(ctx, clusterTraitName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster trait schema: %w", err)
	}
	if resp.JSON404 != nil {
		return nil, fmt.Errorf("cluster trait %q not found", clusterTraitName)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return schemaResponseToRaw(resp.JSON200)
}

// GetClusterWorkflowSchema retrieves the parameter schema for a cluster-scoped workflow
func (c *Client) GetClusterWorkflowSchema(ctx context.Context, clusterWorkflowName string) (*json.RawMessage, error) {
	resp, err := c.client.GetClusterWorkflowSchemaWithResponse(ctx, clusterWorkflowName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster workflow schema: %w", err)
	}
	if resp.JSON404 != nil {
		return nil, fmt.Errorf("cluster workflow %q not found", clusterWorkflowName)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return schemaResponseToRaw(resp.JSON200)
}

// ListResourceTypes retrieves all resource types for a namespace
func (c *Client) ListResourceTypes(ctx context.Context, namespaceName string, params *gen.ListResourceTypesParams) (*gen.ResourceTypeList, error) {
	if params == nil {
		params = &gen.ListResourceTypesParams{}
	}
	resp, err := c.client.ListResourceTypesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list resource types: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetResourceType retrieves a specific resource type
func (c *Client) GetResourceType(ctx context.Context, namespaceName, rtName string) (*gen.ResourceType, error) {
	resp, err := c.client.GetResourceTypeWithResponse(ctx, namespaceName, rtName)
	if err != nil {
		return nil, fmt.Errorf("failed to get resource type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateResourceType creates a new resource type
func (c *Client) CreateResourceType(ctx context.Context, namespaceName string, rt gen.ResourceType) (*gen.ResourceType, error) {
	resp, err := c.client.CreateResourceTypeWithResponse(ctx, namespaceName, rt)
	if err != nil {
		return nil, fmt.Errorf("failed to create resource type: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateResourceType updates an existing resource type
func (c *Client) UpdateResourceType(ctx context.Context, namespaceName, rtName string, rt gen.ResourceType) (*gen.ResourceType, error) {
	resp, err := c.client.UpdateResourceTypeWithResponse(ctx, namespaceName, rtName, rt)
	if err != nil {
		return nil, fmt.Errorf("failed to update resource type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteResourceType deletes a resource type
func (c *Client) DeleteResourceType(ctx context.Context, namespaceName, rtName string) error {
	resp, err := c.client.DeleteResourceTypeWithResponse(ctx, namespaceName, rtName)
	if err != nil {
		return fmt.Errorf("failed to delete resource type: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetResourceTypeSchema retrieves the parameter schema for a resource type
func (c *Client) GetResourceTypeSchema(ctx context.Context, namespaceName, rtName string) (*json.RawMessage, error) {
	resp, err := c.client.GetResourceTypeSchemaWithResponse(ctx, namespaceName, rtName)
	if err != nil {
		return nil, fmt.Errorf("failed to get resource type schema: %w", err)
	}
	if resp.JSON404 != nil {
		return nil, fmt.Errorf("resource type %q not found", rtName)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return schemaResponseToRaw(resp.JSON200)
}

// ListClusterResourceTypes retrieves all cluster-scoped resource types
func (c *Client) ListClusterResourceTypes(ctx context.Context, params *gen.ListClusterResourceTypesParams) (*gen.ClusterResourceTypeList, error) {
	if params == nil {
		params = &gen.ListClusterResourceTypesParams{}
	}
	resp, err := c.client.ListClusterResourceTypesWithResponse(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster resource types: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetClusterResourceType retrieves a specific cluster resource type
func (c *Client) GetClusterResourceType(ctx context.Context, crtName string) (*gen.ClusterResourceType, error) {
	resp, err := c.client.GetClusterResourceTypeWithResponse(ctx, crtName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster resource type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateClusterResourceType creates a new cluster resource type
func (c *Client) CreateClusterResourceType(ctx context.Context, crt gen.ClusterResourceType) (*gen.ClusterResourceType, error) {
	resp, err := c.client.CreateClusterResourceTypeWithResponse(ctx, crt)
	if err != nil {
		return nil, fmt.Errorf("failed to create cluster resource type: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateClusterResourceType updates an existing cluster resource type
func (c *Client) UpdateClusterResourceType(ctx context.Context, crtName string, crt gen.ClusterResourceType) (*gen.ClusterResourceType, error) {
	resp, err := c.client.UpdateClusterResourceTypeWithResponse(ctx, crtName, crt)
	if err != nil {
		return nil, fmt.Errorf("failed to update cluster resource type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteClusterResourceType deletes a cluster resource type
func (c *Client) DeleteClusterResourceType(ctx context.Context, crtName string) error {
	resp, err := c.client.DeleteClusterResourceTypeWithResponse(ctx, crtName)
	if err != nil {
		return fmt.Errorf("failed to delete cluster resource type: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetClusterResourceTypeSchema retrieves the parameter schema for a cluster-scoped resource type
func (c *Client) GetClusterResourceTypeSchema(ctx context.Context, crtName string) (*json.RawMessage, error) {
	resp, err := c.client.GetClusterResourceTypeSchemaWithResponse(ctx, crtName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster resource type schema: %w", err)
	}
	if resp.JSON404 != nil {
		return nil, fmt.Errorf("cluster resource type %q not found", crtName)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return schemaResponseToRaw(resp.JSON200)
}

// ListProjectTypes retrieves all project types in a namespace
func (c *Client) ListProjectTypes(ctx context.Context, namespaceName string, params *gen.ListProjectTypesParams) (*gen.ProjectTypeList, error) {
	if params == nil {
		params = &gen.ListProjectTypesParams{}
	}
	resp, err := c.client.ListProjectTypesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list project types: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetProjectType retrieves a specific project type
func (c *Client) GetProjectType(ctx context.Context, namespaceName, ptName string) (*gen.ProjectType, error) {
	resp, err := c.client.GetProjectTypeWithResponse(ctx, namespaceName, ptName)
	if err != nil {
		return nil, fmt.Errorf("failed to get project type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateProjectType creates a new project type
func (c *Client) CreateProjectType(ctx context.Context, namespaceName string, pt gen.ProjectType) (*gen.ProjectType, error) {
	resp, err := c.client.CreateProjectTypeWithResponse(ctx, namespaceName, pt)
	if err != nil {
		return nil, fmt.Errorf("failed to create project type: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateProjectType updates an existing project type
func (c *Client) UpdateProjectType(ctx context.Context, namespaceName, ptName string, pt gen.ProjectType) (*gen.ProjectType, error) {
	resp, err := c.client.UpdateProjectTypeWithResponse(ctx, namespaceName, ptName, pt)
	if err != nil {
		return nil, fmt.Errorf("failed to update project type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteProjectType deletes a project type
func (c *Client) DeleteProjectType(ctx context.Context, namespaceName, ptName string) error {
	resp, err := c.client.DeleteProjectTypeWithResponse(ctx, namespaceName, ptName)
	if err != nil {
		return fmt.Errorf("failed to delete project type: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetProjectTypeSchema retrieves the parameter schema for a project type
func (c *Client) GetProjectTypeSchema(ctx context.Context, namespaceName, ptName string) (*json.RawMessage, error) {
	resp, err := c.client.GetProjectTypeSchemaWithResponse(ctx, namespaceName, ptName)
	if err != nil {
		return nil, fmt.Errorf("failed to get project type schema: %w", err)
	}
	if resp.JSON404 != nil {
		return nil, fmt.Errorf("project type %q not found", ptName)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return schemaResponseToRaw(resp.JSON200)
}

// ListClusterProjectTypes retrieves all cluster-scoped project types
func (c *Client) ListClusterProjectTypes(ctx context.Context, params *gen.ListClusterProjectTypesParams) (*gen.ClusterProjectTypeList, error) {
	if params == nil {
		params = &gen.ListClusterProjectTypesParams{}
	}
	resp, err := c.client.ListClusterProjectTypesWithResponse(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster project types: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetClusterProjectType retrieves a specific cluster project type
func (c *Client) GetClusterProjectType(ctx context.Context, cptName string) (*gen.ClusterProjectType, error) {
	resp, err := c.client.GetClusterProjectTypeWithResponse(ctx, cptName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster project type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateClusterProjectType creates a new cluster project type
func (c *Client) CreateClusterProjectType(ctx context.Context, cpt gen.ClusterProjectType) (*gen.ClusterProjectType, error) {
	resp, err := c.client.CreateClusterProjectTypeWithResponse(ctx, cpt)
	if err != nil {
		return nil, fmt.Errorf("failed to create cluster project type: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateClusterProjectType updates an existing cluster project type
func (c *Client) UpdateClusterProjectType(ctx context.Context, cptName string, cpt gen.ClusterProjectType) (*gen.ClusterProjectType, error) {
	resp, err := c.client.UpdateClusterProjectTypeWithResponse(ctx, cptName, cpt)
	if err != nil {
		return nil, fmt.Errorf("failed to update cluster project type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteClusterProjectType deletes a cluster project type
func (c *Client) DeleteClusterProjectType(ctx context.Context, cptName string) error {
	resp, err := c.client.DeleteClusterProjectTypeWithResponse(ctx, cptName)
	if err != nil {
		return fmt.Errorf("failed to delete cluster project type: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetClusterProjectTypeSchema retrieves the parameter schema for a cluster-scoped project type
func (c *Client) GetClusterProjectTypeSchema(ctx context.Context, cptName string) (*json.RawMessage, error) {
	resp, err := c.client.GetClusterProjectTypeSchemaWithResponse(ctx, cptName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster project type schema: %w", err)
	}
	if resp.JSON404 != nil {
		return nil, fmt.Errorf("cluster project type %q not found", cptName)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return schemaResponseToRaw(resp.JSON200)
}

// ListProjectReleases retrieves all project releases in a namespace
func (c *Client) ListProjectReleases(ctx context.Context, namespaceName string, params *gen.ListProjectReleasesParams) (*gen.ProjectReleaseList, error) {
	if params == nil {
		params = &gen.ListProjectReleasesParams{}
	}
	resp, err := c.client.ListProjectReleasesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list project releases: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetProjectRelease retrieves a specific project release
func (c *Client) GetProjectRelease(ctx context.Context, namespaceName, projectReleaseName string) (*gen.ProjectRelease, error) {
	resp, err := c.client.GetProjectReleaseWithResponse(ctx, namespaceName, projectReleaseName)
	if err != nil {
		return nil, fmt.Errorf("failed to get project release: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateProjectRelease creates a new project release
func (c *Client) CreateProjectRelease(ctx context.Context, namespaceName string, pr gen.ProjectRelease) (*gen.ProjectRelease, error) {
	resp, err := c.client.CreateProjectReleaseWithResponse(ctx, namespaceName, pr)
	if err != nil {
		return nil, fmt.Errorf("failed to create project release: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// DeleteProjectRelease deletes a project release
func (c *Client) DeleteProjectRelease(ctx context.Context, namespaceName, projectReleaseName string) error {
	resp, err := c.client.DeleteProjectReleaseWithResponse(ctx, namespaceName, projectReleaseName)
	if err != nil {
		return fmt.Errorf("failed to delete project release: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListProjectReleaseBindings retrieves all project release bindings in a namespace
func (c *Client) ListProjectReleaseBindings(ctx context.Context, namespaceName string, params *gen.ListProjectReleaseBindingsParams) (*gen.ProjectReleaseBindingList, error) {
	if params == nil {
		params = &gen.ListProjectReleaseBindingsParams{}
	}
	resp, err := c.client.ListProjectReleaseBindingsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list project release bindings: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetProjectReleaseBinding retrieves a specific project release binding
func (c *Client) GetProjectReleaseBinding(ctx context.Context, namespaceName, bindingName string) (*gen.ProjectReleaseBinding, error) {
	resp, err := c.client.GetProjectReleaseBindingWithResponse(ctx, namespaceName, bindingName)
	if err != nil {
		return nil, fmt.Errorf("failed to get project release binding: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateProjectReleaseBinding creates a new project release binding
func (c *Client) CreateProjectReleaseBinding(ctx context.Context, namespaceName string, prb gen.ProjectReleaseBinding) (*gen.ProjectReleaseBinding, error) {
	resp, err := c.client.CreateProjectReleaseBindingWithResponse(ctx, namespaceName, prb)
	if err != nil {
		return nil, fmt.Errorf("failed to create project release binding: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateProjectReleaseBinding updates an existing project release binding
func (c *Client) UpdateProjectReleaseBinding(ctx context.Context, namespaceName, bindingName string, prb gen.ProjectReleaseBinding) (*gen.ProjectReleaseBinding, error) {
	resp, err := c.client.UpdateProjectReleaseBindingWithResponse(ctx, namespaceName, bindingName, prb)
	if err != nil {
		return nil, fmt.Errorf("failed to update project release binding: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteProjectReleaseBinding deletes a project release binding
func (c *Client) DeleteProjectReleaseBinding(ctx context.Context, namespaceName, bindingName string) error {
	resp, err := c.client.DeleteProjectReleaseBindingWithResponse(ctx, namespaceName, bindingName)
	if err != nil {
		return fmt.Errorf("failed to delete project release binding: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListResources retrieves all resources for a namespace
func (c *Client) ListResources(ctx context.Context, namespaceName string, params *gen.ListResourcesParams) (*gen.ResourceInstanceList, error) {
	if params == nil {
		params = &gen.ListResourcesParams{}
	}
	resp, err := c.client.ListResourcesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list resources: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetResource retrieves a specific resource
func (c *Client) GetResource(ctx context.Context, namespaceName, resourceName string) (*gen.ResourceInstance, error) {
	resp, err := c.client.GetResourceWithResponse(ctx, namespaceName, resourceName)
	if err != nil {
		return nil, fmt.Errorf("failed to get resource: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateResource creates a new resource
func (c *Client) CreateResource(ctx context.Context, namespaceName string, r gen.ResourceInstance) (*gen.ResourceInstance, error) {
	resp, err := c.client.CreateResourceWithResponse(ctx, namespaceName, r)
	if err != nil {
		return nil, fmt.Errorf("failed to create resource: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateResource updates an existing resource
func (c *Client) UpdateResource(ctx context.Context, namespaceName, resourceName string, r gen.ResourceInstance) (*gen.ResourceInstance, error) {
	resp, err := c.client.UpdateResourceWithResponse(ctx, namespaceName, resourceName, r)
	if err != nil {
		return nil, fmt.Errorf("failed to update resource: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteResource deletes a resource
func (c *Client) DeleteResource(ctx context.Context, namespaceName, resourceName string) error {
	resp, err := c.client.DeleteResourceWithResponse(ctx, namespaceName, resourceName)
	if err != nil {
		return fmt.Errorf("failed to delete resource: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListResourceReleases retrieves all resource releases for a namespace
func (c *Client) ListResourceReleases(ctx context.Context, namespaceName string, params *gen.ListResourceReleasesParams) (*gen.ResourceReleaseList, error) {
	if params == nil {
		params = &gen.ListResourceReleasesParams{}
	}
	resp, err := c.client.ListResourceReleasesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list resource releases: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetResourceRelease retrieves a specific resource release
func (c *Client) GetResourceRelease(ctx context.Context, namespaceName, resourceReleaseName string) (*gen.ResourceRelease, error) {
	resp, err := c.client.GetResourceReleaseWithResponse(ctx, namespaceName, resourceReleaseName)
	if err != nil {
		return nil, fmt.Errorf("failed to get resource release: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateResourceRelease creates a new resource release
func (c *Client) CreateResourceRelease(ctx context.Context, namespaceName string, rr gen.ResourceRelease) (*gen.ResourceRelease, error) {
	resp, err := c.client.CreateResourceReleaseWithResponse(ctx, namespaceName, rr)
	if err != nil {
		return nil, fmt.Errorf("failed to create resource release: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// DeleteResourceRelease deletes a resource release
func (c *Client) DeleteResourceRelease(ctx context.Context, namespaceName, resourceReleaseName string) error {
	resp, err := c.client.DeleteResourceReleaseWithResponse(ctx, namespaceName, resourceReleaseName)
	if err != nil {
		return fmt.Errorf("failed to delete resource release: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListResourceReleaseBindings retrieves all resource release bindings for a namespace
func (c *Client) ListResourceReleaseBindings(ctx context.Context, namespaceName string, params *gen.ListResourceReleaseBindingsParams) (*gen.ResourceReleaseBindingList, error) {
	if params == nil {
		params = &gen.ListResourceReleaseBindingsParams{}
	}
	resp, err := c.client.ListResourceReleaseBindingsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list resource release bindings: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetResourceReleaseBinding retrieves a specific resource release binding
func (c *Client) GetResourceReleaseBinding(ctx context.Context, namespaceName, bindingName string) (*gen.ResourceReleaseBinding, error) {
	resp, err := c.client.GetResourceReleaseBindingWithResponse(ctx, namespaceName, bindingName)
	if err != nil {
		return nil, fmt.Errorf("failed to get resource release binding: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateResourceReleaseBinding creates a new resource release binding
func (c *Client) CreateResourceReleaseBinding(ctx context.Context, namespaceName string, rrb gen.ResourceReleaseBinding) (*gen.ResourceReleaseBinding, error) {
	resp, err := c.client.CreateResourceReleaseBindingWithResponse(ctx, namespaceName, rrb)
	if err != nil {
		return nil, fmt.Errorf("failed to create resource release binding: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateResourceReleaseBinding updates an existing resource release binding
func (c *Client) UpdateResourceReleaseBinding(ctx context.Context, namespaceName, bindingName string, rrb gen.ResourceReleaseBinding) (*gen.ResourceReleaseBinding, error) {
	resp, err := c.client.UpdateResourceReleaseBindingWithResponse(ctx, namespaceName, bindingName, rrb)
	if err != nil {
		return nil, fmt.Errorf("failed to update resource release binding: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteResourceReleaseBinding deletes a resource release binding
func (c *Client) DeleteResourceReleaseBinding(ctx context.Context, namespaceName, bindingName string) error {
	resp, err := c.client.DeleteResourceReleaseBindingWithResponse(ctx, namespaceName, bindingName)
	if err != nil {
		return fmt.Errorf("failed to delete resource release binding: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListEndpointTypes retrieves all endpoint types for a namespace
func (c *Client) ListEndpointTypes(ctx context.Context, namespaceName string, params *gen.ListEndpointTypesParams) (*gen.EndpointTypeList, error) {
	if params == nil {
		params = &gen.ListEndpointTypesParams{}
	}
	resp, err := c.client.ListEndpointTypesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list endpoint types: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetEndpointType retrieves a specific endpoint type
func (c *Client) GetEndpointType(ctx context.Context, namespaceName, etName string) (*gen.EndpointType, error) {
	resp, err := c.client.GetEndpointTypeWithResponse(ctx, namespaceName, etName)
	if err != nil {
		return nil, fmt.Errorf("failed to get endpoint type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateEndpointType creates a new endpoint type
func (c *Client) CreateEndpointType(ctx context.Context, namespaceName string, et gen.EndpointType) (*gen.EndpointType, error) {
	resp, err := c.client.CreateEndpointTypeWithResponse(ctx, namespaceName, et)
	if err != nil {
		return nil, fmt.Errorf("failed to create endpoint type: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateEndpointType updates an existing endpoint type
func (c *Client) UpdateEndpointType(ctx context.Context, namespaceName, etName string, et gen.EndpointType) (*gen.EndpointType, error) {
	resp, err := c.client.UpdateEndpointTypeWithResponse(ctx, namespaceName, etName, et)
	if err != nil {
		return nil, fmt.Errorf("failed to update endpoint type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteEndpointType deletes a endpoint type
func (c *Client) DeleteEndpointType(ctx context.Context, namespaceName, etName string) error {
	resp, err := c.client.DeleteEndpointTypeWithResponse(ctx, namespaceName, etName)
	if err != nil {
		return fmt.Errorf("failed to delete endpoint type: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetEndpointTypeSchema retrieves the parameter schema for a endpoint type
func (c *Client) GetEndpointTypeSchema(ctx context.Context, namespaceName, etName string) (*json.RawMessage, error) {
	resp, err := c.client.GetEndpointTypeSchemaWithResponse(ctx, namespaceName, etName)
	if err != nil {
		return nil, fmt.Errorf("failed to get endpoint type schema: %w", err)
	}
	if resp.JSON404 != nil {
		return nil, fmt.Errorf("endpoint type %q not found", etName)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return schemaResponseToRaw(resp.JSON200)
}

// ListClusterEndpointTypes retrieves all cluster-scoped endpoint types
func (c *Client) ListClusterEndpointTypes(ctx context.Context, params *gen.ListClusterEndpointTypesParams) (*gen.ClusterEndpointTypeList, error) {
	if params == nil {
		params = &gen.ListClusterEndpointTypesParams{}
	}
	resp, err := c.client.ListClusterEndpointTypesWithResponse(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster endpoint types: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetClusterEndpointType retrieves a specific cluster endpoint type
func (c *Client) GetClusterEndpointType(ctx context.Context, cetName string) (*gen.ClusterEndpointType, error) {
	resp, err := c.client.GetClusterEndpointTypeWithResponse(ctx, cetName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster endpoint type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateClusterEndpointType creates a new cluster endpoint type
func (c *Client) CreateClusterEndpointType(ctx context.Context, cet gen.ClusterEndpointType) (*gen.ClusterEndpointType, error) {
	resp, err := c.client.CreateClusterEndpointTypeWithResponse(ctx, cet)
	if err != nil {
		return nil, fmt.Errorf("failed to create cluster endpoint type: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateClusterEndpointType updates an existing cluster endpoint type
func (c *Client) UpdateClusterEndpointType(ctx context.Context, cetName string, cet gen.ClusterEndpointType) (*gen.ClusterEndpointType, error) {
	resp, err := c.client.UpdateClusterEndpointTypeWithResponse(ctx, cetName, cet)
	if err != nil {
		return nil, fmt.Errorf("failed to update cluster endpoint type: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteClusterEndpointType deletes a cluster endpoint type
func (c *Client) DeleteClusterEndpointType(ctx context.Context, cetName string) error {
	resp, err := c.client.DeleteClusterEndpointTypeWithResponse(ctx, cetName)
	if err != nil {
		return fmt.Errorf("failed to delete cluster endpoint type: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// GetClusterEndpointTypeSchema retrieves the parameter schema for a cluster-scoped endpoint type
func (c *Client) GetClusterEndpointTypeSchema(ctx context.Context, cetName string) (*json.RawMessage, error) {
	resp, err := c.client.GetClusterEndpointTypeSchemaWithResponse(ctx, cetName)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster endpoint type schema: %w", err)
	}
	if resp.JSON404 != nil {
		return nil, fmt.Errorf("cluster endpoint type %q not found", cetName)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return schemaResponseToRaw(resp.JSON200)
}

// ListEndpoints retrieves all endpoints for a namespace
func (c *Client) ListEndpoints(ctx context.Context, namespaceName string, params *gen.ListEndpointsParams) (*gen.EndpointList, error) {
	if params == nil {
		params = &gen.ListEndpointsParams{}
	}
	resp, err := c.client.ListEndpointsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list endpoints: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetEndpoint retrieves a specific endpoint
func (c *Client) GetEndpoint(ctx context.Context, namespaceName, endpointName string) (*gen.Endpoint, error) {
	resp, err := c.client.GetEndpointWithResponse(ctx, namespaceName, endpointName)
	if err != nil {
		return nil, fmt.Errorf("failed to get endpoint: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateEndpoint creates a new endpoint
func (c *Client) CreateEndpoint(ctx context.Context, namespaceName string, e gen.Endpoint) (*gen.Endpoint, error) {
	resp, err := c.client.CreateEndpointWithResponse(ctx, namespaceName, e)
	if err != nil {
		return nil, fmt.Errorf("failed to create endpoint: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateEndpoint updates an existing endpoint
func (c *Client) UpdateEndpoint(ctx context.Context, namespaceName, endpointName string, e gen.Endpoint) (*gen.Endpoint, error) {
	resp, err := c.client.UpdateEndpointWithResponse(ctx, namespaceName, endpointName, e)
	if err != nil {
		return nil, fmt.Errorf("failed to update endpoint: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteEndpoint deletes a endpoint
func (c *Client) DeleteEndpoint(ctx context.Context, namespaceName, endpointName string) error {
	resp, err := c.client.DeleteEndpointWithResponse(ctx, namespaceName, endpointName)
	if err != nil {
		return fmt.Errorf("failed to delete endpoint: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListEndpointReleases retrieves all endpoint releases for a namespace
func (c *Client) ListEndpointReleases(ctx context.Context, namespaceName string, params *gen.ListEndpointReleasesParams) (*gen.EndpointReleaseList, error) {
	if params == nil {
		params = &gen.ListEndpointReleasesParams{}
	}
	resp, err := c.client.ListEndpointReleasesWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list endpoint releases: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetEndpointRelease retrieves a specific endpoint release
func (c *Client) GetEndpointRelease(ctx context.Context, namespaceName, endpointReleaseName string) (*gen.EndpointRelease, error) {
	resp, err := c.client.GetEndpointReleaseWithResponse(ctx, namespaceName, endpointReleaseName)
	if err != nil {
		return nil, fmt.Errorf("failed to get endpoint release: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteEndpointRelease deletes a endpoint release
func (c *Client) DeleteEndpointRelease(ctx context.Context, namespaceName, endpointReleaseName string) error {
	resp, err := c.client.DeleteEndpointReleaseWithResponse(ctx, namespaceName, endpointReleaseName)
	if err != nil {
		return fmt.Errorf("failed to delete endpoint release: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

// ListEndpointReleaseBindings retrieves all endpoint release bindings for a namespace
func (c *Client) ListEndpointReleaseBindings(ctx context.Context, namespaceName string, params *gen.ListEndpointReleaseBindingsParams) (*gen.EndpointReleaseBindingList, error) {
	if params == nil {
		params = &gen.ListEndpointReleaseBindingsParams{}
	}
	resp, err := c.client.ListEndpointReleaseBindingsWithResponse(ctx, namespaceName, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list endpoint release bindings: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// GetEndpointReleaseBinding retrieves a specific endpoint release binding
func (c *Client) GetEndpointReleaseBinding(ctx context.Context, namespaceName, bindingName string) (*gen.EndpointReleaseBinding, error) {
	resp, err := c.client.GetEndpointReleaseBindingWithResponse(ctx, namespaceName, bindingName)
	if err != nil {
		return nil, fmt.Errorf("failed to get endpoint release binding: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// CreateEndpointReleaseBinding creates a new endpoint release binding
func (c *Client) CreateEndpointReleaseBinding(ctx context.Context, namespaceName string, erb gen.EndpointReleaseBinding) (*gen.EndpointReleaseBinding, error) {
	resp, err := c.client.CreateEndpointReleaseBindingWithResponse(ctx, namespaceName, erb)
	if err != nil {
		return nil, fmt.Errorf("failed to create endpoint release binding: %w", err)
	}
	if resp.JSON201 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON201, nil
}

// UpdateEndpointReleaseBinding updates an existing endpoint release binding
func (c *Client) UpdateEndpointReleaseBinding(ctx context.Context, namespaceName, bindingName string, erb gen.EndpointReleaseBinding) (*gen.EndpointReleaseBinding, error) {
	resp, err := c.client.UpdateEndpointReleaseBindingWithResponse(ctx, namespaceName, bindingName, erb)
	if err != nil {
		return nil, fmt.Errorf("failed to update endpoint release binding: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, apiError(resp.StatusCode(), resp.Body)
	}
	return resp.JSON200, nil
}

// DeleteEndpointReleaseBinding deletes a endpoint release binding
func (c *Client) DeleteEndpointReleaseBinding(ctx context.Context, namespaceName, bindingName string) error {
	resp, err := c.client.DeleteEndpointReleaseBindingWithResponse(ctx, namespaceName, bindingName)
	if err != nil {
		return fmt.Errorf("failed to delete endpoint release binding: %w", err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return apiError(resp.StatusCode(), resp.Body)
	}
	return nil
}

func schemaResponseToRaw(schema *gen.SchemaResponse) (*json.RawMessage, error) {
	data, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal schema: %w", err)
	}
	raw := json.RawMessage(data)
	return &raw, nil
}
