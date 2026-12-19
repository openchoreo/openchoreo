// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package client

import (
	"context"
	"encoding/json"

	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
)

// Interface defines all API client methods used by occ commands.
// The concrete *Client type satisfies this interface.
type Interface interface {
	GetMetadata(ctx context.Context) (*gen.MetadataResponse, error)

	ListNamespaces(ctx context.Context, params *gen.ListNamespacesParams) (*gen.NamespaceList, error)
	GetNamespace(ctx context.Context, namespaceName string) (*gen.Namespace, error)
	DeleteNamespace(ctx context.Context, namespaceName string) error

	ListProjects(ctx context.Context, namespaceName string, params *gen.ListProjectsParams) (*gen.ProjectList, error)
	GetProject(ctx context.Context, namespaceName, projectName string) (*gen.Project, error)
	DeleteProject(ctx context.Context, namespaceName, projectName string) error
	GetProjectDeploymentPipeline(ctx context.Context, namespaceName, projectName string) (*gen.DeploymentPipeline, error)

	ListComponents(ctx context.Context, namespaceName, projectName string, params *gen.ListComponentsParams) (*gen.ComponentList, error)
	GetComponent(ctx context.Context, namespaceName, componentName string) (*gen.Component, error)
	DeleteComponent(ctx context.Context, namespaceName, componentName string) error

	ListEnvironments(ctx context.Context, namespaceName string, params *gen.ListEnvironmentsParams) (*gen.EnvironmentList, error)
	GetEnvironment(ctx context.Context, namespaceName, envName string) (*gen.Environment, error)
	DeleteEnvironment(ctx context.Context, namespaceName, envName string) error

	ListDataPlanes(ctx context.Context, namespaceName string, params *gen.ListDataPlanesParams) (*gen.DataPlaneList, error)
	GetDataPlane(ctx context.Context, namespaceName, dpName string) (*gen.DataPlane, error)
	DeleteDataPlane(ctx context.Context, namespaceName, dpName string) error

	ListClusterDataPlanes(ctx context.Context, params *gen.ListClusterDataPlanesParams) (*gen.ClusterDataPlaneList, error)
	GetClusterDataPlane(ctx context.Context, cdpName string) (*gen.ClusterDataPlane, error)
	DeleteClusterDataPlane(ctx context.Context, cdpName string) error

	ListWorkflowPlanes(ctx context.Context, namespaceName string, params *gen.ListWorkflowPlanesParams) (*gen.WorkflowPlaneList, error)
	GetWorkflowPlane(ctx context.Context, namespaceName, workflowPlaneName string) (*gen.WorkflowPlane, error)
	DeleteWorkflowPlane(ctx context.Context, namespaceName, workflowPlaneName string) error

	ListClusterWorkflowPlanes(ctx context.Context, params *gen.ListClusterWorkflowPlanesParams) (*gen.ClusterWorkflowPlaneList, error)
	GetClusterWorkflowPlane(ctx context.Context, clusterWorkflowPlaneName string) (*gen.ClusterWorkflowPlane, error)
	DeleteClusterWorkflowPlane(ctx context.Context, clusterWorkflowPlaneName string) error

	ListObservabilityPlanes(ctx context.Context, namespaceName string, params *gen.ListObservabilityPlanesParams) (*gen.ObservabilityPlaneList, error)
	GetObservabilityPlane(ctx context.Context, namespaceName, observabilityPlaneName string) (*gen.ObservabilityPlane, error)
	DeleteObservabilityPlane(ctx context.Context, namespaceName, observabilityPlaneName string) error

	ListClusterObservabilityPlanes(ctx context.Context, params *gen.ListClusterObservabilityPlanesParams) (*gen.ClusterObservabilityPlaneList, error)
	GetClusterObservabilityPlane(ctx context.Context, clusterObservabilityPlaneName string) (*gen.ClusterObservabilityPlane, error)
	DeleteClusterObservabilityPlane(ctx context.Context, clusterObservabilityPlaneName string) error

	ListComponentTypes(ctx context.Context, namespaceName string, params *gen.ListComponentTypesParams) (*gen.ComponentTypeList, error)
	GetComponentType(ctx context.Context, namespaceName, ctName string) (*gen.ComponentType, error)
	CreateComponentType(ctx context.Context, namespaceName string, ct gen.ComponentType) (*gen.ComponentType, error)
	UpdateComponentType(ctx context.Context, namespaceName, ctName string, ct gen.ComponentType) (*gen.ComponentType, error)
	DeleteComponentType(ctx context.Context, namespaceName, ctName string) error
	GetComponentTypeSchema(ctx context.Context, namespaceName, ctName string) (*json.RawMessage, error)

	ListClusterComponentTypes(ctx context.Context, params *gen.ListClusterComponentTypesParams) (*gen.ClusterComponentTypeList, error)
	GetClusterComponentType(ctx context.Context, cctName string) (*gen.ClusterComponentType, error)
	DeleteClusterComponentType(ctx context.Context, cctName string) error
	GetClusterComponentTypeSchema(ctx context.Context, cctName string) (*json.RawMessage, error)

	ListTraits(ctx context.Context, namespaceName string, params *gen.ListTraitsParams) (*gen.TraitList, error)
	GetTrait(ctx context.Context, namespaceName, traitName string) (*gen.Trait, error)
	CreateTrait(ctx context.Context, namespaceName string, t gen.Trait) (*gen.Trait, error)
	UpdateTrait(ctx context.Context, namespaceName, traitName string, t gen.Trait) (*gen.Trait, error)
	DeleteTrait(ctx context.Context, namespaceName, traitName string) error
	GetTraitSchema(ctx context.Context, namespaceName, traitName string) (*json.RawMessage, error)

	ListClusterTraits(ctx context.Context, params *gen.ListClusterTraitsParams) (*gen.ClusterTraitList, error)
	GetClusterTrait(ctx context.Context, clusterTraitName string) (*gen.ClusterTrait, error)
	DeleteClusterTrait(ctx context.Context, clusterTraitName string) error
	GetClusterTraitSchema(ctx context.Context, clusterTraitName string) (*json.RawMessage, error)

	ListWorkflows(ctx context.Context, namespaceName string, params *gen.ListWorkflowsParams) (*gen.WorkflowList, error)
	GetWorkflow(ctx context.Context, namespaceName, workflowName string) (*gen.Workflow, error)
	DeleteWorkflow(ctx context.Context, namespaceName, workflowName string) error
	GetWorkflowSchema(ctx context.Context, namespaceName, workflowName string) (*json.RawMessage, error)

	ListClusterWorkflows(ctx context.Context, params *gen.ListClusterWorkflowsParams) (*gen.ClusterWorkflowList, error)
	GetClusterWorkflow(ctx context.Context, clusterWorkflowName string) (*gen.ClusterWorkflow, error)
	DeleteClusterWorkflow(ctx context.Context, clusterWorkflowName string) error
	GetClusterWorkflowSchema(ctx context.Context, clusterWorkflowName string) (*json.RawMessage, error)

	ListWorkflowRuns(ctx context.Context, namespaceName string, params *gen.ListWorkflowRunsParams) (*gen.WorkflowRunList, error)
	GetWorkflowRun(ctx context.Context, namespaceName, runName string) (*gen.WorkflowRun, error)
	CreateWorkflowRun(ctx context.Context, namespace string, body gen.CreateWorkflowRunJSONRequestBody) (*gen.WorkflowRun, error)
	GetWorkflowRunStatus(ctx context.Context, namespaceName, runName string) (*gen.WorkflowRunStatusResponse, error)
	GetWorkflowRunLogs(ctx context.Context, namespaceName, runName string, params *gen.GetWorkflowRunLogsParams) ([]gen.WorkflowRunLogEntry, error)

	ListComponentReleases(ctx context.Context, namespaceName string, params *gen.ListComponentReleasesParams) (*gen.ComponentReleaseList, error)
	GetComponentRelease(ctx context.Context, namespaceName, componentReleaseName string) (*gen.ComponentRelease, error)
	CreateComponentRelease(ctx context.Context, namespaceName string, cr gen.ComponentRelease) (*gen.ComponentRelease, error)
	DeleteComponentRelease(ctx context.Context, namespaceName, componentReleaseName string) error
	GenerateRelease(ctx context.Context, namespaceName, componentName string, req gen.GenerateReleaseRequest) (*gen.ComponentRelease, error)
	CreateComponentWorkflowRun(ctx context.Context, namespaceName, componentName string, req gen.CreateComponentWorkflowRunRequest) (*gen.WorkflowRun, error)
	ListComponentReleaseLines(ctx context.Context, namespaceName, componentName string, params *gen.ListComponentReleaseLinesParams) (*gen.ReleaseLineList, error)
	GetComponentReleaseLine(ctx context.Context, namespaceName, componentName, releaseLineName string) (*gen.ReleaseLine, error)
	DeleteComponentReleaseLine(ctx context.Context, namespaceName, componentName, releaseLineName string) error

	ListReleaseBindings(ctx context.Context, namespaceName string, params *gen.ListReleaseBindingsParams) (*gen.ReleaseBindingList, error)
	GetReleaseBinding(ctx context.Context, namespaceName, releaseBindingName string) (*gen.ReleaseBinding, error)
	GetReleaseBindingResourceTree(ctx context.Context, namespaceName, releaseBindingName string) (*gen.K8sResourceTreeResponse, error)
	ListReleaseBindingRevisions(ctx context.Context, namespaceName string, params *gen.ListReleaseBindingRevisionsParams) (*gen.ReleaseBindingRevisionList, error)
	RollbackReleaseBinding(ctx context.Context, namespaceName, releaseBindingName string, req gen.RollbackRequest) (*gen.RollbackResponse, error)
	DeleteReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string, params *gen.DeleteReleaseBindingRevisionParams) (*gen.DeleteBindingRevisionResponse, error)
	CreateReleaseBinding(ctx context.Context, namespaceName string, req gen.ReleaseBinding) (*gen.ReleaseBinding, error)
	UpdateReleaseBinding(ctx context.Context, namespaceName, bindingName string, req gen.ReleaseBinding) (*gen.ReleaseBinding, error)
	DeleteReleaseBinding(ctx context.Context, namespaceName, releaseBindingName string) error

	ListResourceTypes(ctx context.Context, namespaceName string, params *gen.ListResourceTypesParams) (*gen.ResourceTypeList, error)
	GetResourceType(ctx context.Context, namespaceName, rtName string) (*gen.ResourceType, error)
	CreateResourceType(ctx context.Context, namespaceName string, rt gen.ResourceType) (*gen.ResourceType, error)
	UpdateResourceType(ctx context.Context, namespaceName, rtName string, rt gen.ResourceType) (*gen.ResourceType, error)
	DeleteResourceType(ctx context.Context, namespaceName, rtName string) error
	GetResourceTypeSchema(ctx context.Context, namespaceName, rtName string) (*json.RawMessage, error)

	ListClusterResourceTypes(ctx context.Context, params *gen.ListClusterResourceTypesParams) (*gen.ClusterResourceTypeList, error)
	GetClusterResourceType(ctx context.Context, crtName string) (*gen.ClusterResourceType, error)
	CreateClusterResourceType(ctx context.Context, crt gen.ClusterResourceType) (*gen.ClusterResourceType, error)
	UpdateClusterResourceType(ctx context.Context, crtName string, crt gen.ClusterResourceType) (*gen.ClusterResourceType, error)
	DeleteClusterResourceType(ctx context.Context, crtName string) error
	GetClusterResourceTypeSchema(ctx context.Context, crtName string) (*json.RawMessage, error)

	ListProjectTypes(ctx context.Context, namespaceName string, params *gen.ListProjectTypesParams) (*gen.ProjectTypeList, error)
	GetProjectType(ctx context.Context, namespaceName, ptName string) (*gen.ProjectType, error)
	CreateProjectType(ctx context.Context, namespaceName string, pt gen.ProjectType) (*gen.ProjectType, error)
	UpdateProjectType(ctx context.Context, namespaceName, ptName string, pt gen.ProjectType) (*gen.ProjectType, error)
	DeleteProjectType(ctx context.Context, namespaceName, ptName string) error
	GetProjectTypeSchema(ctx context.Context, namespaceName, ptName string) (*json.RawMessage, error)

	ListClusterProjectTypes(ctx context.Context, params *gen.ListClusterProjectTypesParams) (*gen.ClusterProjectTypeList, error)
	GetClusterProjectType(ctx context.Context, cptName string) (*gen.ClusterProjectType, error)
	CreateClusterProjectType(ctx context.Context, cpt gen.ClusterProjectType) (*gen.ClusterProjectType, error)
	UpdateClusterProjectType(ctx context.Context, cptName string, cpt gen.ClusterProjectType) (*gen.ClusterProjectType, error)
	DeleteClusterProjectType(ctx context.Context, cptName string) error
	GetClusterProjectTypeSchema(ctx context.Context, cptName string) (*json.RawMessage, error)

	ListProjectReleases(ctx context.Context, namespaceName string, params *gen.ListProjectReleasesParams) (*gen.ProjectReleaseList, error)
	GetProjectRelease(ctx context.Context, namespaceName, projectReleaseName string) (*gen.ProjectRelease, error)
	CreateProjectRelease(ctx context.Context, namespaceName string, pr gen.ProjectRelease) (*gen.ProjectRelease, error)
	DeleteProjectRelease(ctx context.Context, namespaceName, projectReleaseName string) error

	ListProjectReleaseBindings(ctx context.Context, namespaceName string, params *gen.ListProjectReleaseBindingsParams) (*gen.ProjectReleaseBindingList, error)
	GetProjectReleaseBinding(ctx context.Context, namespaceName, bindingName string) (*gen.ProjectReleaseBinding, error)
	ListProjectReleaseBindingRevisions(ctx context.Context, namespaceName string, params *gen.ListProjectReleaseBindingRevisionsParams) (*gen.ProjectReleaseBindingRevisionList, error)
	RollbackProjectReleaseBinding(ctx context.Context, namespaceName, bindingName string, req gen.RollbackRequest) (*gen.RollbackResponse, error)
	DeleteProjectReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string, params *gen.DeleteProjectReleaseBindingRevisionParams) (*gen.DeleteBindingRevisionResponse, error)
	CreateProjectReleaseBinding(ctx context.Context, namespaceName string, prb gen.ProjectReleaseBinding) (*gen.ProjectReleaseBinding, error)
	UpdateProjectReleaseBinding(ctx context.Context, namespaceName, bindingName string, prb gen.ProjectReleaseBinding) (*gen.ProjectReleaseBinding, error)
	DeleteProjectReleaseBinding(ctx context.Context, namespaceName, bindingName string) error

	ListResources(ctx context.Context, namespaceName string, params *gen.ListResourcesParams) (*gen.ResourceInstanceList, error)
	GetResource(ctx context.Context, namespaceName, resourceName string) (*gen.ResourceInstance, error)
	CreateResource(ctx context.Context, namespaceName string, r gen.ResourceInstance) (*gen.ResourceInstance, error)
	UpdateResource(ctx context.Context, namespaceName, resourceName string, r gen.ResourceInstance) (*gen.ResourceInstance, error)
	DeleteResource(ctx context.Context, namespaceName, resourceName string) error

	ListResourceReleases(ctx context.Context, namespaceName string, params *gen.ListResourceReleasesParams) (*gen.ResourceReleaseList, error)
	GetResourceRelease(ctx context.Context, namespaceName, resourceReleaseName string) (*gen.ResourceRelease, error)
	CreateResourceRelease(ctx context.Context, namespaceName string, rr gen.ResourceRelease) (*gen.ResourceRelease, error)
	DeleteResourceRelease(ctx context.Context, namespaceName, resourceReleaseName string) error

	ListResourceReleaseBindings(ctx context.Context, namespaceName string, params *gen.ListResourceReleaseBindingsParams) (*gen.ResourceReleaseBindingList, error)
	GetResourceReleaseBinding(ctx context.Context, namespaceName, bindingName string) (*gen.ResourceReleaseBinding, error)
	ListResourceReleaseBindingRevisions(ctx context.Context, namespaceName string, params *gen.ListResourceReleaseBindingRevisionsParams) (*gen.ResourceReleaseBindingRevisionList, error)
	RollbackResourceReleaseBinding(ctx context.Context, namespaceName, bindingName string, req gen.RollbackRequest) (*gen.RollbackResponse, error)
	DeleteResourceReleaseBindingRevision(ctx context.Context, namespaceName, revisionName string, params *gen.DeleteResourceReleaseBindingRevisionParams) (*gen.DeleteBindingRevisionResponse, error)
	CreateResourceReleaseBinding(ctx context.Context, namespaceName string, rrb gen.ResourceReleaseBinding) (*gen.ResourceReleaseBinding, error)
	UpdateResourceReleaseBinding(ctx context.Context, namespaceName, bindingName string, rrb gen.ResourceReleaseBinding) (*gen.ResourceReleaseBinding, error)
	DeleteResourceReleaseBinding(ctx context.Context, namespaceName, bindingName string) error

	ListEndpointTypes(ctx context.Context, namespaceName string, params *gen.ListEndpointTypesParams) (*gen.EndpointTypeList, error)
	GetEndpointType(ctx context.Context, namespaceName, etName string) (*gen.EndpointType, error)
	CreateEndpointType(ctx context.Context, namespaceName string, et gen.EndpointType) (*gen.EndpointType, error)
	UpdateEndpointType(ctx context.Context, namespaceName, etName string, et gen.EndpointType) (*gen.EndpointType, error)
	DeleteEndpointType(ctx context.Context, namespaceName, etName string) error
	GetEndpointTypeSchema(ctx context.Context, namespaceName, etName string) (*json.RawMessage, error)

	ListClusterEndpointTypes(ctx context.Context, params *gen.ListClusterEndpointTypesParams) (*gen.ClusterEndpointTypeList, error)
	GetClusterEndpointType(ctx context.Context, cetName string) (*gen.ClusterEndpointType, error)
	CreateClusterEndpointType(ctx context.Context, cet gen.ClusterEndpointType) (*gen.ClusterEndpointType, error)
	UpdateClusterEndpointType(ctx context.Context, cetName string, cet gen.ClusterEndpointType) (*gen.ClusterEndpointType, error)
	DeleteClusterEndpointType(ctx context.Context, cetName string) error
	GetClusterEndpointTypeSchema(ctx context.Context, cetName string) (*json.RawMessage, error)

	ListEndpoints(ctx context.Context, namespaceName string, params *gen.ListEndpointsParams) (*gen.EndpointList, error)
	GetEndpoint(ctx context.Context, namespaceName, endpointName string) (*gen.Endpoint, error)
	CreateEndpoint(ctx context.Context, namespaceName string, e gen.Endpoint) (*gen.Endpoint, error)
	UpdateEndpoint(ctx context.Context, namespaceName, endpointName string, e gen.Endpoint) (*gen.Endpoint, error)
	DeleteEndpoint(ctx context.Context, namespaceName, endpointName string) error

	ListEndpointReleases(ctx context.Context, namespaceName string, params *gen.ListEndpointReleasesParams) (*gen.EndpointReleaseList, error)
	GetEndpointRelease(ctx context.Context, namespaceName, endpointReleaseName string) (*gen.EndpointRelease, error)
	DeleteEndpointRelease(ctx context.Context, namespaceName, endpointReleaseName string) error

	ListEndpointReleaseBindings(ctx context.Context, namespaceName string, params *gen.ListEndpointReleaseBindingsParams) (*gen.EndpointReleaseBindingList, error)
	GetEndpointReleaseBinding(ctx context.Context, namespaceName, bindingName string) (*gen.EndpointReleaseBinding, error)
	CreateEndpointReleaseBinding(ctx context.Context, namespaceName string, erb gen.EndpointReleaseBinding) (*gen.EndpointReleaseBinding, error)
	UpdateEndpointReleaseBinding(ctx context.Context, namespaceName, bindingName string, erb gen.EndpointReleaseBinding) (*gen.EndpointReleaseBinding, error)
	DeleteEndpointReleaseBinding(ctx context.Context, namespaceName, bindingName string) error

	ListDeploymentPipelines(ctx context.Context, namespaceName string, params *gen.ListDeploymentPipelinesParams) (*gen.DeploymentPipelineList, error)
	GetDeploymentPipeline(ctx context.Context, namespaceName, deploymentPipelineName string) (*gen.DeploymentPipeline, error)
	DeleteDeploymentPipeline(ctx context.Context, namespaceName, deploymentPipelineName string) error

	ListSecretReferences(ctx context.Context, namespaceName string, params *gen.ListSecretReferencesParams) (*gen.SecretReferenceList, error)
	GetSecretReference(ctx context.Context, namespaceName, secretReferenceName string) (*gen.SecretReference, error)
	DeleteSecretReference(ctx context.Context, namespaceName, secretReferenceName string) error

	ListSecrets(ctx context.Context, namespaceName string, params *gen.ListSecretsParams) (*gen.ListSecretsResponse, error)
	GetSecret(ctx context.Context, namespaceName, secretName string) (*gen.Secret, error)
	CreateSecret(ctx context.Context, namespaceName string, req gen.CreateSecretRequest) (*gen.Secret, error)
	UpdateSecret(ctx context.Context, namespaceName, secretName string, req gen.UpdateSecretRequest) (*gen.Secret, error)
	DeleteSecret(ctx context.Context, namespaceName, secretName string) error

	ListWorkloads(ctx context.Context, namespaceName string, params *gen.ListWorkloadsParams) (*gen.WorkloadList, error)
	GetWorkload(ctx context.Context, namespaceName, workloadName string) (*gen.Workload, error)
	DeleteWorkload(ctx context.Context, namespaceName, workloadName string) error

	ListObservabilityAlertsNotificationChannels(ctx context.Context, namespaceName string, params *gen.ListObservabilityAlertsNotificationChannelsParams) (*gen.ObservabilityAlertsNotificationChannelList, error)
	GetObservabilityAlertsNotificationChannel(ctx context.Context, namespaceName, channelName string) (*gen.ObservabilityAlertsNotificationChannel, error)
	DeleteObservabilityAlertsNotificationChannel(ctx context.Context, namespaceName, channelName string) error

	ListClusterRoles(ctx context.Context, params *gen.ListClusterRolesParams) (*gen.ClusterAuthzRoleList, error)
	GetClusterRole(ctx context.Context, name string) (*gen.ClusterAuthzRole, error)
	DeleteClusterRole(ctx context.Context, name string) error

	ListClusterRoleBindings(ctx context.Context, params *gen.ListClusterRoleBindingsParams) (*gen.ClusterAuthzRoleBindingList, error)
	GetClusterRoleBinding(ctx context.Context, name string) (*gen.ClusterAuthzRoleBinding, error)
	DeleteClusterRoleBinding(ctx context.Context, name string) error

	ListNamespaceRoles(ctx context.Context, namespaceName string, params *gen.ListNamespaceRolesParams) (*gen.AuthzRoleList, error)
	GetNamespaceRole(ctx context.Context, namespaceName, name string) (*gen.AuthzRole, error)
	DeleteNamespaceRole(ctx context.Context, namespaceName, name string) error

	ListNamespaceRoleBindings(ctx context.Context, namespaceName string, params *gen.ListNamespaceRoleBindingsParams) (*gen.AuthzRoleBindingList, error)
	GetNamespaceRoleBinding(ctx context.Context, namespaceName, name string) (*gen.AuthzRoleBinding, error)
	DeleteNamespaceRoleBinding(ctx context.Context, namespaceName, name string) error
}

// compile-time check that *Client satisfies Interface.
var _ Interface = (*Client)(nil)

// NewClientFunc is a factory function that creates a new API client.
// Commands receive this at construction time instead of calling NewClient() directly.
type NewClientFunc func() (Interface, error)
