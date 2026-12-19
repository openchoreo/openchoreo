// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"

	"github.com/openriti-platform/openriti/internal/occ/cmd/pagination"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/internal/releaseline"
)

// resourcePage holds typed list items and pagination.
type resourcePage[T any] struct {
	Items      []T            `json:"items"`
	Pagination gen.Pagination `json:"pagination"`
}

type apiResponseError struct {
	statusCode int
	message    string
}

func (e *apiResponseError) Error() string {
	return e.message
}

type resourceFetcher func(context.Context, string) ([]Resource, error)

// Fetch collects configuration and selected releases across the cluster.
// Requests are sequential and do not form an atomic snapshot.
func Fetch(ctx context.Context, c client.Interface, allReleases bool) (*FetchResult, error) {
	return fetchResources(ctx, c, allReleases, getReleaseCutoff(time.Now()))
}

func fetchResources(ctx context.Context, c client.Interface, allReleases bool, cutoff time.Time) (*FetchResult, error) {
	if c == nil {
		return nil, fmt.Errorf("API client is required")
	}

	provider, ok := c.(generatedClientProvider)
	if !ok {
		return nil, fmt.Errorf("API client does not expose the generated client required to preserve export numbers")
	}
	api := provider.GetClient()
	if api == nil {
		return nil, fmt.Errorf("generated API client is missing")
	}

	resources, err := fetchCollections(ctx, "", getClusterFetchers(api))
	if err != nil {
		return nil, err
	}

	namespaces, err := fetchNamespaces(ctx, api)
	if err != nil {
		return nil, err
	}

	fetchers := getNamespacedFetchers(api)
	preservedPaths := make(map[string]struct{})
	var warnings []string
	for _, namespace := range namespaces {
		name := namespace.Metadata.Name
		if name == "" {
			return nil, fmt.Errorf("fetch Namespace: response item has no metadata.name")
		}
		resources = append(resources, Resource{Kind: namespaceKind, Name: name, Object: namespace})
		items, err := fetchCollections(ctx, name, fetchers)
		if err != nil {
			return nil, err
		}
		resources = append(resources, items...)
		// Release Lines require component names from the namespace resource list.
		lines, err := fetchReleaseLines(ctx, api, name, items)
		if err != nil {
			return nil, err
		}
		resources = append(resources, lines...)
		// Release selection requires bindings to identify referenced releases.
		selection := releaseSelection{
			all: allReleases, cutoff: cutoff, references: getBindingReleaseReferences(items), preservedPaths: preservedPaths,
		}
		releases, err := fetchCollections(ctx, name, getReleaseFetchers(api, &selection))
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, selection.getReferenceWarnings()...)
		resources = append(resources, releases...)
	}
	result := &FetchResult{Resources: resources, PreservedPaths: preservedPaths, Warnings: warnings}
	if !allReleases {
		result.ReleaseCutoff = &cutoff
	}
	return result, nil
}

// fetchReleaseLines collects persisted component release lines, excluding synthetic main.
func fetchReleaseLines(ctx context.Context, c *gen.ClientWithResponses, namespace string, resources []Resource) ([]Resource, error) {
	var lines []Resource
	for _, component := range resources {
		if component.Kind != componentKind {
			continue
		}
		if object, ok := component.Object.(gen.Component); ok && object.Metadata.DeletionTimestamp != nil {
			continue
		}
		fetch := newFetcher(releaseLineKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.ReleaseLine], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				response, err := decodePage[gen.ReleaseLine](c.ListComponentReleaseLines(ctx, namespace, component.Name,
					&gen.ListComponentReleaseLinesParams{Limit: pageLimit, Cursor: pageCursor}))
				if err != nil || response == nil {
					return response, err
				}
				items := make([]gen.ReleaseLine, 0, len(response.Items))
				for _, line := range response.Items {
					if line.Metadata.Name != releaseline.MainLine {
						items = append(items, line)
					}
				}
				return &resourcePage[gen.ReleaseLine]{Items: items, Pagination: response.Pagination}, nil
			},
			func(item gen.ReleaseLine) string { return item.Metadata.Name },
		)
		items, err := fetch(ctx, namespace)
		if err != nil {
			var responseErr *apiResponseError
			if errors.As(err, &responseErr) && responseErr.statusCode == http.StatusNotFound {
				continue
			}
			return nil, fmt.Errorf("component %q: %w", component.Name, err)
		}
		lines = append(lines, items...)
	}
	return lines, nil
}

