// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/yaml"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/test/e2e/framework"
)

const (
	clusterDataPlane   = "e2e-shared"
	openRitiAPIVer     = "openriti.dev/v1alpha1"
	kubernetesAPIVerV1 = "v1"

	projectName = "build-proj"
	envDev      = "development"
	envStaging  = "staging"

	giteaNamespace          = framework.Tier3GiteaNamespace
	sampleWorkloadsRepo     = framework.Tier3SampleWorkloadsRepo
	noWorkloadRepo          = framework.Tier3NoWorkloadRepo
	paketoNodeRepo          = framework.Tier3PaketoNodeRepo
	upstreamSampleWorkloads = framework.Tier3UpstreamSampleWorkloads

	// Component / workflow names. Kept short so the rendered Argo Workflow's
	// generated names don't blow past Kubernetes' 63-char DNS label limit.
	componentDockerfile      = "df-svc"
	componentDockerfileReact = "df-spa"
	componentGCP             = "gcp-svc"
	componentPaketo          = "pkt-svc"
	componentBallerina       = "bal-svc"
	componentNoWorkload      = "auto-wl"
	componentExternalRefs    = "extref-svc"
	componentPrivate         = "pvt-svc"
	componentLogs            = "logs-svc"

	releaseBindingSuffix = "-" + envDev

	// Private-repository build scenario. The repo is private, so the build
	// clones it with a GitHub PAT supplied out-of-band (privateRepoPATEnv);
	// the spec self-skips when that env var is empty. The PAT is provisioned
	// as a basic-auth secret through the OpenRiti Secret API (which creates
	// the SecretReference named privateRepoSecretRef and pushes the credentials
	// into the workflow plane's secret store).
	privateRepoPATEnv     = "E2E_GITHUB_PAT"
	privateRepoURL        = "https://github.com/openriti-platform/sample-workloads-private-repo"
	privateRepoAppPath    = "/service-go-greeter"
	privateRepoDockerfile = "/service-go-greeter/Dockerfile"
	privateRepoSecretRef  = "pvt-git-pat-ref"
	privateRepoGitUser    = "openriti"

	testerLabel     = "app=build-tester"
	testerContainer = "tester"
)

var buildRunID = fmt.Sprintf("%d", time.Now().UnixNano())

var cpNs = fmt.Sprintf("e2e-build-%s", buildRunID)

func mustYAMLDocs(objects ...any) string {
	docs := make([]string, 0, len(objects))
	for _, obj := range objects {
		data, err := yaml.Marshal(obj)
		if err != nil {
			panic(fmt.Sprintf("failed to marshal yaml document: %v", err))
		}
		docs = append(docs, strings.TrimSpace(string(data)))
	}
	return strings.Join(docs, "\n---\n")
}

func cpNamespaceYAML() string {
	ns := &corev1.Namespace{
		TypeMeta: metav1.TypeMeta{APIVersion: kubernetesAPIVerV1, Kind: "Namespace"},
		ObjectMeta: metav1.ObjectMeta{
			Name: cpNs,
			Labels: map[string]string{
				"openriti.dev/control-plane": "true",
			},
		},
	}
	return mustYAMLDocs(ns)
}

