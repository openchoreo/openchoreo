// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// TargetPlane constants define which plane resources should be deployed to.
const (
	// TargetPlaneDataPlane indicates resources should be deployed to the data plane.
	TargetPlaneDataPlane = "dataplane"

	// TargetPlaneObservabilityPlane indicates resources should be deployed to the observability plane.
	TargetPlaneObservabilityPlane = "observabilityplane"
)

// ValidationRule defines a CEL-based validation rule evaluated during rendering.
type ValidationRule struct {
	// Rule is a CEL expression wrapped in ${...} that must evaluate to true.
	// Uses the same syntax as includeWhen and where fields.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Pattern=`^\$\{[\s\S]+\}\s*$`
	Rule string `json:"rule"`

	// Message is the error message shown when the rule evaluates to false.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Message string `json:"message"`
}

// SchemaSection holds a schema in openAPIV3Schema format.
type SchemaSection struct {
	// OpenAPIV3Schema defines the schema using standard OpenAPI V3 / JSON Schema format.
	// +optional
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:Type=object
	OpenAPIV3Schema *runtime.RawExtension `json:"openAPIV3Schema,omitempty"`
}

// GetRaw returns the raw extension for the schema.
func (s *SchemaSection) GetRaw() *runtime.RawExtension {
	if s == nil {
		return nil
	}
	return s.OpenAPIV3Schema
}

// IsOpenAPIV3 returns true if OpenAPIV3Schema is set.
func (s *SchemaSection) IsOpenAPIV3() bool {
	return s != nil && s.OpenAPIV3Schema != nil
}

// ComponentTypeSpec defines the desired state of ComponentType.
// +kubebuilder:validation:XValidation:rule="self.workloadType == 'proxy' || self.resources.exists(r, r.id == self.workloadType)",message="resources must contain a primary resource with id matching workloadType (unless workloadType is 'proxy')"
// +kubebuilder:validation:XValidation:rule="!(has(self.validations) && size(self.validations) > 0 && has(self.preRenderValidations) && size(self.preRenderValidations) > 0)",message="set only one of spec.validations or spec.preRenderValidations; validations is deprecated, use preRenderValidations"
type ComponentTypeSpec struct {
	// WorkloadType must be one of: deployment, statefulset, cronjob, job, proxy
	// This determines the primary workload resource type for this component type
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Enum=deployment;statefulset;cronjob;job;proxy
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec.workloadType cannot be changed after creation"
	WorkloadType string `json:"workloadType"`

	// AllowedWorkflows restricts which workflow CRs developers can use
	// for building components of this type. If empty, no workflows are allowed.
	// Each entry is a WorkflowRef whose Kind defaults to ClusterWorkflow and
	// may be either Workflow (namespace-scoped) or ClusterWorkflow (cluster-scoped).
	// +optional
	AllowedWorkflows []WorkflowRef `json:"allowedWorkflows,omitempty"`

	// Parameters defines what developers can configure when creating components of this type.
	// +optional
	Parameters *SchemaSection `json:"parameters,omitempty"`

	// EnvironmentConfigs defines per-environment configs developers can set via ReleaseBinding.
	// +optional
	EnvironmentConfigs *SchemaSection `json:"environmentConfigs,omitempty"`

	// Traits are pre-configured trait instances embedded in the ComponentType.
	// The PE binds trait parameters using concrete values or CEL expressions
	// referencing the ComponentType schema (e.g., "${parameters.storage.mountPath}").
	// These traits are automatically applied to all Components of this type.
	// +optional
	Traits []ComponentTypeTrait `json:"traits,omitempty"`

	// AllowedTraits restricts which Trait or ClusterTrait CRs developers can attach to Components of this type.
	// When specified, only traits listed here (matched by kind and name) may be attached beyond those already embedded in spec.traits.
	// Trait references listed here must not overlap with traits already embedded in spec.traits.
	// If empty or omitted, no additional component-level traits are allowed.
	// +optional
	AllowedTraits []TraitRef `json:"allowedTraits,omitempty"`

	// AllowedEndpoints declares which EndpointType or ClusterEndpointType may
	// expose a workload endpoint of a Component of this type, keyed on the
	// endpoint's protocol. Clients creating a Component (portal, occ, GitOps
	// tooling) create one Endpoint per workload endpoint the developer exposes,
	// from the entry they choose or the default entry for its protocol. If empty
	// or omitted, no Endpoints are created for Components of this type.
	// At most one default entry may match a protocol.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=32
	AllowedEndpoints []AllowedEndpointType `json:"allowedEndpoints,omitempty"`

	// Validations are CEL-based rules evaluated during rendering.
	//
	// Deprecated: use PreRenderValidations. Retained for backward compatibility;
	// it is mutually exclusive with PreRenderValidations and has identical semantics.
	// +optional
	Validations []ValidationRule `json:"validations,omitempty"`

	// PreRenderValidations are CEL-based rules evaluated before rendering, against the
	// component context (parameters/environmentConfigs/workload/metadata). All rules must
	// evaluate to true for rendering to proceed. Replaces Validations.
	// +optional
	PreRenderValidations []ValidationRule `json:"preRenderValidations,omitempty"`

	// PostRenderValidations are CEL-based rules evaluated after all traits are applied,
	// against the final rendered Kubernetes resources.
	// +optional
	PostRenderValidations []PostRenderValidation `json:"postRenderValidations,omitempty"`

	// Resources are templates that generate Kubernetes resources dynamically.
	// At least one resource template is required. For non-proxy workload types,
	// one resource must have an id matching the workloadType. When workloadType
	// is "proxy", a matching resource id is not required.
	// +kubebuilder:validation:MinItems=1
	Resources []ResourceTemplate `json:"resources"`
}