// getReleaseCutoff returns the UTC three-month cutoff, clamped to the target month's last day.
func getReleaseCutoff(now time.Time) time.Time {
	now = now.UTC()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -3, 0)
	day := min(now.Day(), month.AddDate(0, 1, -1).Day())
	return time.Date(month.Year(), month.Month(), day, now.Hour(), now.Minute(), now.Second(), now.Nanosecond(), time.UTC)
}

type releaseIdentity struct {
	kind, namespace, name string
}

type releaseSelection struct {
	all            bool
	cutoff         time.Time
	references     map[releaseIdentity]bool
	preservedPaths map[string]struct{}
}

func getBindingReleaseReferences(resources []Resource) map[releaseIdentity]bool {
	references := make(map[releaseIdentity]bool)
	for _, resource := range resources {
		var kind string
		var name *string
		switch binding := resource.Object.(type) {
		case gen.ReleaseBinding:
			if binding.Spec != nil && binding.Metadata.DeletionTimestamp == nil {
				kind, name = componentReleaseKind, binding.Spec.ReleaseName
			}
		case gen.ProjectReleaseBinding:
			if binding.Spec != nil && binding.Metadata.DeletionTimestamp == nil {
				kind, name = projectReleaseKind, binding.Spec.ProjectRelease
			}
		case gen.ResourceReleaseBinding:
			if binding.Spec != nil && binding.Metadata.DeletionTimestamp == nil {
				kind, name = resourceReleaseKind, binding.Spec.ResourceRelease
			}
		case gen.EndpointReleaseBinding:
			if binding.Spec != nil && binding.Metadata.DeletionTimestamp == nil {
				kind, name = endpointReleaseKind, binding.Spec.EndpointRelease
			}
		}
		if name != nil && *name != "" {
			references[releaseIdentity{kind: kind, namespace: resource.Namespace, name: *name}] = false
		}
	}
	return references
}

func (s *releaseSelection) include(kind, namespace string, metadata gen.ObjectMeta, owner resourceOwner) (bool, error) {
	if metadata.Name == "" {
		return false, fmt.Errorf("response item has no metadata.name")
	}
	// Skip deleting releases.
	if metadata.DeletionTimestamp != nil {
		return false, nil
	}
	identity := releaseIdentity{kind: kind, namespace: namespace, name: metadata.Name}
	_, referenced := s.references[identity]
	if referenced {
		s.references[identity] = true
	}
	if s.all || referenced || metadata.CreationTimestamp == nil || !metadata.CreationTimestamp.Before(s.cutoff) {
		return true, nil
	}
	name, err := getResourcePath(Resource{Kind: kind, Namespace: namespace, Name: metadata.Name}, owner)
	if err != nil {
		return false, fmt.Errorf("locate excluded release %q: %w", metadata.Name, err)
	}
	s.preservedPaths[name] = struct{}{}
	return false, nil
}

func (s *releaseSelection) getReferenceWarnings() []string {
	var warnings []string
	for identity, found := range s.references {
		if !found {
			warnings = append(warnings, fmt.Sprintf("binding-referenced release is missing or marked for deletion: %s %q in namespace %q", identity.kind, identity.name, identity.namespace))
		}
	}
	sort.Strings(warnings)
	return warnings
}

// newReleaseFetcher filters release pages before accumulation.
func newReleaseFetcher[T any](
	kind string,
	list func(context.Context, string, int, string) (*resourcePage[T], error),
	identity func(T) (gen.ObjectMeta, resourceOwner),
	selection *releaseSelection,
) resourceFetcher {
	return newFetcher(kind, func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[T], error) {
		page, err := list(ctx, namespace, limit, cursor)
		if err != nil || page == nil {
			return page, err
		}
		items := make([]T, 0, len(page.Items))
		for _, item := range page.Items {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			metadata, owner := identity(item)
			include, err := selection.include(kind, namespace, metadata, owner)
			if err != nil {
				return nil, err
			}
			if include {
				items = append(items, item)
			}
		}
		return &resourcePage[T]{Items: items, Pagination: page.Pagination}, nil
	}, func(item T) string {
		metadata, _ := identity(item)
		return metadata.Name
	})
}

