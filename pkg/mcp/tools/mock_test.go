// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package tools

import (
	"context"

	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
)

const (
	emptyObjectSchema = `{"type":"object","properties":{}}`
	deletedResponse   = `{"action":"deleted"}`
)

// MockCoreToolsetHandler implements all toolset handler interfaces for testing.
type MockCoreToolsetHandler struct {
	// Track which methods were called and with what parameters
	calls map[string][]interface{}
}

func NewMockCoreToolsetHandler() *MockCoreToolsetHandler {
	return &MockCoreToolsetHandler{
		calls: make(map[string][]interface{}),
	}
}

func (m *MockCoreToolsetHandler) recordCall(method string, args ...interface{}) {
	m.calls[method] = append(m.calls[method], args)
}

// NamespaceToolsetHandler methods

func (m *MockCoreToolsetHandler) ListNamespaces(ctx context.Context, opts ListOpts) (any, error) {
	m.recordCall("ListNamespaces", opts)
	return `[{"name":"test-namespace"}]`, nil
}

func (m *MockCoreToolsetHandler) CreateNamespace(
	ctx context.Context, req *gen.CreateNamespaceJSONRequestBody,
) (any, error) {
	m.recordCall("CreateNamespace", req)
	return `{"name":"new-namespace"}`, nil
}