func platformResourcesYAML() string {
	pipeline := &openritiv1alpha1.DeploymentPipeline{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "DeploymentPipeline"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "default",
			Namespace: cpNs,
			Labels:    map[string]string{"openriti.dev/name": "default"},
		},
		Spec: openritiv1alpha1.DeploymentPipelineSpec{
			PromotionPaths: []openritiv1alpha1.PromotionPath{{
				SourceEnvironmentRef: openritiv1alpha1.EnvironmentRef{Name: envDev},
				TargetEnvironmentRefs: []openritiv1alpha1.TargetEnvironmentRef{
					{Name: envStaging},
				},
			}},
		},
	}
	envs := make([]any, 0, 2)
	for _, name := range []string{envDev, envStaging} {
		envs = append(envs, &openritiv1alpha1.Environment{
			TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Environment"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: cpNs,
				Labels:    map[string]string{"openriti.dev/name": name},
			},
			Spec: openritiv1alpha1.EnvironmentSpec{
				DataPlaneRef: &openritiv1alpha1.DataPlaneRef{
					Kind: openritiv1alpha1.DataPlaneRefKindClusterDataPlane,
					Name: clusterDataPlane,
				},
			},
		})
	}
	proj := &openritiv1alpha1.Project{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Project"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      projectName,
			Namespace: cpNs,
			Labels:    map[string]string{"openriti.dev/name": projectName},
		},
		Spec: openritiv1alpha1.ProjectSpec{
			DeploymentPipelineRef: openritiv1alpha1.DeploymentPipelineRef{Name: "default"},
			Type:                  openritiv1alpha1.ProjectTypeRef{Kind: openritiv1alpha1.ProjectTypeRefKindClusterProjectType, Name: "default"},
		},
	}
	// ProjectReleaseBinding deploys the project to the development environment,
	// creating its cell (DP) namespace. spec.projectRelease is left unset; the
	// Project controller seeds it once the first ProjectRelease is cut.
	binding := &openritiv1alpha1.ProjectReleaseBinding{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "ProjectReleaseBinding"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      projectName + "-" + envDev,
			Namespace: cpNs,
			Labels: map[string]string{
				"openriti.dev/project":     projectName,
				"openriti.dev/environment": envDev,
			},
		},
		Spec: openritiv1alpha1.ProjectReleaseBindingSpec{
			Owner:       openritiv1alpha1.ProjectReleaseBindingOwner{ProjectName: projectName},
			Environment: envDev,
		},
	}
	docs := []any{pipeline}
	docs = append(docs, envs...)
	docs = append(docs, proj, binding)
	return mustYAMLDocs(docs...)
}

// buildComponentYAML returns a Component CR with the given builder workflow
// configured. The Component uses autoDeploy=true so the build pipeline's
// generated Workload triggers a ComponentRelease + ReleaseBinding automatically.
func buildComponentYAML(name, componentType, workflowName, gitURL, appPath, dockerfilePath string) string {
	params := map[string]any{
		"repository": map[string]any{
			"url":     gitURL,
			"appPath": appPath,
			"revision": map[string]any{
				"branch": "main",
			},
		},
	}
	if dockerfilePath != "" {
		params["docker"] = map[string]any{
			"context":  appPath,
			"filePath": dockerfilePath,
		}
	}
	// RawExtension.Raw is JSON, not YAML — using sigs.k8s.io/yaml.Marshal here
	// produces YAML bytes which RawExtension.MarshalJSON later rejects with
	// "cannot convert RawExtension with unrecognized content type to unstructured".
	raw, err := json.Marshal(params)
	if err != nil {
		panic(err)
	}
	comp := &openritiv1alpha1.Component{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Component"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: cpNs,
			Labels: map[string]string{
				"openriti.dev/name":      name,
				"openriti.dev/project":   projectName,
				"openriti.dev/component": name,
			},
		},
		Spec: openritiv1alpha1.ComponentSpec{
			Owner: openritiv1alpha1.ComponentOwner{ProjectName: projectName},
			ComponentType: openritiv1alpha1.ComponentTypeRef{
				Kind: openritiv1alpha1.ComponentTypeRefKindClusterComponentType,
				Name: componentType,
			},
			AutoDeploy: true,
			Workflow: &openritiv1alpha1.ComponentWorkflowConfig{
				Kind:       openritiv1alpha1.WorkflowRefKindClusterWorkflow,
				Name:       workflowName,
				Parameters: &runtime.RawExtension{Raw: raw},
			},
		},
	}
	return mustYAMLDocs(comp)
}