// fetchCollections runs every collection fetcher in the given scope.
func fetchCollections(ctx context.Context, namespace string, fetchers []resourceFetcher) ([]Resource, error) {
	var resources []Resource
	for _, fetch := range fetchers {
		items, err := fetch(ctx, namespace)
		if err != nil {
			return nil, err
		}
		resources = append(resources, items...)
	}
	return resources, nil
}

// fetchNamespaces collects every page of namespace objects.
func fetchNamespaces(ctx context.Context, c *gen.ClientWithResponses) ([]gen.Namespace, error) {
	return fetchAll(ctx, namespaceKind, "", func(limit int, cursor string) (*resourcePage[gen.Namespace], error) {
		pageLimit, pageCursor := getPageParams(limit, cursor)
		return decodePage[gen.Namespace](c.ListNamespaces(ctx, &gen.ListNamespacesParams{Limit: pageLimit, Cursor: pageCursor}))
	})
}

// decodePage decodes raw list responses with exact numeric literals.
func decodePage[T any](response *http.Response, requestErr error) (*resourcePage[T], error) {
	if requestErr != nil {
		return nil, requestErr
	}
	if response == nil || response.Body == nil {
		return nil, fmt.Errorf("API returned a nil list response or body")
	}
	defer func() { _ = response.Body.Close() }()
	decoder := json.NewDecoder(response.Body)
	decoder.UseNumber()
	if response.StatusCode != http.StatusOK {
		var problem gen.ErrorResponse
		if err := decoder.Decode(&problem); err == nil && problem.Error != "" {
			return nil, &apiResponseError{
				statusCode: response.StatusCode,
				message:    fmt.Sprintf("list request failed (HTTP %d): %s", response.StatusCode, problem.Error),
			}
		}
		return nil, &apiResponseError{
			statusCode: response.StatusCode,
			message:    fmt.Sprintf("list request failed (HTTP %d)", response.StatusCode),
		}
	}
	var page resourcePage[T]
	if err := decoder.Decode(&page); err != nil {
		return nil, fmt.Errorf("decode list: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("list response contains trailing data")
	}
	return &page, nil
}

// fetchAll collects every page and adds resource scope to errors.
func fetchAll[T any](
	ctx context.Context,
	kind, namespace string,
	fetchPage func(int, string) (*resourcePage[T], error),
) ([]T, error) {
	items, err := pagination.FetchAll(func(limit int, cursor string) ([]T, string, error) {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		page, err := fetchPage(limit, cursor)
		if err != nil {
			return nil, "", err
		}
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		if page == nil {
			return nil, "", fmt.Errorf("API returned a nil list response")
		}
		next := ""
		if page.Pagination.NextCursor != nil {
			next = *page.Pagination.NextCursor
		}
		return page.Items, next, nil
	})
	if err != nil {
		if namespace != "" {
			return nil, fmt.Errorf("fetch %s in namespace %q: %w", kind, namespace, err)
		}
		return nil, fmt.Errorf("fetch %s: %w", kind, err)
	}
	return items, nil
}

// newFetcher wraps typed collection items as export resources.
func newFetcher[T any](
	kind string,
	list func(context.Context, string, int, string) (*resourcePage[T], error),
	nameOf func(T) string,
) resourceFetcher {
	return func(ctx context.Context, namespace string) ([]Resource, error) {
		items, err := fetchAll(ctx, kind, namespace, func(limit int, cursor string) (*resourcePage[T], error) {
			return list(ctx, namespace, limit, cursor)
		})
		if err != nil {
			return nil, err
		}
		resources := make([]Resource, 0, len(items))
		for _, item := range items {
			name := nameOf(item)
			if name == "" {
				return nil, fmt.Errorf("fetch %s in namespace %q: response item has no metadata.name", kind, namespace)
			}
			resources = append(resources, Resource{Kind: kind, Namespace: namespace, Name: name, Object: item})
		}
		return resources, nil
	}
}

// getClusterFetchers declares the requested cluster-scoped inventory.
func getClusterFetchers(c *gen.ClientWithResponses) []resourceFetcher {
	return []resourceFetcher{
		newFetcher(clusterProjectTypeKind,
			func(ctx context.Context, _ string, limit int, cursor string) (*resourcePage[gen.ClusterProjectType], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ClusterProjectType](c.ListClusterProjectTypes(ctx, &gen.ListClusterProjectTypesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ClusterProjectType) string { return item.Metadata.Name },
		),
		newFetcher(clusterComponentTypeKind,
			func(ctx context.Context, _ string, limit int, cursor string) (*resourcePage[gen.ClusterComponentType], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ClusterComponentType](c.ListClusterComponentTypes(ctx, &gen.ListClusterComponentTypesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ClusterComponentType) string { return item.Metadata.Name },
		),
		newFetcher(clusterResourceTypeKind,
			func(ctx context.Context, _ string, limit int, cursor string) (*resourcePage[gen.ClusterResourceType], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ClusterResourceType](c.ListClusterResourceTypes(ctx, &gen.ListClusterResourceTypesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ClusterResourceType) string { return item.Metadata.Name },
		),
		newFetcher(clusterEndpointTypeKind,
			func(ctx context.Context, _ string, limit int, cursor string) (*resourcePage[gen.ClusterEndpointType], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ClusterEndpointType](c.ListClusterEndpointTypes(ctx, &gen.ListClusterEndpointTypesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ClusterEndpointType) string { return item.Metadata.Name },
		),
		newFetcher(clusterTraitKind,
			func(ctx context.Context, _ string, limit int, cursor string) (*resourcePage[gen.ClusterTrait], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ClusterTrait](c.ListClusterTraits(ctx, &gen.ListClusterTraitsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ClusterTrait) string { return item.Metadata.Name },
		),
		newFetcher(clusterWorkflowKind,
			func(ctx context.Context, _ string, limit int, cursor string) (*resourcePage[gen.ClusterWorkflow], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ClusterWorkflow](c.ListClusterWorkflows(ctx, &gen.ListClusterWorkflowsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ClusterWorkflow) string { return item.Metadata.Name },
		),
		newFetcher(clusterDataPlaneKind,
			func(ctx context.Context, _ string, limit int, cursor string) (*resourcePage[gen.ClusterDataPlane], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ClusterDataPlane](c.ListClusterDataPlanes(ctx, &gen.ListClusterDataPlanesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ClusterDataPlane) string { return item.Metadata.Name },
		),
		newFetcher(clusterWorkflowPlaneKind,
			func(ctx context.Context, _ string, limit int, cursor string) (*resourcePage[gen.ClusterWorkflowPlane], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ClusterWorkflowPlane](c.ListClusterWorkflowPlanes(ctx, &gen.ListClusterWorkflowPlanesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ClusterWorkflowPlane) string { return item.Metadata.Name },
		),
		newFetcher(clusterObservabilityPlaneKind,
			func(ctx context.Context, _ string, limit int, cursor string) (*resourcePage[gen.ClusterObservabilityPlane], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ClusterObservabilityPlane](c.ListClusterObservabilityPlanes(ctx, &gen.ListClusterObservabilityPlanesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ClusterObservabilityPlane) string { return item.Metadata.Name },
		),
		newFetcher(clusterAuthzRoleKind,
			func(ctx context.Context, _ string, limit int, cursor string) (*resourcePage[gen.ClusterAuthzRole], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ClusterAuthzRole](c.ListClusterRoles(ctx, &gen.ListClusterRolesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ClusterAuthzRole) string { return item.Metadata.Name },
		),
		newFetcher(clusterAuthzRoleBindingKind,
			func(ctx context.Context, _ string, limit int, cursor string) (*resourcePage[gen.ClusterAuthzRoleBinding], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ClusterAuthzRoleBinding](c.ListClusterRoleBindings(ctx, &gen.ListClusterRoleBindingsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ClusterAuthzRoleBinding) string { return item.Metadata.Name },
		),
	}
}

// getNamespacedFetchers declares the requested namespaced inventory.
func getNamespacedFetchers(c *gen.ClientWithResponses) []resourceFetcher {
	return []resourceFetcher{
		newFetcher(deploymentPipelineKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.DeploymentPipeline], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.DeploymentPipeline](c.ListDeploymentPipelines(ctx, namespace, &gen.ListDeploymentPipelinesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.DeploymentPipeline) string { return item.Metadata.Name },
		),
		newFetcher(environmentKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.Environment], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.Environment](c.ListEnvironments(ctx, namespace, &gen.ListEnvironmentsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.Environment) string { return item.Metadata.Name },
		),
		newFetcher(dataPlaneKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.DataPlane], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.DataPlane](c.ListDataPlanes(ctx, namespace, &gen.ListDataPlanesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.DataPlane) string { return item.Metadata.Name },
		),
		newFetcher(workflowPlaneKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.WorkflowPlane], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.WorkflowPlane](c.ListWorkflowPlanes(ctx, namespace, &gen.ListWorkflowPlanesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.WorkflowPlane) string { return item.Metadata.Name },
		),
		newFetcher(observabilityPlaneKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.ObservabilityPlane], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ObservabilityPlane](c.ListObservabilityPlanes(ctx, namespace, &gen.ListObservabilityPlanesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ObservabilityPlane) string { return item.Metadata.Name },
		),
		newFetcher(projectTypeKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.ProjectType], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ProjectType](c.ListProjectTypes(ctx, namespace, &gen.ListProjectTypesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ProjectType) string { return item.Metadata.Name },
		),
		newFetcher(componentTypeKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.ComponentType], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ComponentType](c.ListComponentTypes(ctx, namespace, &gen.ListComponentTypesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ComponentType) string { return item.Metadata.Name },
		),
		newFetcher(resourceTypeKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.ResourceType], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ResourceType](c.ListResourceTypes(ctx, namespace, &gen.ListResourceTypesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ResourceType) string { return item.Metadata.Name },
		),
		newFetcher(endpointTypeKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.EndpointType], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.EndpointType](c.ListEndpointTypes(ctx, namespace, &gen.ListEndpointTypesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.EndpointType) string { return item.Metadata.Name },
		),
		newFetcher(traitKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.Trait], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.Trait](c.ListTraits(ctx, namespace, &gen.ListTraitsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.Trait) string { return item.Metadata.Name },
		),
		newFetcher(workflowKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.Workflow], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.Workflow](c.ListWorkflows(ctx, namespace, &gen.ListWorkflowsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.Workflow) string { return item.Metadata.Name },
		),
		newFetcher(authzRoleKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.AuthzRole], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.AuthzRole](c.ListNamespaceRoles(ctx, namespace, &gen.ListNamespaceRolesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.AuthzRole) string { return item.Metadata.Name },
		),
		newFetcher(authzRoleBindingKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.AuthzRoleBinding], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.AuthzRoleBinding](c.ListNamespaceRoleBindings(ctx, namespace, &gen.ListNamespaceRoleBindingsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.AuthzRoleBinding) string { return item.Metadata.Name },
		),
		newFetcher(observabilityAlertsNotificationChannelKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.ObservabilityAlertsNotificationChannel], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ObservabilityAlertsNotificationChannel](c.ListObservabilityAlertsNotificationChannels(ctx, namespace, &gen.ListObservabilityAlertsNotificationChannelsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ObservabilityAlertsNotificationChannel) string { return item.Metadata.Name },
		),
		newFetcher(secretReferenceKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.SecretReference], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.SecretReference](c.ListSecretReferences(ctx, namespace, &gen.ListSecretReferencesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.SecretReference) string { return item.Metadata.Name },
		),
		newFetcher(projectKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.Project], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.Project](c.ListProjects(ctx, namespace, &gen.ListProjectsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.Project) string { return item.Metadata.Name },
		),
		newFetcher(projectReleaseBindingKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.ProjectReleaseBinding], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ProjectReleaseBinding](c.ListProjectReleaseBindings(ctx, namespace, &gen.ListProjectReleaseBindingsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ProjectReleaseBinding) string { return item.Metadata.Name },
		),
		newFetcher(componentKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.Component], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.Component](c.ListComponents(ctx, namespace, &gen.ListComponentsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.Component) string { return item.Metadata.Name },
		),
		newFetcher(workloadKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.Workload], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.Workload](c.ListWorkloads(ctx, namespace, &gen.ListWorkloadsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.Workload) string { return item.Metadata.Name },
		),
		newFetcher(releaseBindingKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.ReleaseBinding], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ReleaseBinding](c.ListReleaseBindings(ctx, namespace, &gen.ListReleaseBindingsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ReleaseBinding) string { return item.Metadata.Name },
		),
		newFetcher(endpointKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.Endpoint], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.Endpoint](c.ListEndpoints(ctx, namespace, &gen.ListEndpointsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.Endpoint) string { return item.Metadata.Name },
		),
		newFetcher(endpointReleaseBindingKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.EndpointReleaseBinding], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.EndpointReleaseBinding](c.ListEndpointReleaseBindings(ctx, namespace, &gen.ListEndpointReleaseBindingsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.EndpointReleaseBinding) string { return item.Metadata.Name },
		),
		newFetcher(resourceKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.ResourceInstance], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ResourceInstance](c.ListResources(ctx, namespace, &gen.ListResourcesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ResourceInstance) string { return item.Metadata.Name },
		),
		newFetcher(resourceReleaseBindingKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.ResourceReleaseBinding], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ResourceReleaseBinding](c.ListResourceReleaseBindings(ctx, namespace, &gen.ListResourceReleaseBindingsParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ResourceReleaseBinding) string { return item.Metadata.Name },
		),
	}
}

