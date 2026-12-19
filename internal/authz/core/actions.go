// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"sort"
	"strings"
)

// ActionScope represents the resource hierarchy level at which an action is evaluated.
type ActionScope string

const (
	// ScopeCluster indicates the action is evaluated at the cluster level (no hierarchy).
	ScopeCluster ActionScope = "cluster"
	// ScopeNamespace indicates the action is evaluated at the namespace level.
	ScopeNamespace ActionScope = "namespace"
	// ScopeProject indicates the action is evaluated at the project level.
	ScopeProject ActionScope = "project"
	// ScopeComponent indicates the action is evaluated at the component level.
	ScopeComponent ActionScope = "component"
	// ScopeResource indicates the action is evaluated at the resource level.
	// Resource is a sibling sub-scope under Project, parallel to Component.
	ScopeResource ActionScope = "resource"
)

// Action name constants for use in authorization checks.
const (
	// Namespace actions
	ActionCreateNamespace = "namespace:create"
	ActionViewNamespace   = "namespace:view"
	ActionUpdateNamespace = "namespace:update"
	ActionDeleteNamespace = "namespace:delete"

	// Project actions
	ActionCreateProject = "project:create"
	ActionViewProject   = "project:view"
	ActionUpdateProject = "project:update"
	ActionDeleteProject = "project:delete"

	// Component actions
	ActionCreateComponent  = "component:create"
	ActionViewComponent    = "component:view"
	ActionUpdateComponent  = "component:update"
	ActionDeleteComponent  = "component:delete"
	ActionExecComponent    = "component:exec"
	ActionConnectComponent = "component:connect"

	// Resource actions
	ActionCreateResource  = "resource:create"
	ActionViewResource    = "resource:view"
	ActionUpdateResource  = "resource:update"
	ActionDeleteResource  = "resource:delete"
	ActionConnectResource = "resource:connect"
	// ActionReadResourceSecrets authorizes reading the VALUES of a resource's
	// secret-backed outputs, as `occ remote` does to populate a local process. It is
	// deliberately separate from ActionConnectResource: a tunnel to a database and the
	// database's password are different grants, and an installation must be able to
	// give one without the other.
	ActionReadResourceSecrets = "resource:read-secrets"

	// ComponentRelease actions
	ActionCreateComponentRelease = "componentrelease:create"
	ActionViewComponentRelease   = "componentrelease:view"
	ActionDeleteComponentRelease = "componentrelease:delete"

	// ResourceRelease actions
	ActionCreateResourceRelease = "resourcerelease:create"
	ActionViewResourceRelease   = "resourcerelease:view"
	ActionDeleteResourceRelease = "resourcerelease:delete"

	// ProjectRelease actions
	ActionCreateProjectRelease = "projectrelease:create"
	ActionViewProjectRelease   = "projectrelease:view"
	ActionDeleteProjectRelease = "projectrelease:delete"

	// ProjectReleaseBinding actions
	ActionCreateProjectReleaseBinding = "projectreleasebinding:create"
	ActionViewProjectReleaseBinding   = "projectreleasebinding:view"
	ActionUpdateProjectReleaseBinding = "projectreleasebinding:update"
	ActionDeleteProjectReleaseBinding = "projectreleasebinding:delete"
	// ActionRollbackProjectReleaseBinding restores the spec of an earlier
	// ProjectReleaseBindingRevision.
	ActionRollbackProjectReleaseBinding = "projectreleasebinding:rollback"
	// ActionDeleteProjectReleaseBindingRevision deletes one inactive
	// ProjectReleaseBindingRevision from a binding's history.
	ActionDeleteProjectReleaseBindingRevision = "projectreleasebinding:delete-revision"

	// ReleaseLine actions
	ActionCreateReleaseLine = "releaseline:create"
	ActionViewReleaseLine   = "releaseline:view"
	ActionUpdateReleaseLine = "releaseline:update"
	ActionDeleteReleaseLine = "releaseline:delete"

	// ReleaseBinding actions
	ActionCreateReleaseBinding = "releasebinding:create"
	ActionViewReleaseBinding   = "releasebinding:view"
	ActionUpdateReleaseBinding = "releasebinding:update"
	ActionDeleteReleaseBinding = "releasebinding:delete"
	// ActionRollbackReleaseBinding restores the spec of an earlier ReleaseBindingRevision.
	// It is separate from update so a role can roll back without writing arbitrary specs.
	ActionRollbackReleaseBinding = "releasebinding:rollback"
	// ActionDeleteReleaseBindingRevision deletes one inactive ReleaseBindingRevision
	// from a binding's history. It is separate from delete, which removes the binding.
	ActionDeleteReleaseBindingRevision = "releasebinding:delete-revision"

	// ResourceReleaseBinding actions
	ActionCreateResourceReleaseBinding = "resourcereleasebinding:create"
	ActionViewResourceReleaseBinding   = "resourcereleasebinding:view"
	ActionUpdateResourceReleaseBinding = "resourcereleasebinding:update"
	ActionDeleteResourceReleaseBinding = "resourcereleasebinding:delete"
	// ActionRollbackResourceReleaseBinding restores the spec of an earlier
	// ResourceReleaseBindingRevision.
	ActionRollbackResourceReleaseBinding = "resourcereleasebinding:rollback"
	// ActionDeleteResourceReleaseBindingRevision deletes one inactive
	// ResourceReleaseBindingRevision from a binding's history.
	ActionDeleteResourceReleaseBindingRevision = "resourcereleasebinding:delete-revision"

	// Endpoint actions
	ActionCreateEndpoint = "endpoint:create"
	ActionViewEndpoint   = "endpoint:view"
	ActionUpdateEndpoint = "endpoint:update"
	ActionDeleteEndpoint = "endpoint:delete"

	// EndpointRelease actions
	ActionViewEndpointRelease   = "endpointrelease:view"
	ActionDeleteEndpointRelease = "endpointrelease:delete"

	// EndpointReleaseBinding actions
	ActionCreateEndpointReleaseBinding = "endpointreleasebinding:create"
	ActionViewEndpointReleaseBinding   = "endpointreleasebinding:view"
	ActionUpdateEndpointReleaseBinding = "endpointreleasebinding:update"
	ActionDeleteEndpointReleaseBinding = "endpointreleasebinding:delete"

	// ComponentType actions
	ActionCreateComponentType = "componenttype:create"
	ActionViewComponentType   = "componenttype:view"
	ActionUpdateComponentType = "componenttype:update"
	ActionDeleteComponentType = "componenttype:delete"

	// ResourceType actions
	ActionCreateResourceType = "resourcetype:create"
	ActionViewResourceType   = "resourcetype:view"
	ActionUpdateResourceType = "resourcetype:update"
	ActionDeleteResourceType = "resourcetype:delete"

	// EndpointType actions
	ActionCreateEndpointType = "endpointtype:create"
	ActionViewEndpointType   = "endpointtype:view"
	ActionUpdateEndpointType = "endpointtype:update"
	ActionDeleteEndpointType = "endpointtype:delete"

	// ProjectType actions
	ActionCreateProjectType = "projecttype:create"
	ActionViewProjectType   = "projecttype:view"
	ActionUpdateProjectType = "projecttype:update"
	ActionDeleteProjectType = "projecttype:delete"

	// Workflow actions
	ActionCreateWorkflow = "workflow:create"
	ActionViewWorkflow   = "workflow:view"
	ActionUpdateWorkflow = "workflow:update"
	ActionDeleteWorkflow = "workflow:delete"

	// WorkflowRun actions
	ActionCreateWorkflowRun = "workflowrun:create"
	ActionViewWorkflowRun   = "workflowrun:view"
	ActionUpdateWorkflowRun = "workflowrun:update"
	ActionDeleteWorkflowRun = "workflowrun:delete"

	// Trait actions
	ActionCreateTrait = "trait:create"
	ActionViewTrait   = "trait:view"
	ActionUpdateTrait = "trait:update"
	ActionDeleteTrait = "trait:delete"

	// Environment actions
	ActionCreateEnvironment = "environment:create"
	ActionViewEnvironment   = "environment:view"
	ActionUpdateEnvironment = "environment:update"
	ActionDeleteEnvironment = "environment:delete"

	// DataPlane actions
	ActionCreateDataPlane = "dataplane:create"
	ActionViewDataPlane   = "dataplane:view"
	ActionUpdateDataPlane = "dataplane:update"
	ActionDeleteDataPlane = "dataplane:delete"

	// WorkflowPlane actions
	ActionCreateWorkflowPlane = "workflowplane:create"
	ActionViewWorkflowPlane   = "workflowplane:view"
	ActionUpdateWorkflowPlane = "workflowplane:update"
	ActionDeleteWorkflowPlane = "workflowplane:delete"

	// ObservabilityPlane actions
	ActionCreateObservabilityPlane = "observabilityplane:create"
	ActionViewObservabilityPlane   = "observabilityplane:view"
	ActionUpdateObservabilityPlane = "observabilityplane:update"
	ActionDeleteObservabilityPlane = "observabilityplane:delete"

	// ClusterComponentType actions
	ActionCreateClusterComponentType = "clustercomponenttype:create"
	ActionViewClusterComponentType   = "clustercomponenttype:view"
	ActionUpdateClusterComponentType = "clustercomponenttype:update"
	ActionDeleteClusterComponentType = "clustercomponenttype:delete"

	// ClusterResourceType actions
	ActionCreateClusterResourceType = "clusterresourcetype:create"
	ActionViewClusterResourceType   = "clusterresourcetype:view"
	ActionUpdateClusterResourceType = "clusterresourcetype:update"
	ActionDeleteClusterResourceType = "clusterresourcetype:delete"

	// ClusterEndpointType actions
	ActionCreateClusterEndpointType = "clusterendpointtype:create"
	ActionViewClusterEndpointType   = "clusterendpointtype:view"
	ActionUpdateClusterEndpointType = "clusterendpointtype:update"
	ActionDeleteClusterEndpointType = "clusterendpointtype:delete"

	// ClusterProjectType actions
	ActionCreateClusterProjectType = "clusterprojecttype:create"
	ActionViewClusterProjectType   = "clusterprojecttype:view"
	ActionUpdateClusterProjectType = "clusterprojecttype:update"
	ActionDeleteClusterProjectType = "clusterprojecttype:delete"

	// ClusterTrait actions
	ActionCreateClusterTrait = "clustertrait:create"
	ActionViewClusterTrait   = "clustertrait:view"
	ActionUpdateClusterTrait = "clustertrait:update"
	ActionDeleteClusterTrait = "clustertrait:delete"

	// ClusterWorkflow actions
	ActionCreateClusterWorkflow = "clusterworkflow:create"
	ActionViewClusterWorkflow   = "clusterworkflow:view"
	ActionUpdateClusterWorkflow = "clusterworkflow:update"
	ActionDeleteClusterWorkflow = "clusterworkflow:delete"

	// ClusterDataPlane actions
	ActionCreateClusterDataPlane = "clusterdataplane:create"
	ActionViewClusterDataPlane   = "clusterdataplane:view"
	ActionUpdateClusterDataPlane = "clusterdataplane:update"
	ActionDeleteClusterDataPlane = "clusterdataplane:delete"

	// ClusterWorkflowPlane actions
	ActionCreateClusterWorkflowPlane = "clusterworkflowplane:create"
	ActionViewClusterWorkflowPlane   = "clusterworkflowplane:view"
	ActionUpdateClusterWorkflowPlane = "clusterworkflowplane:update"
	ActionDeleteClusterWorkflowPlane = "clusterworkflowplane:delete"

	// ClusterObservabilityPlane actions
	ActionCreateClusterObservabilityPlane = "clusterobservabilityplane:create"
	ActionViewClusterObservabilityPlane   = "clusterobservabilityplane:view"
	ActionUpdateClusterObservabilityPlane = "clusterobservabilityplane:update"
	ActionDeleteClusterObservabilityPlane = "clusterobservabilityplane:delete"

	// DeploymentPipeline actions
	ActionCreateDeploymentPipeline = "deploymentpipeline:create"
	ActionViewDeploymentPipeline   = "deploymentpipeline:view"
	ActionUpdateDeploymentPipeline = "deploymentpipeline:update"
	ActionDeleteDeploymentPipeline = "deploymentpipeline:delete"

	// ObservabilityAlertsNotificationChannel actions
	ActionCreateObservabilityAlertsNotificationChannel = "observabilityalertsnotificationchannel:create"
	ActionViewObservabilityAlertsNotificationChannel   = "observabilityalertsnotificationchannel:view"
	ActionUpdateObservabilityAlertsNotificationChannel = "observabilityalertsnotificationchannel:update"
	ActionDeleteObservabilityAlertsNotificationChannel = "observabilityalertsnotificationchannel:delete"

	// SecretReference actions
	ActionCreateSecretReference = "secretreference:create"
	ActionViewSecretReference   = "secretreference:view"
	ActionUpdateSecretReference = "secretreference:update"
	ActionDeleteSecretReference = "secretreference:delete"

	// Secret actions
	ActionCreateSecret = "secret:create"
	ActionViewSecret   = "secret:view"
	ActionUpdateSecret = "secret:update"
	ActionDeleteSecret = "secret:delete"

	// Workload actions
	ActionCreateWorkload = "workload:create"
	ActionViewWorkload   = "workload:view"
	ActionUpdateWorkload = "workload:update"
	ActionDeleteWorkload = "workload:delete"

	// ClusterAuthzRole actions
	ActionCreateClusterAuthzRole = "clusterauthzrole:create"
	ActionViewClusterAuthzRole   = "clusterauthzrole:view"
	ActionUpdateClusterAuthzRole = "clusterauthzrole:update"
	ActionDeleteClusterAuthzRole = "clusterauthzrole:delete"

	// AuthzRole actions
	ActionCreateAuthzRole = "authzrole:create"
	ActionViewAuthzRole   = "authzrole:view"
	ActionUpdateAuthzRole = "authzrole:update"
	ActionDeleteAuthzRole = "authzrole:delete"

	// ClusterAuthzRoleBinding actions
	ActionCreateClusterAuthzRoleBinding = "clusterauthzrolebinding:create"
	ActionViewClusterAuthzRoleBinding   = "clusterauthzrolebinding:view"
	ActionUpdateClusterAuthzRoleBinding = "clusterauthzrolebinding:update"
	ActionDeleteClusterAuthzRoleBinding = "clusterauthzrolebinding:delete"

	// AuthzRoleBinding actions
	ActionCreateAuthzRoleBinding = "authzrolebinding:create"
	ActionViewAuthzRoleBinding   = "authzrolebinding:view"
	ActionUpdateAuthzRoleBinding = "authzrolebinding:update"
	ActionDeleteAuthzRoleBinding = "authzrolebinding:delete"

	// Logs actions
	ActionViewLogs = "logs:view"

	// Platform logs actions
	// Cluster-scoped: reads every log the observability plane holds, user workload logs
	// included, with no ownership check. Operator-scoped by design.
	//
	// Named by surface rather than by scope, like the other log actions. logs:view is
	// expected to split into componentlogs:view and workflowrunlogs:view in a follow-up.
	ActionViewPlatformLogs = "platformlogs:view"

	// Audit logs actions
	// Cluster-scoped: the trail records activity across every team, so reading it is a
	// privilege in its own right rather than something a broad observability grant
	// carries. A tenancy filter in a query narrows the result and never widens this.
	//
	// Gates both audit reads — the records and the filter values a picker over them is
	// built from. The second enumerates actors, resource names and source addresses, so
	// gating only the first would leave a read-around.
	ActionViewAuditLogs = "auditlogs:view"

	// Events actions
	ActionViewEvents = "events:view"

	// Wirelogs actions
	ActionViewWirelogs = "wirelogs:view"

	// Metrics actions
	ActionViewMetrics = "metrics:view"

	// Traces actions
	ActionViewTraces = "traces:view"
	// Cluster-scoped: runs a read-only query, in the tracing backend's own query
	// language, over every trace the observability plane holds, with no ownership
	// check. Operator-scoped by design, like platformlogs:view.
	ActionRawQueryTraces = "traces:rawquery"

	// Alerts actions
	ActionViewAlerts = "alerts:view"

	// Incidents actions
	ActionViewIncidents   = "incidents:view"
	ActionUpdateIncidents = "incidents:update"

	// RCA Report actions
	ActionViewRCAReport   = "rcareport:view"
	ActionUpdateRCAReport = "rcareport:update"

	// FinOps Report actions
	ActionViewFinOpsReport   = "finopsreport:view"
	ActionUpdateFinOpsReport = "finopsreport:update"

	// FinOps cost insights actions
	ActionViewFinOps = "finops:view"

	// Delivery insights (DORA metrics) actions
	ActionViewDeliveryInsights = "deliveryinsights:view"

	// Scorecards actions
	ActionViewScorecards   = "scorecards:view"
	ActionManageScorecards = "scorecards:manage"

	// PortalAssistant actions
	ActionInvokePortalAssistant = "portal-assistant:invoke"
)

