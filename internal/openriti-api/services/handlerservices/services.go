// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package handlerservices

import (
	"log/slog"

	"sigs.k8s.io/controller-runtime/pkg/client"

	authzcore "github.com/openriti-platform/openriti/internal/authz/core"
	gatewayClient "github.com/openriti-platform/openriti/internal/clients/gateway"
	kubernetesClient "github.com/openriti-platform/openriti/internal/clients/kubernetes"
	"github.com/openriti-platform/openriti/internal/openriti-api/config"
	authzsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/authz"
	autobuildsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/autobuild"
	clustercomponenttypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clustercomponenttype"
	clusterdataplanesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clusterdataplane"
	clusterendpointtypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clusterendpointtype"
	clusterobservabilityplanesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clusterobservabilityplane"
	clusterprojecttypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clusterprojecttype"
	clusterresourcetypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clusterresourcetype"
	clustertraitsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clustertrait"
	clusterworkflowsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clusterworkflow"
	clusterworkflowplanesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/clusterworkflowplane"
	componentsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/component"
	componentreleasesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/componentrelease"
	componenttypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/componenttype"
	dataplanesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/dataplane"
	deploymentpipelinesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/deploymentpipeline"
	endpointsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/endpoint"
	endpointreleasesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/endpointrelease"
	endpointreleasebindingsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/endpointreleasebinding"
	endpointtypesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/endpointtype"
	environmentsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/environment"
	gitsecretsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/gitsecret"
	k8sresourcessvc "github.com/openriti-platform/openriti/internal/openriti-api/services/k8sresources"
	metadatasvc "github.com/openriti-platform/openriti/internal/openriti-api/services/metadata"
	namespacesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/namespace"
	observabilityalertsnotificationchannelsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/observabilityalertsnotificationchannel"
	observabilityplanesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/observabilityplane"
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
	secretsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/secret"
	secretreferencesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/secretreference"
	traitsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/trait"
	workflowsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/workflow"
	workflowplanesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/workflowplane"
	workflowrunsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/workflowrun"
	workloadsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/workload"
)

// Services aggregates all K8s-native API service interfaces.
type Services struct {
	AutoBuildService                              autobuildsvc.Service
	AuthzService                                  authzsvc.Service
	ProjectService                                projectsvc.Service
	ProjectTypeService                            projecttypesvc.Service
	ProjectReleaseService                         projectreleasesvc.Service
	ProjectReleaseBindingService                  projectreleasebindingsvc.Service
	WorkflowPlaneService                          workflowplanesvc.Service
	ClusterWorkflowPlaneService                   clusterworkflowplanesvc.Service
	ClusterComponentTypeService                   clustercomponenttypesvc.Service
	ClusterDataPlaneService                       clusterdataplanesvc.Service
	ClusterEndpointTypeService                    clusterendpointtypesvc.Service
	ClusterObservabilityPlaneService              clusterobservabilityplanesvc.Service
	ClusterProjectTypeService                     clusterprojecttypesvc.Service
	ClusterResourceTypeService                    clusterresourcetypesvc.Service
	ClusterTraitService                           clustertraitsvc.Service
	ClusterWorkflowService                        clusterworkflowsvc.Service
	DataPlaneService                              dataplanesvc.Service
	DeploymentPipelineService                     deploymentpipelinesvc.Service
	NamespaceService                              namespacesvc.Service
	ComponentService                              componentsvc.Service
	ComponentReleaseService                       componentreleasesvc.Service
	ComponentTypeService                          componenttypesvc.Service
	EndpointService                               endpointsvc.Service
	EndpointReleaseService                        endpointreleasesvc.Service
	EndpointReleaseBindingService                 endpointreleasebindingsvc.Service
	EndpointTypeService                           endpointtypesvc.Service
	EnvironmentService                            environmentsvc.Service
	GitSecretService                              gitsecretsvc.Service
	ObservabilityAlertsNotificationChannelService observabilityalertsnotificationchannelsvc.Service
	ObservabilityPlaneService                     observabilityplanesvc.Service
	K8sResourcesService                           k8sresourcessvc.Service
	MetadataService                               metadatasvc.Service
	ReleaseBindingService                         releasebindingsvc.Service
	ReleaseLineService                            releaselinesvc.Service
	ResourceService                               resourcesvc.Service
	ResourceReleaseService                        resourcereleasesvc.Service
	ResourceReleaseBindingService                 resourcereleasebindingsvc.Service
	ResourceTypeService                           resourcetypesvc.Service
	SecretService                                 secretsvc.Service
	SecretReferenceService                        secretreferencesvc.Service
	TraitService                                  traitsvc.Service
	WorkflowService                               workflowsvc.Service
	WorkflowRunService                            workflowrunsvc.Service
	WorkloadService                               workloadsvc.Service
}