// AllowedEndpointType maps workload endpoints of a given protocol to the
// EndpointType that may expose them. The developer chooses the visibility on the
// Endpoint; the EndpointType renders what each requested visibility needs (and
// rejects, through its validations, any it does not support).
type AllowedEndpointType struct {
	// Name is an optional alias for this entry. A workload endpoint may name it
	// to pick this entry when several match the same protocol.
	// +optional
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name,omitempty"`

	// Protocols are the workload endpoint protocols this entry applies to.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=6
	// +kubebuilder:validation:items:Enum=HTTP;gRPC;GraphQL;Websocket;TCP;UDP
	// +listType=set
	Protocols []EndpointProtocol `json:"protocols"`

	// Ref is the EndpointType or ClusterEndpointType that exposes matching
	// workload endpoints.
	// +kubebuilder:validation:Required
	Ref EndpointTypeRef `json:"ref"`

	// Default marks this entry as the automatic choice for its protocols. At
	// most one default entry may match a protocol. Matching entries without it
	// are still allowed, but only when chosen explicitly.
	// +optional
	Default bool `json:"default,omitempty"`
}

// EffectivePreRenderValidations returns the pre-render validation rules to apply.
// PreRenderValidations takes precedence; Validations is the deprecated fallback.
// The two are mutually exclusive (enforced by a CRD XValidation rule), so at most
// one is non-empty in practice.
func (s *ComponentTypeSpec) EffectivePreRenderValidations() []ValidationRule {
	if len(s.PreRenderValidations) > 0 {
		return s.PreRenderValidations
	}
	//nolint:staticcheck // deprecated field still supported for backward compatibility
	return s.Validations
}

// ResourceTemplate defines a template for generating Kubernetes resources
// +kubebuilder:validation:XValidation:rule="!has(self.forEach) || has(self.var)",message="var is required when forEach is specified"
type ResourceTemplate struct {
	// ID uniquely identifies this resource within the component type
	// For the primary workload resource, this must match the workloadType
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	ID string `json:"id"`

	// TargetPlane specifies which plane this resource should be deployed to
	// Defaults to "dataplane" if not specified
	// +optional
	// +kubebuilder:validation:Enum=dataplane;observabilityplane
	// +kubebuilder:default=dataplane
	TargetPlane string `json:"targetPlane,omitempty"`

	// IncludeWhen is a CEL expression that determines if this resource should be created
	// If not specified, the resource is always created
	// Example: "${spec.autoscaling.enabled}"
	// +optional
	// +kubebuilder:validation:Pattern=`^\$\{[\s\S]+\}\s*$`
	IncludeWhen string `json:"includeWhen,omitempty"`

	// ForEach enables generating multiple resources from a list using CEL expression
	// Example: "${spec.configurations}" to iterate over a list
	// +optional
	// +kubebuilder:validation:Pattern=`^\$\{[\s\S]+\}\s*$`
	ForEach string `json:"forEach,omitempty"`

	// Var is the loop variable name when using forEach
	// Example: "config" will make each item available as ${config} in templates
	// +optional
	// +kubebuilder:validation:Pattern=`^[a-zA-Z_][a-zA-Z0-9_]*$`
	Var string `json:"var,omitempty"`

	// Template contains the Kubernetes resource with CEL expressions
	// CEL expressions are enclosed in ${...} and will be evaluated at runtime
	// +kubebuilder:validation:Required
	// +kubebuilder:pruning:PreserveUnknownFields
	Template *runtime.RawExtension `json:"template"`
}

