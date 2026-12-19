// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package endpointreleasebinding

import (
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
)

const (
	testNamespace = "default"
	testProject   = "shop"
	testEnvName   = "dev"
	testEndpoint  = "greeter-api"
	testRelease   = "greeter-api-abc123"
	testLine      = "next"
)

// weightedRouteTemplate renders one HTTPRoute whose backendRefs carry every
// resolved backend's Service, port, and weight.
const weightedRouteTemplate = `{
  "apiVersion": "gateway.networking.k8s.io/v1",
  "kind": "HTTPRoute",
  "metadata": {"name": "${metadata.name}", "namespace": "${metadata.namespace}", "labels": "${metadata.labels}"},
  "spec": {"rules": [{"backendRefs": "${backends.map(b, {\"name\": b.serviceName, \"port\": b.port, \"weight\": b.weight})}"}]}
}`

// projectServiceTemplate renders, for project visibility, a Service in front
// of the first backend's pods: what an EndpointType serving the project scope
// renders in place of the component's own Service.
const projectServiceTemplate = `{
  "apiVersion": "v1",
  "kind": "Service",
  "metadata": {"name": "${metadata.name}", "namespace": "${metadata.namespace}", "labels": "${metadata.labels}"},
  "spec": {
    "selector": "${backends[0].podSelectors}",
    "ports": [{"name": "http", "port": "${backends[0].port}", "targetPort": "${backends[0].targetPort}"}]
  }
}`

// withProjectService makes the release's type render projectServiceTemplate
// for project visibility, and resolve urls.project to that Service only when
// the Endpoint lists project.
func withProjectService(release *openritiv1alpha1.EndpointRelease) *openritiv1alpha1.EndpointRelease {
	spec := &release.Spec.EndpointType.Spec
	spec.Resources = append(spec.Resources, openritiv1alpha1.ResourceTemplate{
		ID:          "service",
		IncludeWhen: `${"project" in visibility}`,
		Template:    &runtime.RawExtension{Raw: []byte(projectServiceTemplate)},
	})
	spec.URLs = &openritiv1alpha1.EndpointTypeURLs{
		Project: &openritiv1alpha1.EndpointURLTemplate{
			IncludeWhen: `${"project" in visibility}`,
			Scheme:      "http",
			Host:        "${metadata.name}.${metadata.namespace}.svc.cluster.local",
			Port:        "${backends[0].port}",
		},
	}
	return release
}

func newBinding(name, release string) *openritiv1alpha1.EndpointReleaseBinding {
	return &openritiv1alpha1.EndpointReleaseBinding{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace},
		Spec: openritiv1alpha1.EndpointReleaseBindingSpec{
			Owner: openritiv1alpha1.EndpointReleaseBindingOwner{
				ProjectName:  testProject,
				EndpointName: testEndpoint,
			},
			Environment:     testEnvName,
			EndpointRelease: release,
		},
	}
}

func componentBackend(name, component string, weight int32) openritiv1alpha1.EndpointBackendRef {
	return openritiv1alpha1.EndpointBackendRef{
		Name:      name,
		Kind:      openritiv1alpha1.EndpointBackendKindComponent,
		Component: &openritiv1alpha1.EndpointComponentBackend{Name: component, Endpoint: "http"},
		Weight:    ptr.To(weight),
	}
}

func newRelease(name string, backends ...openritiv1alpha1.EndpointBackendRef) *openritiv1alpha1.EndpointRelease {
	return &openritiv1alpha1.EndpointRelease{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace},
		Spec: openritiv1alpha1.EndpointReleaseSpec{
			Owner: openritiv1alpha1.EndpointReleaseOwner{ProjectName: testProject, EndpointName: testEndpoint},
			EndpointType: openritiv1alpha1.EndpointReleaseEndpointType{
				Kind: openritiv1alpha1.EndpointTypeRefKindClusterEndpointType,
				Name: "weighted-route",
				Spec: openritiv1alpha1.EndpointTypeSpec{
					Resources: []openritiv1alpha1.ResourceTemplate{{
						ID:       "route",
						Template: &runtime.RawExtension{Raw: []byte(weightedRouteTemplate)},
					}},
				},
			},
			Visibility:  []openritiv1alpha1.EndpointVisibility{openritiv1alpha1.EndpointVisibilityExternal},
			BackendRefs: backends,
		},
	}
}

func newEnvironment() *openritiv1alpha1.Environment {
	return &openritiv1alpha1.Environment{
		ObjectMeta: metav1.ObjectMeta{Name: testEnvName, Namespace: testNamespace},
		Spec: openritiv1alpha1.EnvironmentSpec{
			DataPlaneRef: &openritiv1alpha1.DataPlaneRef{
				Kind: openritiv1alpha1.DataPlaneRefKindDataPlane,
				Name: "primary",
			},
		},
	}
}

func newDataPlane() *openritiv1alpha1.DataPlane {
	return &openritiv1alpha1.DataPlane{ObjectMeta: metav1.ObjectMeta{Name: "primary", Namespace: testNamespace}}
}

func newProject() *openritiv1alpha1.Project {
	return &openritiv1alpha1.Project{
		ObjectMeta: metav1.ObjectMeta{Name: testProject, Namespace: testNamespace},
		Spec: openritiv1alpha1.ProjectSpec{
			DeploymentPipelineRef: openritiv1alpha1.DeploymentPipelineRef{Name: "default"},
			Type:                  openritiv1alpha1.ProjectTypeRef{Name: "default"},
		},
	}
}

