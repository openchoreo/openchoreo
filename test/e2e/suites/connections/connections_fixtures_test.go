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
)

var connRunID = fmt.Sprintf("%d", time.Now().UnixNano())

var cpNs = fmt.Sprintf("e2e-conn-%s", connRunID)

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

func platformResourcesYAML(cpNamespace string, environments, projects []string) string {
	promotionPaths := make([]openritiv1alpha1.PromotionPath, 0)

	if len(environments) == 0 {
		promotionPaths = append(promotionPaths, openritiv1alpha1.PromotionPath{
			SourceEnvironmentRef: openritiv1alpha1.EnvironmentRef{Name: "development"},
			TargetEnvironmentRefs: []openritiv1alpha1.TargetEnvironmentRef{{
				Name: "development",
			}},
		})
	} else if len(environments) == 1 {
		promotionPaths = append(promotionPaths, openritiv1alpha1.PromotionPath{
			SourceEnvironmentRef: openritiv1alpha1.EnvironmentRef{Name: environments[0]},
			TargetEnvironmentRefs: []openritiv1alpha1.TargetEnvironmentRef{{
				Name: environments[0],
			}},
		})
	} else {
		for i := 0; i < len(environments)-1; i++ {
			promotionPaths = append(promotionPaths, openritiv1alpha1.PromotionPath{
				SourceEnvironmentRef: openritiv1alpha1.EnvironmentRef{Name: environments[i]},
				TargetEnvironmentRefs: []openritiv1alpha1.TargetEnvironmentRef{{
					Name: environments[i+1],
				}},
			})
		}
	}

	docs := []any{
		&openritiv1alpha1.DeploymentPipeline{
			TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "DeploymentPipeline"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      "default",
				Namespace: cpNamespace,
				Labels: map[string]string{
					"openriti.dev/name": "default",
				},
			},
			Spec: openritiv1alpha1.DeploymentPipelineSpec{PromotionPaths: promotionPaths},
		},
	}

	for _, env := range environments {
		docs = append(docs, &openritiv1alpha1.Environment{
			TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Environment"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      env,
				Namespace: cpNamespace,
				Labels: map[string]string{
					"openriti.dev/name": env,
				},
			},
			Spec: openritiv1alpha1.EnvironmentSpec{
				DataPlaneRef: &openritiv1alpha1.DataPlaneRef{
					Kind: openritiv1alpha1.DataPlaneRefKindClusterDataPlane,
					Name: clusterDataPlane,
				},
				IsProduction: false,
			},
		})
	}

	// deployEnv is the root environment components are deployed into (the first
	// environment in the promotion chain). Each project gets an unpinned
	// ProjectReleaseBinding for it so the Project's cell (DP) namespace is
	// created; the Project controller no longer auto-creates these bindings.
	deployEnv := "development"
	if len(environments) > 0 {
		deployEnv = environments[0]
	}

	for _, proj := range projects {
		docs = append(docs, &openritiv1alpha1.Project{
			TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Project"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      proj,
				Namespace: cpNamespace,
				Labels: map[string]string{
					"openriti.dev/name": proj,
				},
			},
			Spec: openritiv1alpha1.ProjectSpec{
				DeploymentPipelineRef: openritiv1alpha1.DeploymentPipelineRef{Name: "default"},
				Type:                  openritiv1alpha1.ProjectTypeRef{Kind: openritiv1alpha1.ProjectTypeRefKindClusterProjectType, Name: "default"},
			},
		})

		// ProjectReleaseBinding deploys the project to the root environment,
		// creating its cell (DP) namespace. spec.projectRelease is left unset;
		// the Project controller seeds it once the first ProjectRelease is cut.
		docs = append(docs, &openritiv1alpha1.ProjectReleaseBinding{
			TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "ProjectReleaseBinding"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      proj + "-" + deployEnv,
				Namespace: cpNamespace,
				Labels: map[string]string{
					"openriti.dev/project":     proj,
					"openriti.dev/environment": deployEnv,
				},
			},
			Spec: openritiv1alpha1.ProjectReleaseBindingSpec{
				Owner:       openritiv1alpha1.ProjectReleaseBindingOwner{ProjectName: proj},
				Environment: deployEnv,
			},
		})
	}

	return mustYAMLDocs(docs...)
}

type endpointDef struct {
	epType     string
	port       int
	visibility []string
}

type connectionDef struct {
	project    string
	component  string
	endpoint   string
	visibility string
	envURL     string
	envHost    string
	envPort    string
}

// populateEndpoints sets workload endpoints from the given endpoint definitions.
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
		workload.Spec.Endpoints[epName] = openritiv1alpha1.WorkloadEndpoint{
			Protocol:   openritiv1alpha1.EndpointProtocol(ep.epType),
			Port:       int32(ep.port),
			Visibility: visibility,
		}
	}
}

// populateConnections sets workload connections from the given connection definitions.
func populateConnections(workload *openritiv1alpha1.Workload, connections []connectionDef) {
	if len(connections) == 0 {
		return
	}
	endpointConns := make([]openritiv1alpha1.WorkloadConnection, 0, len(connections))
	for _, conn := range connections {
		wc := openritiv1alpha1.WorkloadConnection{
			Project:    conn.project,
			Component:  conn.component,
			Name:       conn.endpoint,
			Visibility: conn.visibility,
			EnvBindings: openritiv1alpha1.ConnectionEnvBindings{
				Address: conn.envURL,
				Host:    conn.envHost,
				Port:    conn.envPort,
			},
		}
		endpointConns = append(endpointConns, wc)
	}
	workload.Spec.Dependencies = &openritiv1alpha1.WorkloadDependencies{
		Endpoints: endpointConns,
	}
}

// componentWithConnectionsYAML returns a Component + Workload pair, with optional connections.
func componentWithConnectionsYAML(
	cpNamespace, project, name, componentType, image string,
	args []string,
	endpoints map[string]endpointDef,
	connections []connectionDef,
) string {
	comp := &openritiv1alpha1.Component{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Component"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: cpNamespace,
			Labels: map[string]string{
				"openriti.dev/name": name,
			},
		},
		Spec: openritiv1alpha1.ComponentSpec{
			Owner: openritiv1alpha1.ComponentOwner{ProjectName: project},
			ComponentType: openritiv1alpha1.ComponentTypeRef{
				Kind: openritiv1alpha1.ComponentTypeRefKindClusterComponentType,
				Name: componentType,
			},
			AutoDeploy: true,
		},
	}

	workload := &openritiv1alpha1.Workload{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Workload"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: cpNamespace,
			Labels: map[string]string{
				"openriti.dev/name": name,
			},
		},
		Spec: openritiv1alpha1.WorkloadSpec{
			Owner: openritiv1alpha1.WorkloadOwner{
				ProjectName:   project,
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
	populateConnections(workload, connections)

	return mustYAMLDocs(comp, workload)
}

// workloadOnlyYAML returns only a Workload resource (for updating an existing component's workload).
func workloadOnlyYAML(
	cpNamespace, project, name, image string,
	args []string,
	endpoints map[string]endpointDef,
	connections []connectionDef,
) string {
	workload := &openritiv1alpha1.Workload{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Workload"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: cpNamespace,
			Labels: map[string]string{
				"openriti.dev/name": name,
			},
		},
		Spec: openritiv1alpha1.WorkloadSpec{
			Owner: openritiv1alpha1.WorkloadOwner{
				ProjectName:   project,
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
	populateConnections(workload, connections)

	return mustYAMLDocs(workload)
}
