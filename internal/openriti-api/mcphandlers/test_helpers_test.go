// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package mcphandlers

import (
	clustercomponenttypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clustercomponenttype"
	clusterendpointtypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clusterendpointtype"
	clusterprojecttypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clusterprojecttype"
	clusterresourcetypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clusterresourcetype"
	componentsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/component"
	componentreleasesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/componentrelease"
	componenttypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/componenttype"
	deploymentpipelinesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/deploymentpipeline"
	endpointsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/endpoint"
	endpointreleasesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/endpointrelease"
	endpointreleasebindingsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/endpointreleasebinding"
	endpointtypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/endpointtype"
	environmentsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/environment"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/handlerservices"
	namespacesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/namespace"
	projectsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/project"
	projectreleasesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/projectrelease"
	projectreleasebindingsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/projectreleasebinding"
	projecttypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/projecttype"
	releasebindingsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/releasebinding"
	releaselinesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/releaseline"
	resourcesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/resource"
	resourcereleasesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/resourcerelease"
	resourcereleasebindingsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/resourcereleasebinding"
	resourcetypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/resourcetype"
	secretreferencesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/secretreference"
	workflowrunsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/workflowrun"
	workloadsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/workload"
)

// newTestHandler creates an MCPHandler with the given services applied via functional options.
func newTestHandler(opts ...func(*handlerservices.Services)) *MCPHandler {
	svc := &handlerservices.Services{}
	for _, o := range opts {
		o(svc)
	}
	return NewMCPHandler(svc)
}

func withComponentService(s componentsvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ComponentService = s }
}

func withComponentTypeService(s componenttypesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ComponentTypeService = s }
}

func withClusterComponentTypeService(s clustercomponenttypesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ClusterComponentTypeService = s }
}

func withEnvironmentService(s environmentsvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.EnvironmentService = s }
}

func withNamespaceService(s namespacesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.NamespaceService = s }
}

func withProjectService(s projectsvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ProjectService = s }
}

func withProjectTypeService(s projecttypesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ProjectTypeService = s }
}

func withClusterProjectTypeService(s clusterprojecttypesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ClusterProjectTypeService = s }
}

func withProjectReleaseService(s projectreleasesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ProjectReleaseService = s }
}

func withProjectReleaseBindingService(s projectreleasebindingsvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ProjectReleaseBindingService = s }
}

func withReleaseBindingService(s releasebindingsvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ReleaseBindingService = s }
}

func withReleaseLineService(s releaselinesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ReleaseLineService = s }
}

func withWorkloadService(s workloadsvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.WorkloadService = s }
}

func withWorkflowRunService(s workflowrunsvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.WorkflowRunService = s }
}

func withDeploymentPipelineService(s deploymentpipelinesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.DeploymentPipelineService = s }
}

func withSecretReferenceService(s secretreferencesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.SecretReferenceService = s }
}

func withComponentReleaseService(s componentreleasesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ComponentReleaseService = s }
}

func withResourceTypeService(s resourcetypesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ResourceTypeService = s }
}

func withClusterResourceTypeService(s clusterresourcetypesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ClusterResourceTypeService = s }
}

func withResourceService(s resourcesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ResourceService = s }
}

func withResourceReleaseService(s resourcereleasesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ResourceReleaseService = s }
}

func withResourceReleaseBindingService(s resourcereleasebindingsvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ResourceReleaseBindingService = s }
}

func withEndpointService(s endpointsvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.EndpointService = s }
}

func withEndpointTypeService(s endpointtypesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.EndpointTypeService = s }
}

func withClusterEndpointTypeService(s clusterendpointtypesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.ClusterEndpointTypeService = s }
}

func withEndpointReleaseService(s endpointreleasesvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.EndpointReleaseService = s }
}

func withEndpointReleaseBindingService(s endpointreleasebindingsvc.Service) func(*handlerservices.Services) {
	return func(svc *handlerservices.Services) { svc.EndpointReleaseBindingService = s }
}
