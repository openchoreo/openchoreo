// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/yaml"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/releaseline"
)

const (
	openRitiAPIVer     = "openriti.dev/v1alpha1"
	kubernetesAPIVerV1 = "v1"

	projectName = "rl-proj"
	envDev      = "development"
	envStaging  = "staging"

	lineComponentType = "deployment/service"

	componentGreeter = "greeter"
	componentEcho    = "echo"

	// Line names are unique within a namespace, so every line in the suite has its own name.
	lineStable   = "stable"
	lineCanary   = "canary"
	lineEchoMain = "echo-main"

	healthTrait   = "health"
	scalerTrait   = "scaler"
	greeterImage  = "ghcr.io/openriti-platform/samples/greeter-service@sha256:5c67732c99ac3505dbab14c7ec92c33be57904420d62812694c64b56c5f92d40"
	greeterPort   = 9090
	greeterPath   = "/greeter/greet"
	testerLabel   = "app=rl-tester"
	testerName    = "rl-tester"
	testerContain = "tester"

	labelComponent   = "openriti.dev/component"
	labelReleaseLine = "openriti.dev/release-line"
)

// clusterDataPlane is the e2e cluster's data plane. E2E_CLUSTER_DATAPLANE overrides it to run the
// suite against another cluster, such as a local k3d install.
var clusterDataPlane = envOr("E2E_CLUSTER_DATAPLANE", "e2e-shared")

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

var rlRunID = fmt.Sprintf("%d", time.Now().UnixNano())

var cpNs = fmt.Sprintf("e2e-rl-%s", rlRunID)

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

func rawJSON(v any) *runtime.RawExtension {
	data, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("failed to marshal raw extension: %v", err))
	}
	return &runtime.RawExtension{Raw: data}
}

func objectMeta(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name:      name,
		Namespace: cpNs,
		Labels:    map[string]string{"openriti.dev/name": name},
	}
}

// scopedName names the objects of a release line as the controllers do.
func scopedName(component, line, suffix string) string {
	return releaseline.ScopedName(component, line, suffix)
}

func cpNamespaceYAML() string {
	ns := &corev1.Namespace{
		TypeMeta: metav1.TypeMeta{APIVersion: kubernetesAPIVerV1, Kind: "Namespace"},
		ObjectMeta: metav1.ObjectMeta{
			Name:   cpNs,
			Labels: map[string]string{"openriti.dev/control-plane": "true"},
		},
	}
	return mustYAMLDocs(ns)
}

// platformResourcesYAML creates a development → staging pipeline and binds the project to both
// environments, so each gets a data plane namespace.
func platformResourcesYAML() string {
	pipeline := &openritiv1alpha1.DeploymentPipeline{
		TypeMeta:   metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "DeploymentPipeline"},
		ObjectMeta: objectMeta("default"),
		Spec: openritiv1alpha1.DeploymentPipelineSpec{
			PromotionPaths: []openritiv1alpha1.PromotionPath{{
				SourceEnvironmentRef:  openritiv1alpha1.EnvironmentRef{Name: envDev},
				TargetEnvironmentRefs: []openritiv1alpha1.TargetEnvironmentRef{{Name: envStaging}},
			}},
		},
	}
	docs := []any{pipeline}
	for _, env := range []string{envDev, envStaging} {
		docs = append(docs, &openritiv1alpha1.Environment{
			TypeMeta:   metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Environment"},
			ObjectMeta: objectMeta(env),
			Spec: openritiv1alpha1.EnvironmentSpec{
				DataPlaneRef: &openritiv1alpha1.DataPlaneRef{
					Kind: openritiv1alpha1.DataPlaneRefKindClusterDataPlane,
					Name: clusterDataPlane,
				},
			},
		})
	}
	docs = append(docs, &openritiv1alpha1.Project{
		TypeMeta:   metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Project"},
		ObjectMeta: objectMeta(projectName),
		Spec: openritiv1alpha1.ProjectSpec{
			DeploymentPipelineRef: openritiv1alpha1.DeploymentPipelineRef{Name: "default"},
			Type: openritiv1alpha1.ProjectTypeRef{
				Kind: openritiv1alpha1.ProjectTypeRefKindClusterProjectType,
				Name: "default",
			},
		},
	})
	for _, env := range []string{envDev, envStaging} {
		docs = append(docs, &openritiv1alpha1.ProjectReleaseBinding{
			TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "ProjectReleaseBinding"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      projectName + "-" + env,
				Namespace: cpNs,
				Labels: map[string]string{
					"openriti.dev/project":     projectName,
					"openriti.dev/environment": env,
				},
			},
			Spec: openritiv1alpha1.ProjectReleaseBindingSpec{
				Owner:       openritiv1alpha1.ProjectReleaseBindingOwner{ProjectName: projectName},
				Environment: env,
			},
		})
	}
	return mustYAMLDocs(docs...)
}

