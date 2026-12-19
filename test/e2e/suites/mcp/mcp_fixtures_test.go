// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
)

const (
	clusterDataPlane = "e2e-shared"
	openRitiAPIVer   = "openriti.dev/v1alpha1"
)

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

// cpNamespaceYAML renders a control-plane namespace (labelled so the
// openriti-api recognises it as a CP namespace). Used by the authorization
// cases that need additional namespaces beyond the suite's primary mcpNs.
func cpNamespaceYAML(ns string) string {
	return fmt.Sprintf(`apiVersion: v1
kind: Namespace
metadata:
  name: %s
  labels:
    openriti.dev/control-plane: "true"
`, ns)
}

func platformResourcesYAML(cpNamespace string, environments []string, projects []string) string {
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
	}

	return mustYAMLDocs(docs...)
}

// projectReleaseBindingYAML renders an unpinned ProjectReleaseBinding that
// deploys the given project to the given environment, creating its cell (DP)
// namespace. The MCP create_project tool does not author bindings, so the
// suite applies this after the project is created. spec.projectRelease is left
// unset; the Project controller seeds it once the first ProjectRelease is cut.
func projectReleaseBindingYAML(cpNamespace, project, environment string) string {
	binding := &openritiv1alpha1.ProjectReleaseBinding{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "ProjectReleaseBinding"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      project + "-" + environment,
			Namespace: cpNamespace,
			Labels: map[string]string{
				"openriti.dev/project":     project,
				"openriti.dev/environment": environment,
			},
		},
		Spec: openritiv1alpha1.ProjectReleaseBindingSpec{
			Owner:       openritiv1alpha1.ProjectReleaseBindingOwner{ProjectName: project},
			Environment: environment,
		},
	}
	return mustYAMLDocs(binding)
}