// workflowRunYAML pairs with buildComponentYAML to actually kick off the build.
// The Component carries the workflow config for `autoDeploy`/`autoBuild`
// bookkeeping; the WorkflowRun is the active trigger.
func workflowRunYAML(componentName, runName, workflowName, gitURL, appPath, dockerfilePath string) string {
	params := map[string]any{
		"repository": map[string]any{
			"url":     gitURL,
			"appPath": appPath,
			"revision": map[string]any{
				"branch": "main",
			},
		},
	}
	if dockerfilePath != "" {
		params["docker"] = map[string]any{
			"context":  appPath,
			"filePath": dockerfilePath,
		}
	}
	// RawExtension.Raw is JSON, not YAML — using sigs.k8s.io/yaml.Marshal here
	// produces YAML bytes which RawExtension.MarshalJSON later rejects with
	// "cannot convert RawExtension with unrecognized content type to unstructured".
	raw, err := json.Marshal(params)
	if err != nil {
		panic(err)
	}
	wfr := &openritiv1alpha1.WorkflowRun{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "WorkflowRun"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      runName,
			Namespace: cpNs,
			Labels: map[string]string{
				"openriti.dev/project":   projectName,
				"openriti.dev/component": componentName,
			},
		},
		Spec: openritiv1alpha1.WorkflowRunSpec{
			Workflow: openritiv1alpha1.WorkflowRunConfig{
				Kind:       openritiv1alpha1.WorkflowRefKindClusterWorkflow,
				Name:       workflowName,
				Parameters: &runtime.RawExtension{Raw: raw},
			},
		},
	}
	return mustYAMLDocs(wfr)
}

// privateRepoBuildParams builds the dockerfile-builder parameter map for a
// private repository: same shape as buildComponentYAML's params plus the
// repository.secretRef that points the build at the SecretReference.
func privateRepoBuildParams(secretRef string) map[string]any {
	return map[string]any{
		"repository": map[string]any{
			"url":       privateRepoURL,
			"appPath":   privateRepoAppPath,
			"secretRef": secretRef,
			"revision":  map[string]any{"branch": "main"},
		},
		"docker": map[string]any{
			"context":  privateRepoAppPath,
			"filePath": privateRepoDockerfile,
		},
	}
}

// privateRepoComponentYAML returns the Component for the private-repo build.
// autoDeploy is false because the scenario only validates the build (logs +
// success), not the downstream deployment chain.
func privateRepoComponentYAML(name, secretRef string) string {
	raw, err := json.Marshal(privateRepoBuildParams(secretRef))
	if err != nil {
		panic(err)
	}
	comp := &openritiv1alpha1.Component{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Component"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: cpNs,
			Labels: map[string]string{
				"openriti.dev/name":      name,
				"openriti.dev/project":   projectName,
				"openriti.dev/component": name,
			},
		},
		Spec: openritiv1alpha1.ComponentSpec{
			Owner: openritiv1alpha1.ComponentOwner{ProjectName: projectName},
			ComponentType: openritiv1alpha1.ComponentTypeRef{
				Kind: openritiv1alpha1.ComponentTypeRefKindClusterComponentType,
				Name: "deployment/service",
			},
			AutoDeploy: false,
			Workflow: &openritiv1alpha1.ComponentWorkflowConfig{
				Kind:       openritiv1alpha1.WorkflowRefKindClusterWorkflow,
				Name:       "dockerfile-builder",
				Parameters: &runtime.RawExtension{Raw: raw},
			},
		},
	}
	return mustYAMLDocs(comp)
}

// privateRepoWorkflowRunYAML returns the WorkflowRun that triggers the
// private-repo build. The WorkflowRun parameters carry repository.secretRef,
// which the rendered Argo Workflow resolves to render the git ExternalSecret.
func privateRepoWorkflowRunYAML(componentName, runName, secretRef string) string {
	raw, err := json.Marshal(privateRepoBuildParams(secretRef))
	if err != nil {
		panic(err)
	}
	wfr := &openritiv1alpha1.WorkflowRun{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "WorkflowRun"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      runName,
			Namespace: cpNs,
			Labels: map[string]string{
				"openriti.dev/project":   projectName,
				"openriti.dev/component": componentName,
			},
		},
		Spec: openritiv1alpha1.WorkflowRunSpec{
			Workflow: openritiv1alpha1.WorkflowRunConfig{
				Kind:       openritiv1alpha1.WorkflowRefKindClusterWorkflow,
				Name:       "dockerfile-builder",
				Parameters: &runtime.RawExtension{Raw: raw},
			},
		},
	}
	return mustYAMLDocs(wfr)
}

