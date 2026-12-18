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
	projectName        = "proj1"
	environmentName    = "development"
	componentName      = "secret-app"
)

var secretsRunID = fmt.Sprintf("%d", time.Now().UnixNano())

var cpNs = fmt.Sprintf("e2e-secrets-%s", secretsRunID)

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
	docs := []any{
		&openritiv1alpha1.DeploymentPipeline{
			TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "DeploymentPipeline"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      "default",
				Namespace: cpNs,
				Labels: map[string]string{
					"openriti.dev/name": "default",
				},
			},
			Spec: openritiv1alpha1.DeploymentPipelineSpec{
				PromotionPaths: []openritiv1alpha1.PromotionPath{
					{
						SourceEnvironmentRef:  openritiv1alpha1.EnvironmentRef{Name: environmentName},
						TargetEnvironmentRefs: []openritiv1alpha1.TargetEnvironmentRef{{Name: "staging"}},
					},
				},
			},
		},
		&openritiv1alpha1.Environment{
			TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Environment"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      environmentName,
				Namespace: cpNs,
				Labels: map[string]string{
					"openriti.dev/name": environmentName,
				},
			},
			Spec: openritiv1alpha1.EnvironmentSpec{
				DataPlaneRef: &openritiv1alpha1.DataPlaneRef{
					Kind: openritiv1alpha1.DataPlaneRefKindClusterDataPlane,
					Name: clusterDataPlane,
				},
				IsProduction: false,
			},
		},
		&openritiv1alpha1.Environment{
			TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Environment"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      "staging",
				Namespace: cpNs,
				Labels: map[string]string{
					"openriti.dev/name": "staging",
				},
			},
			Spec: openritiv1alpha1.EnvironmentSpec{
				DataPlaneRef: &openritiv1alpha1.DataPlaneRef{
					Kind: openritiv1alpha1.DataPlaneRefKindClusterDataPlane,
					Name: clusterDataPlane,
				},
				IsProduction: false,
			},
		},
		&openritiv1alpha1.Project{
			TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Project"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      projectName,
				Namespace: cpNs,
				Labels: map[string]string{
					"openriti.dev/name": projectName,
				},
			},
			Spec: openritiv1alpha1.ProjectSpec{
				DeploymentPipelineRef: openritiv1alpha1.DeploymentPipelineRef{Name: "default"},
				Type:                  openritiv1alpha1.ProjectTypeRef{Kind: openritiv1alpha1.ProjectTypeRefKindClusterProjectType, Name: "default"},
			},
		},
		// ProjectReleaseBinding deploys the project to the development environment,
		// creating its cell (DP) namespace. spec.projectRelease is left unset; the
		// Project controller seeds it once the first ProjectRelease is cut.
		&openritiv1alpha1.ProjectReleaseBinding{
			TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "ProjectReleaseBinding"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      projectName + "-" + environmentName,
				Namespace: cpNs,
				Labels: map[string]string{
					"openriti.dev/project":     projectName,
					"openriti.dev/environment": environmentName,
				},
			},
			Spec: openritiv1alpha1.ProjectReleaseBindingSpec{
				Owner:       openritiv1alpha1.ProjectReleaseBindingOwner{ProjectName: projectName},
				Environment: environmentName,
			},
		},
	}
	return mustYAMLDocs(docs...)
}

func secretReferenceYAML(name, namespace, secretKey, remoteKey string) string {
	sr := &openritiv1alpha1.SecretReference{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "SecretReference"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels: map[string]string{
				"openriti.dev/name": name,
			},
		},
		Spec: openritiv1alpha1.SecretReferenceSpec{
			Template: openritiv1alpha1.SecretTemplate{
				Type: "Opaque",
			},
			Data: []openritiv1alpha1.SecretDataSource{
				{
					SecretKey: secretKey,
					RemoteRef: openritiv1alpha1.RemoteReference{
						Key: remoteKey,
					},
				},
			},
		},
	}
	return mustYAMLDocs(sr)
}

func componentAndWorkloadYAML() string {
	comp := &openritiv1alpha1.Component{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Component"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      componentName,
			Namespace: cpNs,
			Labels: map[string]string{
				"openriti.dev/name": componentName,
			},
		},
		Spec: openritiv1alpha1.ComponentSpec{
			Owner: openritiv1alpha1.ComponentOwner{ProjectName: projectName},
			ComponentType: openritiv1alpha1.ComponentTypeRef{
				Kind: openritiv1alpha1.ComponentTypeRefKindClusterComponentType,
				Name: "deployment/worker",
			},
			AutoDeploy: true,
		},
	}

	workload := &openritiv1alpha1.Workload{
		TypeMeta: metav1.TypeMeta{APIVersion: openRitiAPIVer, Kind: "Workload"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      componentName,
			Namespace: cpNs,
			Labels: map[string]string{
				"openriti.dev/name": componentName,
			},
		},
		Spec: openritiv1alpha1.WorkloadSpec{
			Owner: openritiv1alpha1.WorkloadOwner{
				ProjectName:   projectName,
				ComponentName: componentName,
			},
			WorkloadTemplateSpec: openritiv1alpha1.WorkloadTemplateSpec{
				Container: openritiv1alpha1.Container{
					Image:   "busybox:1.36",
					Command: []string{"sh", "-c"},
					Args:    []string{"sleep 3600"},
					Env: []openritiv1alpha1.EnvVar{
						{
							Key: "APP_USERNAME",
							ValueFrom: &openritiv1alpha1.EnvVarValueFrom{
								SecretKeyRef: &openritiv1alpha1.SecretKeyRef{
									Name: "env-secret",
									Key:  "APP_USERNAME",
								},
							},
						},
					},
					Files: []openritiv1alpha1.FileVar{
						{
							Key:       "password.txt",
							MountPath: "/etc/secrets",
							ValueFrom: &openritiv1alpha1.EnvVarValueFrom{
								SecretKeyRef: &openritiv1alpha1.SecretKeyRef{
									Name: "file-secret",
									Key:  "password.txt",
								},
							},
						},
					},
				},
			},
		},
	}

	return mustYAMLDocs(comp, workload)
}