func (m *MockCoreToolsetHandler) ListSecretReferences(
	ctx context.Context, namespaceName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListSecretReferences", namespaceName, opts)
	return `[{"name":"secret-ref-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetSecretReference(
	ctx context.Context, namespaceName, secretReferenceName string,
) (any, error) {
	m.recordCall("GetSecretReference", namespaceName, secretReferenceName)
	return `{"name":"secret-ref-1"}`, nil
}

func (m *MockCoreToolsetHandler) CreateSecretReference(
	ctx context.Context, namespaceName string, req *gen.CreateSecretReferenceJSONRequestBody,
) (any, error) {
	m.recordCall("CreateSecretReference", namespaceName, req)
	return `{"name":"new-secret-ref"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateSecretReference(
	ctx context.Context, namespaceName string, req *gen.UpdateSecretReferenceJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateSecretReference", namespaceName, req)
	return `{"name":"updated-secret-ref"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteSecretReference(
	ctx context.Context, namespaceName, secretReferenceName string,
) (any, error) {
	m.recordCall("DeleteSecretReference", namespaceName, secretReferenceName)
	return deletedResponse, nil
}

func (m *MockCoreToolsetHandler) DeleteProject(
	ctx context.Context, namespaceName, projectName string,
) (any, error) {
	m.recordCall("DeleteProject", namespaceName, projectName)
	return deletedResponse, nil
}

func (m *MockCoreToolsetHandler) DeleteComponent(
	ctx context.Context, namespaceName, componentName string,
) (any, error) {
	m.recordCall("DeleteComponent", namespaceName, componentName)
	return deletedResponse, nil
}

func (m *MockCoreToolsetHandler) DeleteWorkload(
	ctx context.Context, namespaceName, workloadName string,
) (any, error) {
	m.recordCall("DeleteWorkload", namespaceName, workloadName)
	return deletedResponse, nil
}

func (m *MockCoreToolsetHandler) DeleteReleaseBinding(
	ctx context.Context, namespaceName, bindingName string,
) (any, error) {
	m.recordCall("DeleteReleaseBinding", namespaceName, bindingName)
	return deletedResponse, nil
}

func (m *MockCoreToolsetHandler) DeleteComponentRelease(
	ctx context.Context, namespaceName, componentReleaseName string,
) (any, error) {
	m.recordCall("DeleteComponentRelease", namespaceName, componentReleaseName)
	return deletedResponse, nil
}

// ProjectToolsetHandler methods

func (m *MockCoreToolsetHandler) ListProjects(ctx context.Context, namespaceName string, opts ListOpts) (any, error) {
	m.recordCall("ListProjects", namespaceName, opts)
	return `[{"name":"project1"}]`, nil
}

func (m *MockCoreToolsetHandler) CreateProject(
	ctx context.Context, namespaceName string, req *gen.CreateProjectJSONRequestBody,
) (any, error) {
	m.recordCall("CreateProject", namespaceName, req)
	return `{"name":"new-project"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateProject(
	ctx context.Context, namespaceName, projectName string, req *gen.PatchProjectRequest,
) (any, error) {
	m.recordCall("UpdateProject", namespaceName, projectName, req)
	return `{"name":"updated-project"}`, nil
}

// ComponentToolsetHandler methods

func (m *MockCoreToolsetHandler) CreateComponent(
	ctx context.Context, namespaceName, projectName string, req *gen.CreateComponentRequest,
) (any, error) {
	m.recordCall("CreateComponent", namespaceName, projectName, req)
	return `{"name":"new-component"}`, nil
}

func (m *MockCoreToolsetHandler) ListComponents(
	ctx context.Context, namespaceName, projectName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListComponents", namespaceName, projectName, opts)
	return `[{"name":"component1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetComponent(
	ctx context.Context, namespaceName, componentName string,
) (any, error) {
	m.recordCall("GetComponent", namespaceName, componentName)
	return `{"name":"component1"}`, nil
}

func (m *MockCoreToolsetHandler) ListWorkloads(
	ctx context.Context, namespaceName, componentName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListWorkloads", namespaceName, componentName, opts)
	return `[{"name":"workload1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetWorkload(
	ctx context.Context, namespaceName, workloadName string,
) (any, error) {
	m.recordCall("GetWorkload", namespaceName, workloadName)
	return `{"name":"workload1"}`, nil
}

func (m *MockCoreToolsetHandler) ListComponentReleases(
	ctx context.Context, namespaceName, componentName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListComponentReleases", namespaceName, componentName, opts)
	return `[{"name":"release-1"}]`, nil
}

func (m *MockCoreToolsetHandler) CreateComponentRelease(
	ctx context.Context, namespaceName, componentName, releaseName, releaseLine string,
) (any, error) {
	m.recordCall("CreateComponentRelease", namespaceName, componentName, releaseName, releaseLine)
	return `{"name":"release-1"}`, nil
}

func (m *MockCoreToolsetHandler) GetComponentRelease(
	ctx context.Context, namespaceName, releaseName string,
) (any, error) {
	m.recordCall("GetComponentRelease", namespaceName, releaseName)
	return `{"name":"release-1"}`, nil
}

func (m *MockCoreToolsetHandler) ListReleaseBindings(
	ctx context.Context, namespaceName, componentName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListReleaseBindings", namespaceName, componentName, opts)
	return `[{"environment":"dev"}]`, nil
}

func (m *MockCoreToolsetHandler) GetReleaseBinding(
	ctx context.Context, namespaceName, bindingName string,
) (any, error) {
	m.recordCall("GetReleaseBinding", namespaceName, bindingName)
	return `{"name":"binding-dev","environment":"dev"}`, nil
}

func (m *MockCoreToolsetHandler) CreateReleaseBinding(
	ctx context.Context, namespaceName string,
	req *gen.ReleaseBindingSpec,
) (any, error) {
	m.recordCall("CreateReleaseBinding", namespaceName, req)
	return `{"name":"binding-dev","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateReleaseBinding(
	ctx context.Context, namespaceName, bindingName string,
	req *gen.ReleaseBindingSpec,
) (any, error) {
	m.recordCall("UpdateReleaseBinding", namespaceName, bindingName, req)
	return `{"status":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) CreateWorkload(
	ctx context.Context, namespaceName, componentName, releaseLine string, workloadSpec interface{},
) (any, error) {
	m.recordCall("CreateWorkload", namespaceName, componentName, releaseLine, workloadSpec)
	return `{"name":"workload-1"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateWorkload(
	ctx context.Context, namespaceName, workloadName string, workloadSpec interface{},
) (any, error) {
	m.recordCall("UpdateWorkload", namespaceName, workloadName, workloadSpec)
	return `{"name":"workload-1"}`, nil
}

func (m *MockCoreToolsetHandler) GetWorkloadSchema(
	ctx context.Context,
) (any, error) {
	m.recordCall("GetWorkloadSchema")
	return emptyObjectSchema, nil
}

func (m *MockCoreToolsetHandler) GetComponentSchema(
	ctx context.Context, namespaceName, componentName string,
) (any, error) {
	m.recordCall("GetComponentSchema", namespaceName, componentName)
	return emptyObjectSchema, nil
}

const mockReleaseLineResult = `{"name":"next"}`

func (m *MockCoreToolsetHandler) ListReleaseLines(
	ctx context.Context, namespaceName, componentName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListReleaseLines", namespaceName, componentName, opts)
	return `{"releaseLines":[{"name":"main"},{"name":"next"}]}`, nil
}

func (m *MockCoreToolsetHandler) GetReleaseLine(
	ctx context.Context, namespaceName, componentName, releaseLineName string,
) (any, error) {
	m.recordCall("GetReleaseLine", namespaceName, componentName, releaseLineName)
	return mockReleaseLineResult, nil
}

func (m *MockCoreToolsetHandler) CreateReleaseLine(
	ctx context.Context, namespaceName, componentName string, line *gen.ReleaseLine,
) (any, error) {
	m.recordCall("CreateReleaseLine", namespaceName, componentName, line)
	return mockReleaseLineResult, nil
}

func (m *MockCoreToolsetHandler) PatchReleaseLine(
	ctx context.Context, namespaceName, componentName string, patch *gen.ReleaseLine, reset []string,
) (any, error) {
	m.recordCall("PatchReleaseLine", namespaceName, componentName, patch, reset)
	return mockReleaseLineResult, nil
}

func (m *MockCoreToolsetHandler) DeleteReleaseLine(
	ctx context.Context, namespaceName, componentName, releaseLineName string,
) (any, error) {
	m.recordCall("DeleteReleaseLine", namespaceName, componentName, releaseLineName)
	return `{"name":"next","action":"deleted"}`, nil
}

func (m *MockCoreToolsetHandler) PatchComponent(
	ctx context.Context, namespaceName, componentName string, req *gen.PatchComponentRequest,
) (any, error) {
	m.recordCall("PatchComponent", namespaceName, componentName, req)
	return `{"name":"patched-component"}`, nil
}

func (m *MockCoreToolsetHandler) GetComponentReleaseSchema(
	ctx context.Context, namespaceName, componentName, releaseName string,
) (any, error) {
	m.recordCall("GetComponentReleaseSchema", namespaceName, componentName, releaseName)
	return emptyObjectSchema, nil
}

func (m *MockCoreToolsetHandler) TriggerWorkflowRun(
	ctx context.Context, namespaceName, projectName, componentName, commit, releaseLine string,
) (any, error) {
	m.recordCall("TriggerWorkflowRun", namespaceName, projectName, componentName, commit, releaseLine)
	return `{"name":"my-component-workflow-run","status":"Running"}`, nil
}

func (m *MockCoreToolsetHandler) ListComponentTypes(
	ctx context.Context, namespaceName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListComponentTypes", namespaceName, opts)
	return `[{"name":"WebApplication"}]`, nil
}

func (m *MockCoreToolsetHandler) GetComponentType(
	ctx context.Context, namespaceName, ctName string,
) (any, error) {
	m.recordCall("GetComponentType", namespaceName, ctName)
	return `{"name":"WebApplication","spec":{"workloadType":"deployment"}}`, nil
}

func (m *MockCoreToolsetHandler) GetComponentTypeSchema(
	ctx context.Context, namespaceName, ctName string,
) (any, error) {
	m.recordCall("GetComponentTypeSchema", namespaceName, ctName)
	return emptyObjectSchema, nil
}

func (m *MockCoreToolsetHandler) ListTraits(ctx context.Context, namespaceName string, opts ListOpts) (any, error) {
	m.recordCall("ListTraits", namespaceName, opts)
	return `[{"name":"autoscaling"}]`, nil
}

func (m *MockCoreToolsetHandler) GetTrait(ctx context.Context, namespaceName, traitName string) (any, error) {
	m.recordCall("GetTrait", namespaceName, traitName)
	return `{"name":"autoscaling","spec":{}}`, nil
}

func (m *MockCoreToolsetHandler) GetTraitSchema(ctx context.Context, namespaceName, traitName string) (any, error) {
	m.recordCall("GetTraitSchema", namespaceName, traitName)
	return emptyObjectSchema, nil
}

func (m *MockCoreToolsetHandler) CreateWorkflowRun(
	ctx context.Context, namespaceName, workflowName string,
	parameters map[string]interface{},
) (any, error) {
	m.recordCall("CreateWorkflowRun", namespaceName, workflowName, parameters)
	return `{"name":"workflow-run-1"}`, nil
}

func (m *MockCoreToolsetHandler) ListWorkflowRuns(
	ctx context.Context, namespaceName, projectName, componentName string,
	opts ListOpts,
) (any, error) {
	m.recordCall("ListWorkflowRuns", namespaceName, projectName, componentName, opts)
	return `[{"name":"workflow-run-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetWorkflowRun(ctx context.Context, namespaceName, runName string) (any, error) {
	m.recordCall("GetWorkflowRun", namespaceName, runName)
	return `{"name":"workflow-run-1"}`, nil
}

func (m *MockCoreToolsetHandler) GetWorkflowRunStatus(ctx context.Context, namespaceName, runName string) (any, error) {
	m.recordCall("GetWorkflowRunStatus", namespaceName, runName)
	return `{"status":"Running","steps":[]}`, nil
}

func (m *MockCoreToolsetHandler) GetWorkflowRunLogs(
	ctx context.Context, namespaceName, runName, taskName string, sinceSeconds *int64,
) (any, error) {
	m.recordCall("GetWorkflowRunLogs", namespaceName, runName, taskName, sinceSeconds)
	return `{"logs":[]}`, nil
}

func (m *MockCoreToolsetHandler) GetWorkflowRunEvents(
	ctx context.Context, namespaceName, runName, taskName string,
) (any, error) {
	m.recordCall("GetWorkflowRunEvents", namespaceName, runName, taskName)
	return `{"events":[]}`, nil
}

func (m *MockCoreToolsetHandler) ListClusterComponentTypes(ctx context.Context, opts ListOpts) (any, error) {
	m.recordCall("ListClusterComponentTypes", opts)
	return `[{"name":"go-service"}]`, nil
}

func (m *MockCoreToolsetHandler) GetClusterComponentType(ctx context.Context, cctName string) (any, error) {
	m.recordCall("GetClusterComponentType", cctName)
	return `{"name":"go-service"}`, nil
}

func (m *MockCoreToolsetHandler) GetClusterComponentTypeSchema(ctx context.Context, cctName string) (any, error) {
	m.recordCall("GetClusterComponentTypeSchema", cctName)
	return emptyObjectSchema, nil
}

func (m *MockCoreToolsetHandler) ListClusterTraits(ctx context.Context, opts ListOpts) (any, error) {
	m.recordCall("ListClusterTraits", opts)
	return `[{"name":"autoscaler"}]`, nil
}

func (m *MockCoreToolsetHandler) GetClusterTrait(ctx context.Context, ctName string) (any, error) {
	m.recordCall("GetClusterTrait", ctName)
	return `{"name":"autoscaler"}`, nil
}

func (m *MockCoreToolsetHandler) ListWorkflows(ctx context.Context, namespaceName string, opts ListOpts) (any, error) {
	m.recordCall("ListWorkflows", namespaceName, opts)
	return `[{"name":"build-workflow"}]`, nil
}

func (m *MockCoreToolsetHandler) GetWorkflow(ctx context.Context, namespaceName, workflowName string) (any, error) {
	m.recordCall("GetWorkflow", namespaceName, workflowName)
	return `{"name":"build-workflow","spec":{}}`, nil
}

func (m *MockCoreToolsetHandler) GetWorkflowSchema(
	ctx context.Context, namespaceName, workflowName string,
) (any, error) {
	m.recordCall("GetWorkflowSchema", namespaceName, workflowName)
	return emptyObjectSchema, nil
}

func (m *MockCoreToolsetHandler) GetClusterTraitSchema(ctx context.Context, ctName string) (any, error) {
	m.recordCall("GetClusterTraitSchema", ctName)
	return emptyObjectSchema, nil
}

// PEToolsetHandler methods

func (m *MockCoreToolsetHandler) ListEnvironments(
	ctx context.Context, namespaceName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListEnvironments", namespaceName, opts)
	return `[{"name":"dev"}]`, nil
}

func (m *MockCoreToolsetHandler) CreateEnvironment(
	ctx context.Context, namespaceName string, req *gen.CreateEnvironmentJSONRequestBody,
) (any, error) {
	m.recordCall("CreateEnvironment", namespaceName, req)
	return `{"name":"new-env"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateEnvironment(
	ctx context.Context, namespaceName string, req *gen.UpdateEnvironmentJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateEnvironment", namespaceName, req)
	return `{"name":"updated-env"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteEnvironment(
	ctx context.Context, namespaceName, envName string,
) (any, error) {
	m.recordCall("DeleteEnvironment", namespaceName, envName)
	return `{"name":"deleted-env"}`, nil
}

func (m *MockCoreToolsetHandler) CreateDeploymentPipeline(
	ctx context.Context, namespaceName string, req *gen.CreateDeploymentPipelineJSONRequestBody,
) (any, error) {
	m.recordCall("CreateDeploymentPipeline", namespaceName, req)
	return `{"name":"new-pipeline"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateDeploymentPipeline(
	ctx context.Context, namespaceName string, req *gen.UpdateDeploymentPipelineJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateDeploymentPipeline", namespaceName, req)
	return `{"name":"updated-pipeline"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteDeploymentPipeline(
	ctx context.Context, namespaceName, dpName string,
) (any, error) {
	m.recordCall("DeleteDeploymentPipeline", namespaceName, dpName)
	return `{"name":"deleted-pipeline","action":"deleted"}`, nil
}

func (m *MockCoreToolsetHandler) ListDataPlanes(ctx context.Context, namespaceName string, opts ListOpts) (any, error) {
	m.recordCall("ListDataPlanes", namespaceName, opts)
	return `[{"name":"dp1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetDataPlane(ctx context.Context, namespaceName, dpName string) (any, error) {
	m.recordCall("GetDataPlane", namespaceName, dpName)
	return `{"name":"dp1"}`, nil
}

func (m *MockCoreToolsetHandler) ListObservabilityPlanes(
	ctx context.Context, namespaceName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListObservabilityPlanes", namespaceName, opts)
	return `[{"name":"observability-plane-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetObservabilityPlane(
	ctx context.Context, namespaceName, observabilityPlaneName string,
) (any, error) {
	m.recordCall("GetObservabilityPlane", namespaceName, observabilityPlaneName)
	return `{"name":"observability-plane-1"}`, nil
}

func (m *MockCoreToolsetHandler) ListDeploymentPipelines(
	ctx context.Context, namespaceName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListDeploymentPipelines", namespaceName, opts)
	return `[{"name":"default-pipeline"}]`, nil
}

func (m *MockCoreToolsetHandler) GetDeploymentPipeline(
	ctx context.Context, namespaceName, pipelineName string,
) (any, error) {
	m.recordCall("GetDeploymentPipeline", namespaceName, pipelineName)
	return `{"name":"default-pipeline"}`, nil
}

func (m *MockCoreToolsetHandler) ListWorkflowPlanes(
	ctx context.Context, namespaceName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListWorkflowPlanes", namespaceName, opts)
	return `[{"name":"wp1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetWorkflowPlane(
	ctx context.Context, namespaceName, workflowPlaneName string,
) (any, error) {
	m.recordCall("GetWorkflowPlane", namespaceName, workflowPlaneName)
	return `{"name":"wp1"}`, nil
}

// ClusterPlaneHandler methods

func (m *MockCoreToolsetHandler) ListClusterDataPlanes(ctx context.Context, opts ListOpts) (any, error) {
	m.recordCall("ListClusterDataPlanes", opts)
	return `[{"name":"cdp1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetClusterDataPlane(ctx context.Context, cdpName string) (any, error) {
	m.recordCall("GetClusterDataPlane", cdpName)
	return `{"name":"cdp1"}`, nil
}

func (m *MockCoreToolsetHandler) ListClusterWorkflowPlanes(ctx context.Context, opts ListOpts) (any, error) {
	m.recordCall("ListClusterWorkflowPlanes", opts)
	return `[{"name":"cwp1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetClusterWorkflowPlane(ctx context.Context, cbpName string) (any, error) {
	m.recordCall("GetClusterWorkflowPlane", cbpName)
	return `{"name":"cwp1"}`, nil
}

func (m *MockCoreToolsetHandler) ListClusterObservabilityPlanes(ctx context.Context, opts ListOpts) (any, error) {
	m.recordCall("ListClusterObservabilityPlanes", opts)
	return `[{"name":"cop1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetClusterObservabilityPlane(ctx context.Context, copName string) (any, error) {
	m.recordCall("GetClusterObservabilityPlane", copName)
	return `{"name":"cop1"}`, nil
}

func (m *MockCoreToolsetHandler) ListClusterWorkflows(ctx context.Context, opts ListOpts) (any, error) {
	m.recordCall("ListClusterWorkflows", opts)
	return `[{"name":"cluster-workflow-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetClusterWorkflow(ctx context.Context, cwfName string) (any, error) {
	m.recordCall("GetClusterWorkflow", cwfName)
	return `{"name":"cluster-workflow-1"}`, nil
}

func (m *MockCoreToolsetHandler) GetClusterWorkflowSchema(ctx context.Context, cwfName string) (any, error) {
	m.recordCall("GetClusterWorkflowSchema", cwfName)
	return emptyObjectSchema, nil
}

// Platform standards write methods (namespace-scoped)

func (m *MockCoreToolsetHandler) CreateComponentType(
	ctx context.Context, namespaceName string, req *gen.CreateComponentTypeJSONRequestBody,
) (any, error) {
	m.recordCall("CreateComponentType", namespaceName, req)
	return `{"name":"new-component-type","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateComponentType(
	ctx context.Context, namespaceName string, req *gen.UpdateComponentTypeJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateComponentType", namespaceName, req)
	return `{"name":"updated-component-type","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteComponentType(
	ctx context.Context, namespaceName, ctName string,
) (any, error) {
	m.recordCall("DeleteComponentType", namespaceName, ctName)
	return `{"name":"deleted-component-type","action":"deleted"}`, nil
}

func (m *MockCoreToolsetHandler) CreateTrait(
	ctx context.Context, namespaceName string, req *gen.CreateTraitJSONRequestBody,
) (any, error) {
	m.recordCall("CreateTrait", namespaceName, req)
	return `{"name":"new-trait","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateTrait(
	ctx context.Context, namespaceName string, req *gen.UpdateTraitJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateTrait", namespaceName, req)
	return `{"name":"updated-trait","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteTrait(
	ctx context.Context, namespaceName, traitName string,
) (any, error) {
	m.recordCall("DeleteTrait", namespaceName, traitName)
	return `{"name":"deleted-trait","action":"deleted"}`, nil
}

func (m *MockCoreToolsetHandler) CreateWorkflow(
	ctx context.Context, namespaceName string, req *gen.CreateWorkflowJSONRequestBody,
) (any, error) {
	m.recordCall("CreateWorkflow", namespaceName, req)
	return `{"name":"new-workflow","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateWorkflow(
	ctx context.Context, namespaceName string, req *gen.UpdateWorkflowJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateWorkflow", namespaceName, req)
	return `{"name":"updated-workflow","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteWorkflow(
	ctx context.Context, namespaceName, workflowName string,
) (any, error) {
	m.recordCall("DeleteWorkflow", namespaceName, workflowName)
	return `{"name":"deleted-workflow","action":"deleted"}`, nil
}

// Platform standards write methods (cluster-scoped)

func (m *MockCoreToolsetHandler) CreateClusterComponentType(
	ctx context.Context, req *gen.CreateClusterComponentTypeJSONRequestBody,
) (any, error) {
	m.recordCall("CreateClusterComponentType", req)
	return `{"name":"new-cluster-component-type","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateClusterComponentType(
	ctx context.Context, req *gen.UpdateClusterComponentTypeJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateClusterComponentType", req)
	return `{"name":"updated-cluster-component-type","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteClusterComponentType(
	ctx context.Context, cctName string,
) (any, error) {
	m.recordCall("DeleteClusterComponentType", cctName)
	return `{"name":"deleted-cluster-component-type","action":"deleted"}`, nil
}

func (m *MockCoreToolsetHandler) CreateClusterTrait(
	ctx context.Context, req *gen.CreateClusterTraitJSONRequestBody,
) (any, error) {
	m.recordCall("CreateClusterTrait", req)
	return `{"name":"new-cluster-trait","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateClusterTrait(
	ctx context.Context, req *gen.UpdateClusterTraitJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateClusterTrait", req)
	return `{"name":"updated-cluster-trait","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteClusterTrait(
	ctx context.Context, clusterTraitName string,
) (any, error) {
	m.recordCall("DeleteClusterTrait", clusterTraitName)
	return `{"name":"deleted-cluster-trait","action":"deleted"}`, nil
}

func (m *MockCoreToolsetHandler) CreateClusterWorkflow(
	ctx context.Context, req *gen.CreateClusterWorkflowJSONRequestBody,
) (any, error) {
	m.recordCall("CreateClusterWorkflow", req)
	return `{"name":"new-cluster-workflow","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateClusterWorkflow(
	ctx context.Context, req *gen.UpdateClusterWorkflowJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateClusterWorkflow", req)
	return `{"name":"updated-cluster-workflow","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteClusterWorkflow(
	ctx context.Context, clusterWorkflowName string,
) (any, error) {
	m.recordCall("DeleteClusterWorkflow", clusterWorkflowName)
	return `{"name":"deleted-cluster-workflow","action":"deleted"}`, nil
}

// Diagnostics methods

func (m *MockCoreToolsetHandler) GetResourceTree(
	ctx context.Context, namespaceName, releaseBindingName string,
) (any, error) {
	m.recordCall("GetResourceTree", namespaceName, releaseBindingName)
	return `{"rendered_releases":[]}`, nil
}

func (m *MockCoreToolsetHandler) GetResourceEvents(
	ctx context.Context, namespaceName, releaseBindingName, group, version, kind, name string,
) (any, error) {
	m.recordCall("GetResourceEvents", namespaceName, releaseBindingName, group, version, kind, name)
	return `{"events":[]}`, nil
}

func (m *MockCoreToolsetHandler) GetResourceLogs(
	ctx context.Context, namespaceName, releaseBindingName, podName, container string, sinceSeconds *int64,
) (any, error) {
	m.recordCall("GetResourceLogs", namespaceName, releaseBindingName, podName, container, sinceSeconds)
	return `{"logEntries":[]}`, nil
}

// Authz role methods

func (m *MockCoreToolsetHandler) ListAuthzRoles(
	ctx context.Context, namespaceName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListAuthzRoles", namespaceName, opts)
	return `[{"name":"role-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetAuthzRole(
	ctx context.Context, namespaceName, roleName string,
) (any, error) {
	m.recordCall("GetAuthzRole", namespaceName, roleName)
	return `{"name":"role-1"}`, nil
}

func (m *MockCoreToolsetHandler) CreateAuthzRole(
	ctx context.Context, namespaceName string, req *gen.CreateNamespaceRoleJSONRequestBody,
) (any, error) {
	m.recordCall("CreateAuthzRole", namespaceName, req)
	return `{"name":"new-role","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateAuthzRole(
	ctx context.Context, namespaceName string, req *gen.UpdateNamespaceRoleJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateAuthzRole", namespaceName, req)
	return `{"name":"updated-role","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteAuthzRole(
	ctx context.Context, namespaceName, roleName string,
) (any, error) {
	m.recordCall("DeleteAuthzRole", namespaceName, roleName)
	return deletedResponse, nil
}

func (m *MockCoreToolsetHandler) ListClusterAuthzRoles(ctx context.Context, opts ListOpts) (any, error) {
	m.recordCall("ListClusterAuthzRoles", opts)
	return `[{"name":"cluster-role-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetClusterAuthzRole(ctx context.Context, roleName string) (any, error) {
	m.recordCall("GetClusterAuthzRole", roleName)
	return `{"name":"cluster-role-1"}`, nil
}

func (m *MockCoreToolsetHandler) CreateClusterAuthzRole(
	ctx context.Context, req *gen.CreateClusterRoleJSONRequestBody,
) (any, error) {
	m.recordCall("CreateClusterAuthzRole", req)
	return `{"name":"new-cluster-role","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateClusterAuthzRole(
	ctx context.Context, req *gen.UpdateClusterRoleJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateClusterAuthzRole", req)
	return `{"name":"updated-cluster-role","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteClusterAuthzRole(ctx context.Context, roleName string) (any, error) {
	m.recordCall("DeleteClusterAuthzRole", roleName)
	return deletedResponse, nil
}

// Authz role binding methods

func (m *MockCoreToolsetHandler) ListAuthzRoleBindings(
	ctx context.Context, namespaceName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListAuthzRoleBindings", namespaceName, opts)
	return `[{"name":"binding-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetAuthzRoleBinding(
	ctx context.Context, namespaceName, bindingName string,
) (any, error) {
	m.recordCall("GetAuthzRoleBinding", namespaceName, bindingName)
	return `{"name":"binding-1"}`, nil
}

func (m *MockCoreToolsetHandler) CreateAuthzRoleBinding(
	ctx context.Context, namespaceName string, req *gen.CreateNamespaceRoleBindingJSONRequestBody,
) (any, error) {
	m.recordCall("CreateAuthzRoleBinding", namespaceName, req)
	return `{"name":"new-binding","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateAuthzRoleBinding(
	ctx context.Context, namespaceName string, req *gen.UpdateNamespaceRoleBindingJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateAuthzRoleBinding", namespaceName, req)
	return `{"name":"updated-binding","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteAuthzRoleBinding(
	ctx context.Context, namespaceName, bindingName string,
) (any, error) {
	m.recordCall("DeleteAuthzRoleBinding", namespaceName, bindingName)
	return deletedResponse, nil
}

func (m *MockCoreToolsetHandler) ListClusterAuthzRoleBindings(ctx context.Context, opts ListOpts) (any, error) {
	m.recordCall("ListClusterAuthzRoleBindings", opts)
	return `[{"name":"cluster-binding-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetClusterAuthzRoleBinding(ctx context.Context, bindingName string) (any, error) {
	m.recordCall("GetClusterAuthzRoleBinding", bindingName)
	return `{"name":"cluster-binding-1"}`, nil
}

func (m *MockCoreToolsetHandler) CreateClusterAuthzRoleBinding(
	ctx context.Context, req *gen.CreateClusterRoleBindingJSONRequestBody,
) (any, error) {
	m.recordCall("CreateClusterAuthzRoleBinding", req)
	return `{"name":"new-cluster-binding","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateClusterAuthzRoleBinding(
	ctx context.Context, req *gen.UpdateClusterRoleBindingJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateClusterAuthzRoleBinding", req)
	return `{"name":"updated-cluster-binding","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteClusterAuthzRoleBinding(ctx context.Context, bindingName string) (any, error) {
	m.recordCall("DeleteClusterAuthzRoleBinding", bindingName)
	return deletedResponse, nil
}

// Authz diagnostics methods

func (m *MockCoreToolsetHandler) EvaluateAuthz(ctx context.Context, requests []gen.EvaluateRequest) (any, error) {
	m.recordCall("EvaluateAuthz", requests)
	return `{"decisions":[{"decision":"allow"}]}`, nil
}

func (m *MockCoreToolsetHandler) ListAuthzActions(ctx context.Context) (any, error) {
	m.recordCall("ListAuthzActions")
	return `{"actions":[{"name":"component:view","lowest_scope":"component"}]}`, nil
}

// Resource methods

func (m *MockCoreToolsetHandler) CreateResource(
	ctx context.Context, namespaceName, projectName string, req *gen.CreateResourceJSONRequestBody,
) (any, error) {
	m.recordCall("CreateResource", namespaceName, projectName, req)
	return `{"name":"new-resource","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) ListResources(
	ctx context.Context, namespaceName, projectName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListResources", namespaceName, projectName, opts)
	return `[{"name":"resource-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetResource(
	ctx context.Context, namespaceName, resourceName string,
) (any, error) {
	m.recordCall("GetResource", namespaceName, resourceName)
	return `{"name":"resource-1"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateResource(
	ctx context.Context, namespaceName string, req *gen.UpdateResourceJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateResource", namespaceName, req)
	return `{"name":"updated-resource","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteResource(
	ctx context.Context, namespaceName, resourceName string,
) (any, error) {
	m.recordCall("DeleteResource", namespaceName, resourceName)
	return deletedResponse, nil
}

// Resource type methods (namespace-scoped)

func (m *MockCoreToolsetHandler) ListResourceTypes(
	ctx context.Context, namespaceName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListResourceTypes", namespaceName, opts)
	return `[{"name":"resource-type-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetResourceType(
	ctx context.Context, namespaceName, rtName string,
) (any, error) {
	m.recordCall("GetResourceType", namespaceName, rtName)
	return `{"name":"resource-type-1"}`, nil
}

func (m *MockCoreToolsetHandler) GetResourceTypeSchema(
	ctx context.Context, namespaceName, rtName string,
) (any, error) {
	m.recordCall("GetResourceTypeSchema", namespaceName, rtName)
	return emptyObjectSchema, nil
}

func (m *MockCoreToolsetHandler) CreateResourceType(
	ctx context.Context, namespaceName string, req *gen.CreateResourceTypeJSONRequestBody,
) (any, error) {
	m.recordCall("CreateResourceType", namespaceName, req)
	return `{"name":"new-resource-type","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateResourceType(
	ctx context.Context, namespaceName string, req *gen.UpdateResourceTypeJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateResourceType", namespaceName, req)
	return `{"name":"updated-resource-type","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteResourceType(
	ctx context.Context, namespaceName, rtName string,
) (any, error) {
	m.recordCall("DeleteResourceType", namespaceName, rtName)
	return deletedResponse, nil
}

// Resource type methods (cluster-scoped)

func (m *MockCoreToolsetHandler) ListClusterResourceTypes(ctx context.Context, opts ListOpts) (any, error) {
	m.recordCall("ListClusterResourceTypes", opts)
	return `[{"name":"cluster-resource-type-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetClusterResourceType(ctx context.Context, crtName string) (any, error) {
	m.recordCall("GetClusterResourceType", crtName)
	return `{"name":"cluster-resource-type-1"}`, nil
}

func (m *MockCoreToolsetHandler) GetClusterResourceTypeSchema(ctx context.Context, crtName string) (any, error) {
	m.recordCall("GetClusterResourceTypeSchema", crtName)
	return emptyObjectSchema, nil
}

func (m *MockCoreToolsetHandler) CreateClusterResourceType(
	ctx context.Context, req *gen.CreateClusterResourceTypeJSONRequestBody,
) (any, error) {
	m.recordCall("CreateClusterResourceType", req)
	return `{"name":"new-cluster-resource-type","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateClusterResourceType(
	ctx context.Context, req *gen.UpdateClusterResourceTypeJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateClusterResourceType", req)
	return `{"name":"updated-cluster-resource-type","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteClusterResourceType(ctx context.Context, crtName string) (any, error) {
	m.recordCall("DeleteClusterResourceType", crtName)
	return deletedResponse, nil
}

// Project type methods (namespace-scoped)

func (m *MockCoreToolsetHandler) ListProjectTypes(
	ctx context.Context, namespaceName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListProjectTypes", namespaceName, opts)
	return `[{"name":"project-type-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetProjectType(
	ctx context.Context, namespaceName, ptName string,
) (any, error) {
	m.recordCall("GetProjectType", namespaceName, ptName)
	return `{"name":"project-type-1"}`, nil
}

func (m *MockCoreToolsetHandler) GetProjectTypeSchema(
	ctx context.Context, namespaceName, ptName string,
) (any, error) {
	m.recordCall("GetProjectTypeSchema", namespaceName, ptName)
	return emptyObjectSchema, nil
}

func (m *MockCoreToolsetHandler) CreateProjectType(
	ctx context.Context, namespaceName string, req *gen.CreateProjectTypeJSONRequestBody,
) (any, error) {
	m.recordCall("CreateProjectType", namespaceName, req)
	return `{"name":"new-project-type","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateProjectType(
	ctx context.Context, namespaceName string, req *gen.UpdateProjectTypeJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateProjectType", namespaceName, req)
	return `{"name":"updated-project-type","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteProjectType(
	ctx context.Context, namespaceName, ptName string,
) (any, error) {
	m.recordCall("DeleteProjectType", namespaceName, ptName)
	return deletedResponse, nil
}

// Project type methods (cluster-scoped)

func (m *MockCoreToolsetHandler) ListClusterProjectTypes(ctx context.Context, opts ListOpts) (any, error) {
	m.recordCall("ListClusterProjectTypes", opts)
	return `[{"name":"cluster-project-type-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetClusterProjectType(ctx context.Context, cptName string) (any, error) {
	m.recordCall("GetClusterProjectType", cptName)
	return `{"name":"cluster-project-type-1"}`, nil
}

func (m *MockCoreToolsetHandler) GetClusterProjectTypeSchema(ctx context.Context, cptName string) (any, error) {
	m.recordCall("GetClusterProjectTypeSchema", cptName)
	return emptyObjectSchema, nil
}

func (m *MockCoreToolsetHandler) CreateClusterProjectType(
	ctx context.Context, req *gen.CreateClusterProjectTypeJSONRequestBody,
) (any, error) {
	m.recordCall("CreateClusterProjectType", req)
	return `{"name":"new-cluster-project-type","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateClusterProjectType(
	ctx context.Context, req *gen.UpdateClusterProjectTypeJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateClusterProjectType", req)
	return `{"name":"updated-cluster-project-type","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteClusterProjectType(ctx context.Context, cptName string) (any, error) {
	m.recordCall("DeleteClusterProjectType", cptName)
	return deletedResponse, nil
}

// ResourceRelease methods

func (m *MockCoreToolsetHandler) ListResourceReleases(
	ctx context.Context, namespaceName, resourceName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListResourceReleases", namespaceName, resourceName, opts)
	return `[{"name":"resource-release-1"}]`, nil
}

func (m *MockCoreToolsetHandler) CreateResourceRelease(
	ctx context.Context, namespaceName string, req *gen.CreateResourceReleaseJSONRequestBody,
) (any, error) {
	m.recordCall("CreateResourceRelease", namespaceName, req)
	return `{"name":"new-resource-release","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) GetResourceRelease(
	ctx context.Context, namespaceName, releaseName string,
) (any, error) {
	m.recordCall("GetResourceRelease", namespaceName, releaseName)
	return `{"name":"resource-release-1"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteResourceRelease(
	ctx context.Context, namespaceName, resourceReleaseName string,
) (any, error) {
	m.recordCall("DeleteResourceRelease", namespaceName, resourceReleaseName)
	return deletedResponse, nil
}

// ProjectRelease methods

func (m *MockCoreToolsetHandler) ListProjectReleases(
	ctx context.Context, namespaceName, projectName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListProjectReleases", namespaceName, projectName, opts)
	return `[{"name":"project-release-1"}]`, nil
}

func (m *MockCoreToolsetHandler) CreateProjectRelease(
	ctx context.Context, namespaceName string, req *gen.CreateProjectReleaseJSONRequestBody,
) (any, error) {
	m.recordCall("CreateProjectRelease", namespaceName, req)
	return `{"name":"new-project-release","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) GetProjectRelease(
	ctx context.Context, namespaceName, releaseName string,
) (any, error) {
	m.recordCall("GetProjectRelease", namespaceName, releaseName)
	return `{"name":"project-release-1"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteProjectRelease(
	ctx context.Context, namespaceName, projectReleaseName string,
) (any, error) {
	m.recordCall("DeleteProjectRelease", namespaceName, projectReleaseName)
	return deletedResponse, nil
}

// ResourceReleaseBinding methods

func (m *MockCoreToolsetHandler) ListResourceReleaseBindings(
	ctx context.Context, namespaceName, resourceName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListResourceReleaseBindings", namespaceName, resourceName, opts)
	return `[{"name":"resource-release-binding-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetResourceReleaseBinding(
	ctx context.Context, namespaceName, bindingName string,
) (any, error) {
	m.recordCall("GetResourceReleaseBinding", namespaceName, bindingName)
	return `{"name":"resource-release-binding-1"}`, nil
}

func (m *MockCoreToolsetHandler) CreateResourceReleaseBinding(
	ctx context.Context, namespaceName string, req *gen.CreateResourceReleaseBindingJSONRequestBody,
) (any, error) {
	m.recordCall("CreateResourceReleaseBinding", namespaceName, req)
	return `{"name":"new-resource-release-binding","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateResourceReleaseBinding(
	ctx context.Context, namespaceName string, req *gen.UpdateResourceReleaseBindingJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateResourceReleaseBinding", namespaceName, req)
	return `{"name":"updated-resource-release-binding","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteResourceReleaseBinding(
	ctx context.Context, namespaceName, bindingName string,
) (any, error) {
	m.recordCall("DeleteResourceReleaseBinding", namespaceName, bindingName)
	return deletedResponse, nil
}

// ReleaseBindingRevision methods

func (m *MockCoreToolsetHandler) ListReleaseBindingRevisions(
	ctx context.Context, namespaceName, componentName, environment, bindingName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListReleaseBindingRevisions", namespaceName, componentName, environment, bindingName, opts)
	return `[{"name":"release-binding-1-r1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetReleaseBindingRevision(
	ctx context.Context, namespaceName, revisionName string,
) (any, error) {
	m.recordCall("GetReleaseBindingRevision", namespaceName, revisionName)
	return `{"name":"release-binding-1-r1"}`, nil
}

func (m *MockCoreToolsetHandler) RollbackReleaseBinding(
	ctx context.Context, namespaceName, bindingName string, revision int64, dryRun bool, message string,
	expectedBindingGeneration int64,
) (any, error) {
	m.recordCall("RollbackReleaseBinding", namespaceName, bindingName, revision, dryRun, message,
		expectedBindingGeneration)
	return `{"revisionName":"release-binding-1-r4"}`, nil
}

// ResourceReleaseBindingRevision methods

func (m *MockCoreToolsetHandler) ListResourceReleaseBindingRevisions(
	ctx context.Context, namespaceName, resourceName, environment, bindingName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListResourceReleaseBindingRevisions", namespaceName, resourceName, environment, bindingName, opts)
	return `[{"name":"resource-release-binding-1-r1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetResourceReleaseBindingRevision(
	ctx context.Context, namespaceName, revisionName string,
) (any, error) {
	m.recordCall("GetResourceReleaseBindingRevision", namespaceName, revisionName)
	return `{"name":"resource-release-binding-1-r1"}`, nil
}

func (m *MockCoreToolsetHandler) RollbackResourceReleaseBinding(
	ctx context.Context, namespaceName, bindingName string, revision int64, dryRun bool, message string,
	expectedBindingGeneration int64,
) (any, error) {
	m.recordCall("RollbackResourceReleaseBinding", namespaceName, bindingName, revision, dryRun, message,
		expectedBindingGeneration)
	return `{"revisionName":"resource-release-binding-1-r3"}`, nil
}

// Endpoint methods

func (m *MockCoreToolsetHandler) CreateEndpoint(
	ctx context.Context, namespaceName, projectName string, req *gen.CreateEndpointJSONRequestBody,
) (any, error) {
	m.recordCall("CreateEndpoint", namespaceName, projectName, req)
	return `{"name":"new-endpoint","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) ListEndpoints(
	ctx context.Context, namespaceName, projectName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListEndpoints", namespaceName, projectName, opts)
	return `[{"name":"endpoint-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetEndpoint(
	ctx context.Context, namespaceName, endpointName string,
) (any, error) {
	m.recordCall("GetEndpoint", namespaceName, endpointName)
	return `{"name":"endpoint-1"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateEndpoint(
	ctx context.Context, namespaceName string, req *gen.UpdateEndpointJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateEndpoint", namespaceName, req)
	return `{"name":"updated-endpoint","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteEndpoint(
	ctx context.Context, namespaceName, endpointName string,
) (any, error) {
	m.recordCall("DeleteEndpoint", namespaceName, endpointName)
	return deletedResponse, nil
}

// Endpoint type methods (namespace-scoped)

func (m *MockCoreToolsetHandler) ListEndpointTypes(
	ctx context.Context, namespaceName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListEndpointTypes", namespaceName, opts)
	return `[{"name":"endpoint-type-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetEndpointType(
	ctx context.Context, namespaceName, etName string,
) (any, error) {
	m.recordCall("GetEndpointType", namespaceName, etName)
	return `{"name":"endpoint-type-1"}`, nil
}

func (m *MockCoreToolsetHandler) GetEndpointTypeSchema(
	ctx context.Context, namespaceName, etName string,
) (any, error) {
	m.recordCall("GetEndpointTypeSchema", namespaceName, etName)
	return emptyObjectSchema, nil
}

func (m *MockCoreToolsetHandler) CreateEndpointType(
	ctx context.Context, namespaceName string, req *gen.CreateEndpointTypeJSONRequestBody,
) (any, error) {
	m.recordCall("CreateEndpointType", namespaceName, req)
	return `{"name":"new-endpoint-type","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateEndpointType(
	ctx context.Context, namespaceName string, req *gen.UpdateEndpointTypeJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateEndpointType", namespaceName, req)
	return `{"name":"updated-endpoint-type","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteEndpointType(
	ctx context.Context, namespaceName, etName string,
) (any, error) {
	m.recordCall("DeleteEndpointType", namespaceName, etName)
	return deletedResponse, nil
}

// Endpoint type methods (cluster-scoped)

func (m *MockCoreToolsetHandler) ListClusterEndpointTypes(ctx context.Context, opts ListOpts) (any, error) {
	m.recordCall("ListClusterEndpointTypes", opts)
	return `[{"name":"cluster-endpoint-type-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetClusterEndpointType(ctx context.Context, cetName string) (any, error) {
	m.recordCall("GetClusterEndpointType", cetName)
	return `{"name":"cluster-endpoint-type-1"}`, nil
}

func (m *MockCoreToolsetHandler) GetClusterEndpointTypeSchema(ctx context.Context, cetName string) (any, error) {
	m.recordCall("GetClusterEndpointTypeSchema", cetName)
	return emptyObjectSchema, nil
}

func (m *MockCoreToolsetHandler) CreateClusterEndpointType(
	ctx context.Context, req *gen.CreateClusterEndpointTypeJSONRequestBody,
) (any, error) {
	m.recordCall("CreateClusterEndpointType", req)
	return `{"name":"new-cluster-endpoint-type","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateClusterEndpointType(
	ctx context.Context, req *gen.UpdateClusterEndpointTypeJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateClusterEndpointType", req)
	return `{"name":"updated-cluster-endpoint-type","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteClusterEndpointType(ctx context.Context, cetName string) (any, error) {
	m.recordCall("DeleteClusterEndpointType", cetName)
	return deletedResponse, nil
}

// EndpointRelease methods

func (m *MockCoreToolsetHandler) ListEndpointReleases(
	ctx context.Context, namespaceName, endpointName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListEndpointReleases", namespaceName, endpointName, opts)
	return `[{"name":"endpoint-release-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetEndpointRelease(
	ctx context.Context, namespaceName, releaseName string,
) (any, error) {
	m.recordCall("GetEndpointRelease", namespaceName, releaseName)
	return `{"name":"endpoint-release-1"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteEndpointRelease(
	ctx context.Context, namespaceName, endpointReleaseName string,
) (any, error) {
	m.recordCall("DeleteEndpointRelease", namespaceName, endpointReleaseName)
	return deletedResponse, nil
}

// EndpointReleaseBinding methods

func (m *MockCoreToolsetHandler) ListEndpointReleaseBindings(
	ctx context.Context, namespaceName, endpointName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListEndpointReleaseBindings", namespaceName, endpointName, opts)
	return `[{"name":"endpoint-release-binding-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetEndpointReleaseBinding(
	ctx context.Context, namespaceName, bindingName string,
) (any, error) {
	m.recordCall("GetEndpointReleaseBinding", namespaceName, bindingName)
	return `{"name":"endpoint-release-binding-1"}`, nil
}

func (m *MockCoreToolsetHandler) CreateEndpointReleaseBinding(
	ctx context.Context, namespaceName string, req *gen.CreateEndpointReleaseBindingJSONRequestBody,
) (any, error) {
	m.recordCall("CreateEndpointReleaseBinding", namespaceName, req)
	return `{"name":"new-endpoint-release-binding","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateEndpointReleaseBinding(
	ctx context.Context, namespaceName string, req *gen.UpdateEndpointReleaseBindingJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateEndpointReleaseBinding", namespaceName, req)
	return `{"name":"updated-endpoint-release-binding","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteEndpointReleaseBinding(
	ctx context.Context, namespaceName, bindingName string,
) (any, error) {
	m.recordCall("DeleteEndpointReleaseBinding", namespaceName, bindingName)
	return deletedResponse, nil
}

// ProjectReleaseBinding methods

func (m *MockCoreToolsetHandler) ListProjectReleaseBindings(
	ctx context.Context, namespaceName, projectName string, opts ListOpts,
) (any, error) {
	m.recordCall("ListProjectReleaseBindings", namespaceName, projectName, opts)
	return `[{"name":"project-release-binding-1"}]`, nil
}

func (m *MockCoreToolsetHandler) GetProjectReleaseBinding(
	ctx context.Context, namespaceName, bindingName string,
) (any, error) {
	m.recordCall("GetProjectReleaseBinding", namespaceName, bindingName)
	return `{"name":"project-release-binding-1"}`, nil
}

func (m *MockCoreToolsetHandler) CreateProjectReleaseBinding(
	ctx context.Context, namespaceName string, req *gen.CreateProjectReleaseBindingJSONRequestBody,
) (any, error) {
	m.recordCall("CreateProjectReleaseBinding", namespaceName, req)
	return `{"name":"new-project-release-binding","action":"created"}`, nil
}

func (m *MockCoreToolsetHandler) UpdateProjectReleaseBinding(
	ctx context.Context, namespaceName string, req *gen.UpdateProjectReleaseBindingJSONRequestBody,
) (any, error) {
	m.recordCall("UpdateProjectReleaseBinding", namespaceName, req)
	return `{"name":"updated-project-release-binding","action":"updated"}`, nil
}

func (m *MockCoreToolsetHandler) DeleteProjectReleaseBinding(
	ctx context.Context, namespaceName, bindingName string,
) (any, error) {
	m.recordCall("DeleteProjectReleaseBinding", namespaceName, bindingName)
	return deletedResponse, nil
}