// NewServices creates all K8s-native API services with authorization wrappers.
func NewServices(k8sClient client.Client, pap authzcore.PAP, pdp authzcore.PDP, planeClientProvider kubernetesClient.PlaneClientProvider, secretCfg config.SecretManagementConfig, logger *slog.Logger, gwClient *gatewayClient.Client, webhookProcessor autobuildsvc.WebhookProcessor, resourceTree config.ResourceTreeConfig, auditCfg config.AuditConfig) *Services {
	return &Services{
		AutoBuildService:                              autobuildsvc.NewService(k8sClient, webhookProcessor, logger.With("component", "autobuild-service")),
		AuthzService:                                  authzsvc.NewServiceWithAuthz(pap, pdp, logger.With("component", "authz-service")),
		ProjectService:                                projectsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "project-service")),
		ProjectTypeService:                            projecttypesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "projecttype-service")),
		ProjectReleaseService:                         projectreleasesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "projectrelease-service")),
		ProjectReleaseBindingService:                  projectreleasebindingsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "projectreleasebinding-service")),
		WorkflowPlaneService:                          workflowplanesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "workflowplane-service")),
		ClusterWorkflowPlaneService:                   clusterworkflowplanesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "clusterworkflowplane-service")),
		ClusterComponentTypeService:                   clustercomponenttypesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "clustercomponenttype-service")),
		ClusterDataPlaneService:                       clusterdataplanesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "clusterdataplane-service")),
		ClusterEndpointTypeService:                    clusterendpointtypesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "clusterendpointtype-service")),
		ClusterObservabilityPlaneService:              clusterobservabilityplanesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "clusterobservabilityplane-service")),
		ClusterProjectTypeService:                     clusterprojecttypesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "clusterprojecttype-service")),
		ClusterResourceTypeService:                    clusterresourcetypesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "clusterresourcetype-service")),
		ClusterTraitService:                           clustertraitsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "clustertrait-service")),
		ClusterWorkflowService:                        clusterworkflowsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "clusterworkflow-service")),
		DataPlaneService:                              dataplanesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "dataplane-service")),
		DeploymentPipelineService:                     deploymentpipelinesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "deploymentpipeline-service")),
		NamespaceService:                              namespacesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "namespace-service")),
		ComponentService:                              componentsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "component-service")),
		ComponentReleaseService:                       componentreleasesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "componentrelease-service")),
		ComponentTypeService:                          componenttypesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "componenttype-service")),
		EndpointService:                               endpointsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "endpoint-service")),
		EndpointReleaseService:                        endpointreleasesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "endpointrelease-service")),
		EndpointReleaseBindingService:                 endpointreleasebindingsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "endpointreleasebinding-service")),
		EndpointTypeService:                           endpointtypesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "endpointtype-service")),
		EnvironmentService:                            environmentsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "environment-service")),
		GitSecretService:                              gitsecretsvc.NewServiceWithAuthz(k8sClient, planeClientProvider, pdp, logger.With("component", "gitsecret-service")),
		ObservabilityAlertsNotificationChannelService: observabilityalertsnotificationchannelsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "observabilityalertsnotificationchannel-service")),
		ObservabilityPlaneService:                     observabilityplanesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "observabilityplane-service")),
		K8sResourcesService:                           k8sresourcessvc.NewServiceWithAuthz(k8sClient, gwClient, pdp, resourceTree, logger.With("component", "k8sresources-service")),
		MetadataService:                               metadatasvc.NewService(k8sClient, auditCfg, logger.With("component", "metadata-service")),
		ReleaseBindingService:                         releasebindingsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "releasebinding-service")),
		ReleaseLineService:                            releaselinesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "releaseline-service")),
		ResourceService:                               resourcesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "resource-service")),
		ResourceReleaseService:                        resourcereleasesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "resourcerelease-service")),
		ResourceReleaseBindingService:                 resourcereleasebindingsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "resourcereleasebinding-service")),
		ResourceTypeService:                           resourcetypesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "resourcetype-service")),
		SecretService:                                 secretsvc.NewServiceWithAuthz(k8sClient, planeClientProvider, secretCfg, pdp, logger.With("component", "secret-service")),
		SecretReferenceService:                        secretreferencesvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "secretreference-service")),
		TraitService:                                  traitsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "trait-service")),
		WorkflowService:                               workflowsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "workflow-service")),
		WorkflowRunService:                            workflowrunsvc.NewServiceWithAuthz(k8sClient, planeClientProvider, gwClient, pdp, logger.With("component", "workflowrun-service")),
		WorkloadService:                               workloadsvc.NewServiceWithAuthz(k8sClient, pdp, logger.With("component", "workload-service")),
	}
}