func newEndpointCR() *openritiv1alpha1.Endpoint {
	return &openritiv1alpha1.Endpoint{
		ObjectMeta: metav1.ObjectMeta{Name: testEndpoint, Namespace: testNamespace},
		Spec: openritiv1alpha1.EndpointSpec{
			Owner:       openritiv1alpha1.EndpointOwner{ProjectName: testProject},
			Type:        openritiv1alpha1.EndpointTypeRef{Kind: openritiv1alpha1.EndpointTypeRefKindClusterEndpointType, Name: "weighted-route"},
			Visibility:  []openritiv1alpha1.EndpointVisibility{openritiv1alpha1.EndpointVisibilityExternal},
			BackendRefs: []openritiv1alpha1.EndpointBackendRef{componentBackend("stable", "greeter", 1)},
		},
	}
}

// deployedComponent returns a ReleaseBinding reporting an in-cluster address
// for the component's "http" endpoint in serviceNamespace.
func deployedComponent(component, serviceNamespace string) *openritiv1alpha1.ReleaseBinding {
	return &openritiv1alpha1.ReleaseBinding{
		ObjectMeta: metav1.ObjectMeta{Name: component + "-" + testEnvName, Namespace: testNamespace},
		Spec: openritiv1alpha1.ReleaseBindingSpec{
			Owner:       openritiv1alpha1.ReleaseBindingOwner{ProjectName: testProject, ComponentName: component},
			Environment: testEnvName,
			ReleaseName: component + "-release",
		},
		Status: openritiv1alpha1.ReleaseBindingStatus{
			Endpoints: []openritiv1alpha1.EndpointURLStatus{{
				Name: "http",
				Type: openritiv1alpha1.EndpointProtocolHTTP,
				ServiceURL: &openritiv1alpha1.EndpointURL{
					Scheme: "http",
					Host:   fmt.Sprintf("%s-svc.%s.svc.cluster.local", component, serviceNamespace),
					Port:   8080,
				},
			}},
		},
	}
}

// renderedWithoutService returns a ReleaseBinding of the "greeter" component
// that has computed its endpoints for its current spec without reporting a
// Service for its "http" endpoint, as for a ComponentType that leaves Services
// to Endpoints. It carries no conditions: whether it is synced does not matter.
func renderedWithoutService() *openritiv1alpha1.ReleaseBinding {
	rb := deployedComponent("greeter", "")
	rb.Generation = 1
	rb.Status.Endpoints = nil
	rb.Status.EndpointsObservedGeneration = 1
	return rb
}

// lineBackend returns a Component backend, named after testLine, routing to
// the "greeter" component's testLine.
func lineBackend(weight int32) openritiv1alpha1.EndpointBackendRef {
	ref := componentBackend(testLine, "greeter", weight)
	ref.Component.ReleaseLine = testLine
	return ref
}

// newReleaseLine returns the component's ReleaseLine named testLine.
func newReleaseLine(component string) *openritiv1alpha1.ReleaseLine {
	return &openritiv1alpha1.ReleaseLine{
		ObjectMeta: metav1.ObjectMeta{Name: testLine, Namespace: testNamespace, UID: types.UID(component + "-" + testLine + "-uid")},
		Spec: openritiv1alpha1.ReleaseLineSpec{
			Owner: openritiv1alpha1.ReleaseLineOwner{ProjectName: testProject, ComponentName: component},
		},
	}
}

// deployedLine returns the ReleaseBinding of the component's testLine,
// reporting its own Service for the "http" endpoint in serviceNamespace.
func deployedLine(component, serviceNamespace string) *openritiv1alpha1.ReleaseBinding {
	rb := deployedComponent(component, serviceNamespace)
	rb.Name = component + "-" + testLine + "-" + testEnvName
	rb.Spec.Owner.ReleaseLine = testLine
	rb.Spec.ReleaseName = component + "-" + testLine + "-release"
	rb.Status.Endpoints[0].ServiceURL.Host = fmt.Sprintf("%s-%s-svc.%s.svc.cluster.local", component, testLine, serviceNamespace)
	return rb
}

// releaseBindingInputs returns the Component and ComponentRelease a
// ReleaseBinding fixture deploys: the component, with a fixed UID, and, when
// the binding names one, a release whose "http" workload endpoint listens on
// 9090, so a test can tell the container port a policy opens from the Service
// port a route targets.
func releaseBindingInputs(rb *openritiv1alpha1.ReleaseBinding) []client.Object {
	component := rb.Spec.Owner.ComponentName
	objs := []client.Object{
		&openritiv1alpha1.Component{
			ObjectMeta: metav1.ObjectMeta{Name: component, Namespace: testNamespace, UID: types.UID(component + "-uid")},
			Spec: openritiv1alpha1.ComponentSpec{
				Owner: openritiv1alpha1.ComponentOwner{ProjectName: testProject},
			},
		},
	}
	if rb.Spec.ReleaseName == "" {
		return objs
	}
	return append(objs,
		&openritiv1alpha1.ComponentRelease{
			ObjectMeta: metav1.ObjectMeta{Name: rb.Spec.ReleaseName, Namespace: testNamespace},
			Spec: openritiv1alpha1.ComponentReleaseSpec{
				Owner: openritiv1alpha1.ComponentReleaseOwner{
					ProjectName: testProject, ComponentName: component, ReleaseLine: rb.Spec.Owner.ReleaseLine,
				},
				Workload: openritiv1alpha1.WorkloadTemplateSpec{
					Container: openritiv1alpha1.Container{Image: "greeter"},
					Endpoints: map[string]openritiv1alpha1.WorkloadEndpoint{
						"http": {Protocol: openritiv1alpha1.EndpointProtocolHTTP, Port: 9090},
					},
				},
			},
		})
}