// testerPodYAML returns a busybox pod used as the source of in-cluster
// reachability probes against rendered Services.
func testerPodYAML(dpNamespace string) string {
	pod := &corev1.Pod{
		TypeMeta: metav1.TypeMeta{APIVersion: kubernetesAPIVerV1, Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "build-tester",
			Namespace: dpNamespace,
			Labels: map[string]string{
				"app":                     "build-tester",
				"openriti.dev/project":    projectName,
				"openriti.dev/managed-by": "e2e-build",
			},
		},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name:    testerContainer,
			Image:   "busybox:1.36",
			Command: []string{"sleep", "3600"},
		}}},
	}
	return mustYAMLDocs(pod)
}

// externalRefsFixtureYAML returns a SecretReference + Workflow + WorkflowRun
// triple used by the externalrefs-in-cel spec. The Workflow's runTemplate
// emits a trivial Argo Workflow whose top-level metadata carries a label
// populated from `${externalRefs['app-config'].spec.refreshInterval}`. We then
// kubectl-get that rendered Argo Workflow and assert the label matches the
// SecretReference's refreshInterval — proving the externalRef spec landed in
// the CEL context.
//
// We deliberately bind to a benign field (refreshInterval) rather than
// fabricating a custom value because SecretReference's schema is fixed.
func externalRefsFixtureYAML() string {
	secretRefName := componentExternalRefs + "-ref"
	wfName := componentExternalRefs + "-wf"
	runName := componentExternalRefs + "-run-01"

	secretRef := map[string]any{
		"apiVersion": openRitiAPIVer,
		"kind":       "SecretReference",
		"metadata": map[string]any{
			"name":      secretRefName,
			"namespace": cpNs,
			"labels":    map[string]string{"openriti.dev/managed-by": "e2e-build"},
		},
		"spec": map[string]any{
			"template":        map[string]any{"type": "Opaque"},
			"refreshInterval": "7m42s",
			"data": []any{map[string]any{
				"secretKey": "marker",
				"remoteRef": map[string]any{"key": "secret/data/e2e/marker"},
			}},
		},
	}

	workflow := map[string]any{
		"apiVersion": openRitiAPIVer,
		"kind":       "Workflow",
		"metadata": map[string]any{
			"name":      wfName,
			"namespace": cpNs,
		},
		"spec": map[string]any{
			"workflowPlaneRef":   map[string]any{"kind": "ClusterWorkflowPlane", "name": "default"},
			"ttlAfterCompletion": "1h",
			"externalRefs": []any{map[string]any{
				"id":         "app-config",
				"apiVersion": openRitiAPIVer,
				"kind":       "SecretReference",
				"name":       secretRefName,
			}},
			"runTemplate": map[string]any{
				"apiVersion": "argoproj.io/v1alpha1",
				"kind":       "Workflow",
				"metadata": map[string]any{
					"name":      "${metadata.workflowRunName}",
					"namespace": "${metadata.namespace}",
					"labels": map[string]any{
						"openriti.dev/e2e-cel-probe": "${externalRefs['app-config'].spec.refreshInterval}",
					},
				},
				"spec": map[string]any{
					"entrypoint": "echo",
					"templates": []any{map[string]any{
						"name": "echo",
						"container": map[string]any{
							"image": "busybox:1.36",
							"command": []any{
								"sh", "-c", "echo cel-probe complete",
							},
						},
					}},
				},
			},
		},
	}

	wfRun := map[string]any{
		"apiVersion": openRitiAPIVer,
		"kind":       "WorkflowRun",
		"metadata": map[string]any{
			"name":      runName,
			"namespace": cpNs,
			"labels": map[string]string{
				"openriti.dev/managed-by": "e2e-build",
			},
		},
		"spec": map[string]any{
			"workflow": map[string]any{
				"kind": "Workflow",
				"name": wfName,
			},
		},
	}

	return mustYAMLDocs(secretRef, workflow, wfRun)
}
