// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
)

const (
	clusterDataPlane   = "e2e-shared"
	openRitiAPIVer     = "openriti.dev/v1alpha1"
	kubernetesAPIVerV1 = "v1"

	projectName = "default"
	envDev      = "development"
	envStaging  = "staging"

	componentTypeService = "deployment/service"

	testerLabel     = "app=gw-tester"
	testerContainer = "tester"

	gwDefaultNS    = "openriti-data-plane"
	gwInternalName = "gateway-internal"

	// Staging environment gateway override.
	stagingGWHost = "e2e-gw-staging.local"
	stagingGWPort = 18080
)

type endpointDef struct {
	epType     string
	port       int
	visibility []string
	basePath   string
}

var runID = fmt.Sprintf("%d", time.Now().UnixNano())

var cpNs = fmt.Sprintf("e2e-gw-%s", runID)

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

	envDevObj := &openritiv1alpha1.Environment{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Environment"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      envDev,
			Namespace: cpNs,
			Labels:    map[string]string{"openriti.dev/name": envDev},
		},
		Spec: openritiv1alpha1.EnvironmentSpec{
			DataPlaneRef: &openritiv1alpha1.DataPlaneRef{
				Kind: openritiv1alpha1.DataPlaneRefKindClusterDataPlane,
				Name: clusterDataPlane,
			},
		},
	}

	// Staging environment with gateway override pointing to gateway-internal.
	envStgObj := &openritiv1alpha1.Environment{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Environment"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      envStaging,
			Namespace: cpNs,
			Labels:    map[string]string{"openriti.dev/name": envStaging},
		},
		Spec: openritiv1alpha1.EnvironmentSpec{
			DataPlaneRef: &openritiv1alpha1.DataPlaneRef{
				Kind: openritiv1alpha1.DataPlaneRefKindClusterDataPlane,
				Name: clusterDataPlane,
			},
			Gateway: openritiv1alpha1.GatewaySpec{
				Ingress: &openritiv1alpha1.GatewayNetworkSpec{
					External: &openritiv1alpha1.GatewayEndpointSpec{
						Name:      gwInternalName,
						Namespace: gwDefaultNS,
						HTTP: &openritiv1alpha1.GatewayListenerSpec{
							Port: stagingGWPort,
							Host: stagingGWHost,
						},
					},
				},
			},
		},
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

	// Binding creation is client-driven: create an unpinned ProjectReleaseBinding
	// for each environment so the data-plane cell namespaces get created.
	docs := []any{pipeline, envDevObj, envStgObj, proj}
	for _, envName := range []string{envDev, envStaging} {
		binding := &openritiv1alpha1.ProjectReleaseBinding{
			TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "ProjectReleaseBinding"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      projectName + "-" + envName,
				Namespace: cpNs,
				Labels: map[string]string{
					"openriti.dev/project":     projectName,
					"openriti.dev/environment": envName,
				},
			},
			Spec: openritiv1alpha1.ProjectReleaseBindingSpec{
				Owner:       openritiv1alpha1.ProjectReleaseBindingOwner{ProjectName: projectName},
				Environment: envName,
			},
		}
		docs = append(docs, binding)
	}

	return mustYAMLDocs(docs...)
}

func componentYAML(name, image string, args []string, endpoints map[string]endpointDef, traits []openritiv1alpha1.ComponentTrait) string {
	comp := &openritiv1alpha1.Component{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Component"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: cpNs,
			Labels:    map[string]string{"openriti.dev/name": name},
		},
		Spec: openritiv1alpha1.ComponentSpec{
			Owner: openritiv1alpha1.ComponentOwner{ProjectName: projectName},
			ComponentType: openritiv1alpha1.ComponentTypeRef{
				Kind: openritiv1alpha1.ComponentTypeRefKindClusterComponentType,
				Name: componentTypeService,
			},
			AutoDeploy: true,
			Traits:     traits,
		},
	}

	workload := &openritiv1alpha1.Workload{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Workload"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: cpNs,
			Labels:    map[string]string{"openriti.dev/name": name},
		},
		Spec: openritiv1alpha1.WorkloadSpec{
			Owner: openritiv1alpha1.WorkloadOwner{
				ProjectName:   projectName,
				ComponentName: name,
			},
			WorkloadTemplateSpec: openritiv1alpha1.WorkloadTemplateSpec{
				Container: openritiv1alpha1.Container{
					Image: image,
					Args:  args,
				},
			},
		},
	}

	populateEndpoints(workload, endpoints)
	return mustYAMLDocs(comp, workload)
}

func populateEndpoints(workload *openritiv1alpha1.Workload, endpoints map[string]endpointDef) {
	if len(endpoints) == 0 {
		return
	}
	workload.Spec.Endpoints = make(map[string]openritiv1alpha1.WorkloadEndpoint, len(endpoints))
	for epName, ep := range endpoints {
		visibility := make([]openritiv1alpha1.EndpointVisibility, 0, len(ep.visibility))
		for _, v := range ep.visibility {
			visibility = append(visibility, openritiv1alpha1.EndpointVisibility(v))
		}
		we := openritiv1alpha1.WorkloadEndpoint{
			Protocol:   openritiv1alpha1.EndpointProtocol(ep.epType),
			Port:       int32(ep.port),
			Visibility: visibility,
		}
		if ep.basePath != "" {
			we.BasePath = ep.basePath
		}
		workload.Spec.Endpoints[epName] = we
	}
}

func releaseBindingYAML(component, releaseName, environment string) string {
	rb := map[string]any{
		"apiVersion": openRitiAPIVer,
		"kind":       "ReleaseBinding",
		"metadata": map[string]any{
			"name":      component + "-" + environment,
			"namespace": cpNs,
		},
		"spec": map[string]any{
			"owner": map[string]any{
				"projectName":   projectName,
				"componentName": component,
			},
			"releaseName": releaseName,
			"environment": environment,
		},
	}
	data, err := yaml.Marshal(rb)
	if err != nil {
		panic(fmt.Sprintf("failed to marshal ReleaseBinding: %v", err))
	}
	return strings.TrimSpace(string(data))
}

func testerPodYAML(dpNamespace string) string {
	pod := &corev1.Pod{
		TypeMeta: metav1.TypeMeta{APIVersion: kubernetesAPIVerV1, Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw-tester",
			Namespace: dpNamespace,
			Labels: map[string]string{
				"app":                     "gw-tester",
				"openriti.dev/project":    projectName,
				"openriti.dev/managed-by": "e2e-gateway",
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