// getReleaseFetchers run after namespace configuration and bindings have been read.
func getReleaseFetchers(c *gen.ClientWithResponses, selection *releaseSelection) []resourceFetcher {
	return []resourceFetcher{
		newReleaseFetcher(projectReleaseKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.ProjectRelease], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ProjectRelease](c.ListProjectReleases(ctx, namespace, &gen.ListProjectReleasesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ProjectRelease) (gen.ObjectMeta, resourceOwner) {
				var owner resourceOwner
				if item.Spec != nil {
					owner.ProjectName = item.Spec.Owner.ProjectName
				}
				return item.Metadata, owner
			}, selection,
		),
		newReleaseFetcher(componentReleaseKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.ComponentRelease], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ComponentRelease](c.ListComponentReleases(ctx, namespace, &gen.ListComponentReleasesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ComponentRelease) (gen.ObjectMeta, resourceOwner) {
				var owner resourceOwner
				if item.Spec != nil {
					owner.ProjectName, owner.ComponentName = item.Spec.Owner.ProjectName, item.Spec.Owner.ComponentName
				}
				return item.Metadata, owner
			}, selection,
		),
		newReleaseFetcher(endpointReleaseKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.EndpointRelease], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.EndpointRelease](c.ListEndpointReleases(ctx, namespace, &gen.ListEndpointReleasesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.EndpointRelease) (gen.ObjectMeta, resourceOwner) {
				var owner resourceOwner
				if item.Spec != nil {
					owner.ProjectName, owner.EndpointName = item.Spec.Owner.ProjectName, item.Spec.Owner.EndpointName
				}
				return item.Metadata, owner
			}, selection,
		),
		newReleaseFetcher(resourceReleaseKind,
			func(ctx context.Context, namespace string, limit int, cursor string) (*resourcePage[gen.ResourceRelease], error) {
				pageLimit, pageCursor := getPageParams(limit, cursor)
				return decodePage[gen.ResourceRelease](c.ListResourceReleases(ctx, namespace, &gen.ListResourceReleasesParams{Limit: pageLimit, Cursor: pageCursor}))
			},
			func(item gen.ResourceRelease) (gen.ObjectMeta, resourceOwner) {
				var owner resourceOwner
				if item.Spec != nil {
					owner.ProjectName, owner.ResourceName = item.Spec.Owner.ProjectName, item.Spec.Owner.ResourceName
				}
				return item.Metadata, owner
			}, selection,
		),
	}
}