// Action represents a system action with metadata
type Action struct {
	Name string
	// LowestScope indicates the lowest resource hierarchy level at which this action is evaluated
	LowestScope ActionScope
	// IsInternal indicates if the action is internal (not publicly visible)
	IsInternal bool
	// Conditions holds the ABAC attributes available for CEL condition expressions on this action
	Conditions []AttributeSpec
}

// systemActions defines all available actions in the system
var systemActions = []Action{
	// Namespace
	{Name: ActionCreateNamespace, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionViewNamespace, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateNamespace, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteNamespace, LowestScope: ScopeNamespace, IsInternal: false},

	// Project
	{Name: ActionCreateProject, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionViewProject, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionUpdateProject, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionDeleteProject, LowestScope: ScopeProject, IsInternal: false},

	// Component
	{Name: ActionCreateComponent, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionViewComponent, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionUpdateComponent, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionDeleteComponent, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionExecComponent, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionConnectComponent, LowestScope: ScopeComponent, IsInternal: false},

	// Resource
	{Name: ActionCreateResource, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionViewResource, LowestScope: ScopeResource, IsInternal: false},
	{Name: ActionUpdateResource, LowestScope: ScopeResource, IsInternal: false},
	{Name: ActionDeleteResource, LowestScope: ScopeResource, IsInternal: false},
	{Name: ActionConnectResource, LowestScope: ScopeResource, IsInternal: false},
	{Name: ActionReadResourceSecrets, LowestScope: ScopeResource, IsInternal: false},

	// ComponentRelease
	{Name: ActionViewComponentRelease, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionCreateComponentRelease, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionDeleteComponentRelease, LowestScope: ScopeComponent, IsInternal: false},

	// ResourceRelease
	{Name: ActionViewResourceRelease, LowestScope: ScopeResource, IsInternal: false},
	{Name: ActionCreateResourceRelease, LowestScope: ScopeResource, IsInternal: false},
	{Name: ActionDeleteResourceRelease, LowestScope: ScopeResource, IsInternal: false},

	// ProjectRelease
	{Name: ActionViewProjectRelease, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionCreateProjectRelease, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionDeleteProjectRelease, LowestScope: ScopeProject, IsInternal: false},

	// ProjectReleaseBinding
	{Name: ActionViewProjectReleaseBinding, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionCreateProjectReleaseBinding, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionUpdateProjectReleaseBinding, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionDeleteProjectReleaseBinding, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionRollbackProjectReleaseBinding, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionDeleteProjectReleaseBindingRevision, LowestScope: ScopeProject, IsInternal: false},

	// ReleaseLine
	{Name: ActionViewReleaseLine, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionCreateReleaseLine, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionUpdateReleaseLine, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionDeleteReleaseLine, LowestScope: ScopeComponent, IsInternal: false},

	// ReleaseBinding
	{Name: ActionViewReleaseBinding, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionCreateReleaseBinding, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionUpdateReleaseBinding, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionDeleteReleaseBinding, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionRollbackReleaseBinding, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionDeleteReleaseBindingRevision, LowestScope: ScopeComponent, IsInternal: false},

	// ResourceReleaseBinding
	{Name: ActionViewResourceReleaseBinding, LowestScope: ScopeResource, IsInternal: false},
	{Name: ActionCreateResourceReleaseBinding, LowestScope: ScopeResource, IsInternal: false},
	{Name: ActionUpdateResourceReleaseBinding, LowestScope: ScopeResource, IsInternal: false},
	{Name: ActionDeleteResourceReleaseBinding, LowestScope: ScopeResource, IsInternal: false},
	{Name: ActionRollbackResourceReleaseBinding, LowestScope: ScopeResource, IsInternal: false},
	{Name: ActionDeleteResourceReleaseBindingRevision, LowestScope: ScopeResource, IsInternal: false},

	// Endpoint family. Evaluated at project scope: there is no endpoint-level
	// scope in the hierarchy, so a role grants these per project, not per Endpoint.
	{Name: ActionViewEndpoint, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionCreateEndpoint, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionUpdateEndpoint, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionDeleteEndpoint, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionViewEndpointRelease, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionDeleteEndpointRelease, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionViewEndpointReleaseBinding, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionCreateEndpointReleaseBinding, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionUpdateEndpointReleaseBinding, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionDeleteEndpointReleaseBinding, LowestScope: ScopeProject, IsInternal: false},

	// ComponentType
	{Name: ActionViewComponentType, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateComponentType, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateComponentType, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteComponentType, LowestScope: ScopeNamespace, IsInternal: false},

	// ResourceType
	{Name: ActionViewResourceType, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateResourceType, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateResourceType, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteResourceType, LowestScope: ScopeNamespace, IsInternal: false},

	// EndpointType
	{Name: ActionViewEndpointType, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateEndpointType, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateEndpointType, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteEndpointType, LowestScope: ScopeNamespace, IsInternal: false},

	// ProjectType
	{Name: ActionViewProjectType, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateProjectType, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateProjectType, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteProjectType, LowestScope: ScopeNamespace, IsInternal: false},

	// Workflow
	{Name: ActionViewWorkflow, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateWorkflow, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateWorkflow, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteWorkflow, LowestScope: ScopeNamespace, IsInternal: false},

	// WorkflowRun (dynamic scope: namespace,or component depending on query context)
	{Name: ActionCreateWorkflowRun, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionViewWorkflowRun, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionUpdateWorkflowRun, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionDeleteWorkflowRun, LowestScope: ScopeComponent, IsInternal: false},

	// Trait
	{Name: ActionViewTrait, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateTrait, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateTrait, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteTrait, LowestScope: ScopeNamespace, IsInternal: false},

	// Environment
	{Name: ActionViewEnvironment, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateEnvironment, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateEnvironment, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteEnvironment, LowestScope: ScopeNamespace, IsInternal: false},

	// DataPlane
	{Name: ActionViewDataPlane, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateDataPlane, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateDataPlane, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteDataPlane, LowestScope: ScopeNamespace, IsInternal: false},

	// WorkflowPlane
	{Name: ActionViewWorkflowPlane, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateWorkflowPlane, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateWorkflowPlane, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteWorkflowPlane, LowestScope: ScopeNamespace, IsInternal: false},

	// ObservabilityPlane
	{Name: ActionViewObservabilityPlane, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateObservabilityPlane, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateObservabilityPlane, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteObservabilityPlane, LowestScope: ScopeNamespace, IsInternal: false},

	// ClusterComponentType
	{Name: ActionViewClusterComponentType, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionCreateClusterComponentType, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionUpdateClusterComponentType, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionDeleteClusterComponentType, LowestScope: ScopeCluster, IsInternal: false},

	// ClusterResourceType
	{Name: ActionViewClusterResourceType, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionCreateClusterResourceType, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionUpdateClusterResourceType, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionDeleteClusterResourceType, LowestScope: ScopeCluster, IsInternal: false},

	// ClusterEndpointType
	{Name: ActionViewClusterEndpointType, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionCreateClusterEndpointType, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionUpdateClusterEndpointType, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionDeleteClusterEndpointType, LowestScope: ScopeCluster, IsInternal: false},

	// ClusterProjectType
	{Name: ActionViewClusterProjectType, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionCreateClusterProjectType, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionUpdateClusterProjectType, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionDeleteClusterProjectType, LowestScope: ScopeCluster, IsInternal: false},

	// ClusterTrait
	{Name: ActionViewClusterTrait, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionCreateClusterTrait, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionUpdateClusterTrait, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionDeleteClusterTrait, LowestScope: ScopeCluster, IsInternal: false},

	// ClusterWorkflow
	{Name: ActionViewClusterWorkflow, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionCreateClusterWorkflow, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionUpdateClusterWorkflow, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionDeleteClusterWorkflow, LowestScope: ScopeCluster, IsInternal: false},

	// ClusterDataPlane
	{Name: ActionViewClusterDataPlane, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionCreateClusterDataPlane, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionUpdateClusterDataPlane, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionDeleteClusterDataPlane, LowestScope: ScopeCluster, IsInternal: false},

	// ClusterWorkflowPlane
	{Name: ActionViewClusterWorkflowPlane, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionCreateClusterWorkflowPlane, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionUpdateClusterWorkflowPlane, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionDeleteClusterWorkflowPlane, LowestScope: ScopeCluster, IsInternal: false},

	// ClusterObservabilityPlane
	{Name: ActionViewClusterObservabilityPlane, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionCreateClusterObservabilityPlane, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionUpdateClusterObservabilityPlane, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionDeleteClusterObservabilityPlane, LowestScope: ScopeCluster, IsInternal: false},

	// DeploymentPipeline
	{Name: ActionViewDeploymentPipeline, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateDeploymentPipeline, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateDeploymentPipeline, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteDeploymentPipeline, LowestScope: ScopeNamespace, IsInternal: false},

	// ObservabilityAlertsNotificationChannel
	{Name: ActionViewObservabilityAlertsNotificationChannel, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateObservabilityAlertsNotificationChannel, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateObservabilityAlertsNotificationChannel, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteObservabilityAlertsNotificationChannel, LowestScope: ScopeNamespace, IsInternal: false},

	// SecretReference
	{Name: ActionViewSecretReference, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateSecretReference, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateSecretReference, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteSecretReference, LowestScope: ScopeNamespace, IsInternal: false},

	// Secret
	{Name: ActionViewSecret, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateSecret, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateSecret, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteSecret, LowestScope: ScopeNamespace, IsInternal: false},

	// Workload
	{Name: ActionViewWorkload, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionCreateWorkload, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionUpdateWorkload, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionDeleteWorkload, LowestScope: ScopeComponent, IsInternal: false},

	// ClusterAuthzRole
	{Name: ActionViewClusterAuthzRole, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionCreateClusterAuthzRole, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionUpdateClusterAuthzRole, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionDeleteClusterAuthzRole, LowestScope: ScopeCluster, IsInternal: false},

	// AuthzRole
	{Name: ActionViewAuthzRole, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateAuthzRole, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateAuthzRole, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteAuthzRole, LowestScope: ScopeNamespace, IsInternal: false},

	// ClusterAuthzRoleBinding
	{Name: ActionViewClusterAuthzRoleBinding, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionCreateClusterAuthzRoleBinding, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionUpdateClusterAuthzRoleBinding, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionDeleteClusterAuthzRoleBinding, LowestScope: ScopeCluster, IsInternal: false},

	// AuthzRoleBinding
	{Name: ActionViewAuthzRoleBinding, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionCreateAuthzRoleBinding, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionUpdateAuthzRoleBinding, LowestScope: ScopeNamespace, IsInternal: false},
	{Name: ActionDeleteAuthzRoleBinding, LowestScope: ScopeNamespace, IsInternal: false},

	// logs (dynamic scope: namespace or component depending on query)
	{Name: ActionViewLogs, LowestScope: ScopeComponent, IsInternal: false},

	// events (dynamic scope: namespace, project, component depending on query)
	{Name: ActionViewEvents, LowestScope: ScopeComponent, IsInternal: false},

	// wirelogs (dynamic scope: environment, project, or component depending on query)
	{Name: ActionViewWirelogs, LowestScope: ScopeComponent, IsInternal: false},

	// metrics (dynamic scope: namespace or component depending on query)
	{Name: ActionViewMetrics, LowestScope: ScopeComponent, IsInternal: false},

	// traces (dynamic scope: namespace or project depending on query)
	{Name: ActionViewTraces, LowestScope: ScopeProject, IsInternal: false},
	// Raw trace queries are not scoped by the query, so nothing below the
	// cluster can satisfy them.
	{Name: ActionRawQueryTraces, LowestScope: ScopeCluster, IsInternal: false},

	// alerts (dynamic scope: namespace, project, or component depending on query)
	{Name: ActionViewAlerts, LowestScope: ScopeComponent, IsInternal: false},

	// incidents (dynamic scope: namespace, project, or component depending on query)
	{Name: ActionViewIncidents, LowestScope: ScopeComponent, IsInternal: false},
	{Name: ActionUpdateIncidents, LowestScope: ScopeComponent, IsInternal: false},

	// RCA Report
	{Name: ActionViewRCAReport, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionUpdateRCAReport, LowestScope: ScopeProject, IsInternal: false},

	// FinOps Report
	{Name: ActionViewFinOpsReport, LowestScope: ScopeProject, IsInternal: false},
	{Name: ActionUpdateFinOpsReport, LowestScope: ScopeProject, IsInternal: false},

	// FinOps cost insights
	{Name: ActionViewFinOps, LowestScope: ScopeComponent, IsInternal: false},

	// Delivery insights (DORA metrics). Queried at namespace, project and component
	// scope, so the lowest level it is evaluated at is the component.
	{Name: ActionViewDeliveryInsights, LowestScope: ScopeComponent, IsInternal: false},

	// Scorecards. Cluster-scoped: they gate the platform-wide Scorecards overview and
	// check management in the portal, which span every namespace.
	{Name: ActionViewScorecards, LowestScope: ScopeCluster, IsInternal: false},
	{Name: ActionManageScorecards, LowestScope: ScopeCluster, IsInternal: false},

	// Platform logs observability
	{Name: ActionViewPlatformLogs, LowestScope: ScopeCluster, IsInternal: false},

	// Audit trail. Cluster-scoped: a query's tenancy filters are filters, not a
	// scope, so nothing below the cluster can satisfy it.
	{Name: ActionViewAuditLogs, LowestScope: ScopeCluster, IsInternal: false},

	// Portal assistant
	{Name: ActionInvokePortalAssistant, LowestScope: ScopeCluster, IsInternal: false},
}