func lineComponent(name, componentType string, traits []openritiv1alpha1.ComponentTrait) *openritiv1alpha1.Component {
	return &openritiv1alpha1.Component{
		TypeMeta:   metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Component"},
		ObjectMeta: objectMeta(name),
		Spec: openritiv1alpha1.ComponentSpec{
			Owner: openritiv1alpha1.ComponentOwner{ProjectName: projectName},
			ComponentType: openritiv1alpha1.ComponentTypeRef{
				Kind: openritiv1alpha1.ComponentTypeRefKindClusterComponentType,
				Name: componentType,
			},
			AutoDeploy: true,
			Traits:     traits,
		},
	}
}

func releaseLine(name, component string) *openritiv1alpha1.ReleaseLine {
	return &openritiv1alpha1.ReleaseLine{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "ReleaseLine"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: cpNs,
		},
		Spec: openritiv1alpha1.ReleaseLineSpec{
			Owner: openritiv1alpha1.ReleaseLineOwner{ProjectName: projectName, ComponentName: component},
		},
	}
}

// lineWorkload is the greeter Workload of one release line. An empty line gives the Workload of the
// component's main line.
func lineWorkload(component, line string) *openritiv1alpha1.Workload {
	name := component + "-workload"
	if line != "" {
		name = scopedName(component, line, "workload")
	}
	return &openritiv1alpha1.Workload{
		TypeMeta:   metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Workload"},
		ObjectMeta: objectMeta(name),
		Spec: openritiv1alpha1.WorkloadSpec{
			Owner: openritiv1alpha1.WorkloadOwner{
				ProjectName:   projectName,
				ComponentName: component,
				ReleaseLine:   line,
			},
			WorkloadTemplateSpec: openritiv1alpha1.WorkloadTemplateSpec{
				Endpoints: map[string]openritiv1alpha1.WorkloadEndpoint{
					"http": {
						Type:       openritiv1alpha1.EndpointProtocolHTTP,
						Port:       greeterPort,
						Visibility: []openritiv1alpha1.EndpointVisibility{"project", "external"},
					},
				},
				Container: openritiv1alpha1.Container{
					Image: greeterImage,
					Args:  []string{"--port", fmt.Sprint(greeterPort)},
				},
			},
		},
	}
}

// greeterYAML is a component with a readiness probe trait and two release lines, and no Workload
// for its main line yet. stable inherits everything. canary adds a liveness probe to the component's
// health trait, and adds an autoscaler trait of its own.
func greeterYAML() string {
	health := openritiv1alpha1.ComponentTrait{
		Kind:         openritiv1alpha1.TraitRefKindClusterTrait,
		Name:         "health-probes",
		InstanceName: healthTrait,
		Parameters: rawJSON(map[string]any{
			"readiness": map[string]any{
				"enabled": true,
				"handler": map[string]any{"tcpSocket": map[string]any{"port": greeterPort}},
			},
		}),
	}
	comp := lineComponent(componentGreeter, lineComponentType, []openritiv1alpha1.ComponentTrait{health})

	canary := releaseLine(lineCanary, componentGreeter)
	canary.Spec.Traits = []openritiv1alpha1.ComponentTrait{
		{
			Kind:         openritiv1alpha1.TraitRefKindClusterTrait,
			Name:         "health-probes",
			InstanceName: healthTrait,
			Parameters: rawJSON(map[string]any{
				"liveness": map[string]any{
					"enabled": true,
					"handler": map[string]any{"tcpSocket": map[string]any{"port": greeterPort}},
				},
			}),
		},
		{
			Kind:         openritiv1alpha1.TraitRefKindClusterTrait,
			Name:         "horizontal-pod-autoscaler",
			InstanceName: scalerTrait,
			Parameters:   rawJSON(map[string]any{"replicas": map[string]any{"min": 1, "max": 2}}),
		},
	}

	return mustYAMLDocs(
		comp,
		releaseLine(lineStable, componentGreeter),
		canary,
		lineWorkload(componentGreeter, lineStable),
		lineWorkload(componentGreeter, lineCanary),
	)
}

// promotionYAML binds a release of a line to staging.
func promotionYAML(component, line, release string) string {
	rb := &openritiv1alpha1.ReleaseBinding{
		TypeMeta:   metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "ReleaseBinding"},
		ObjectMeta: objectMeta(scopedName(component, line, envStaging)),
		Spec: openritiv1alpha1.ReleaseBindingSpec{
			Owner: openritiv1alpha1.ReleaseBindingOwner{
				ProjectName:   projectName,
				ComponentName: component,
				ReleaseLine:   line,
			},
			Environment: envStaging,
			ReleaseName: release,
		},
	}
	return mustYAMLDocs(rb)
}

// testerPodYAML is a busybox pod in the data plane namespace, used to call the lines' services.
func testerPodYAML(dpNamespace string) string {
	pod := &corev1.Pod{
		TypeMeta: metav1.TypeMeta{APIVersion: kubernetesAPIVerV1, Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      testerName,
			Namespace: dpNamespace,
			Labels: map[string]string{
				"app":                     testerName,
				"openriti.dev/project":    projectName,
				"openriti.dev/managed-by": "e2e-releaselines",
			},
		},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name:    testerContain,
			Image:   "busybox:1.36",
			Command: []string{"sleep", "3600"},
		}}},
	}
	return mustYAMLDocs(pod)
}