// ComponentTypeTrait represents a pre-configured trait instance embedded in a ComponentType.
// The PE binds trait parameters using concrete values (locked) or CEL expressions
// referencing the ComponentType schema (wired to developer-configurable fields).
type ComponentTypeTrait struct {
	// Kind is the kind of trait (Trait or ClusterTrait)
	// +optional
	// +kubebuilder:default=Trait
	Kind TraitRefKind `json:"kind,omitempty"`

	// Name is the name of the Trait resource to use.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// InstanceName uniquely identifies this trait instance.
	// Must be unique across all embedded traits in the ComponentType
	// and must not collide with any component-level trait instance names.
	// It must be a DNS-1123 label (lowercase letters, digits and '-', at most 63 characters),
	// because traits use it in resource and volume names.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	InstanceName string `json:"instanceName"`

	// Parameters contains trait parameter bindings.
	// Values can be concrete (locked by PE) or CEL expressions referencing
	// the ComponentType schema using ${...} syntax.
	// Example: "${parameters.storage.mountPath}" or "app-data" (locked)
	// +optional
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:Schemaless
	Parameters *runtime.RawExtension `json:"parameters,omitempty"`

	// EnvironmentConfigs contains trait environment config bindings.
	// Values can be concrete (locked by PE) or CEL expressions referencing
	// the ComponentType schema using ${...} syntax.
	// Example: "${environmentConfigs.storage.size}" or "local-path" (locked)
	// +optional
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:Schemaless
	EnvironmentConfigs *runtime.RawExtension `json:"environmentConfigs,omitempty"`
}

// ClusterComponentTypeTrait represents a pre-configured trait instance embedded in a ClusterComponentType.
// Only ClusterTrait references are allowed since ClusterComponentType is cluster-scoped.
type ClusterComponentTypeTrait struct {
	// Kind is the kind of trait. Must be ClusterTrait.
	// +kubebuilder:default=ClusterTrait
	Kind ClusterTraitRefKind `json:"kind,omitempty"`

	// Name is the name of the ClusterTrait resource to use.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// InstanceName uniquely identifies this trait instance.
	// Must be unique across all embedded traits in the ClusterComponentType
	// and must not collide with any component-level trait instance names.
	// It must be a DNS-1123 label (lowercase letters, digits and '-', at most 63 characters),
	// because traits use it in resource and volume names.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	InstanceName string `json:"instanceName"`

	// Parameters contains trait parameter bindings.
	// Values can be concrete (locked by PE) or CEL expressions referencing
	// the ComponentType schema using ${...} syntax.
	// Example: "${parameters.storage.mountPath}" or "app-data" (locked)
	// +optional
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:Schemaless
	Parameters *runtime.RawExtension `json:"parameters,omitempty"`

	// EnvironmentConfigs contains trait environment config bindings.
	// Values can be concrete (locked by PE) or CEL expressions referencing
	// the ComponentType schema using ${...} syntax.
	// Example: "${environmentConfigs.storage.size}" or "local-path" (locked)
	// +optional
	// +kubebuilder:pruning:PreserveUnknownFields
	// +kubebuilder:validation:Schemaless
	EnvironmentConfigs *runtime.RawExtension `json:"environmentConfigs,omitempty"`
}

// ComponentTypeStatus defines the observed state of ComponentType.
type ComponentTypeStatus struct {
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=ct;cts
// +kubebuilder:printcolumn:name="WorkloadType",type=string,JSONPath=`.spec.workloadType`
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// ComponentType is the Schema for the componenttypes API.
type ComponentType struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ComponentTypeSpec   `json:"spec,omitempty"`
	Status ComponentTypeStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// ComponentTypeList contains a list of ComponentType.
type ComponentTypeList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ComponentType `json:"items"`
}

func init() {
	SchemeBuilder.Register(&ComponentType{}, &ComponentTypeList{})
}