// AllActions returns all system-defined actions
func AllActions() []Action {
	return systemActions
}

// PublicActions returns all public (non-internal) actions, sorted by name, with conditions populated.
func PublicActions() []Action {
	actions := make([]Action, 0)
	for _, action := range systemActions {
		if !action.IsInternal {
			action.Conditions = LookupConditions(action.Name)
			actions = append(actions, action)
		}
	}

	// Sort by action name
	sort.Slice(actions, func(i, j int) bool {
		return actions[i].Name < actions[j].Name
	})

	return actions
}

// concretePublicActions returns all concrete (non-wildcarded), public actions, sorted by name
func concretePublicActions() []Action {
	out := make([]Action, 0, len(systemActions))
	for _, a := range systemActions {
		if a.IsInternal || strings.Contains(a.Name, "*") {
			continue
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}

// ConcretePublicActions returns only concrete (non-wildcarded) public actions,
// sorted by name, with Conditions populated.
func ConcretePublicActions() []Action {
	actions := concretePublicActions()
	for i := range actions {
		actions[i].Conditions = LookupConditions(actions[i].Name)
	}
	return actions
}

// ExpandActionPattern expands one (possibly wildcarded) action pattern to the
// concrete public action names it matches.
//
//   - "*"             -> every concrete public action
//   - "<resource>:*"  -> every concrete public action with that resource prefix
//   - "resource:op"   -> [resource:op] if it is a known concrete public action, else nil
func ExpandActionPattern(pattern string) []string {
	if pattern == "" {
		return nil
	}

	actions := concretePublicActions()

	if pattern == "*" {
		out := make([]string, 0, len(actions))
		for _, a := range actions {
			out = append(out, a.Name)
		}
		return out
	}

	if strings.HasSuffix(pattern, ":*") {
		prefix := pattern[:len(pattern)-1] // keep the trailing ':'
		var out []string
		for _, a := range actions {
			if strings.HasPrefix(a.Name, prefix) {
				out = append(out, a.Name)
			}
		}
		return out
	}

	for _, a := range actions {
		if a.Name == pattern {
			return []string{pattern}
		}
	}
	return nil
}
