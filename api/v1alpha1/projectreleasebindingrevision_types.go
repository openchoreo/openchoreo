// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ProjectReleaseBindingRevisionSpec defines the recorded state of one ProjectReleaseBinding revision.
// The spec is fixed after creation; only status may change.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="revision spec is immutable; only status may change"
// +kubebuilder:validation:XValidation:rule="has(self.bindingSpec.projectRelease) && size(self.bindingSpec.projectRelease) > 0",message="bindingSpec.projectRelease must name the ProjectRelease the revision pins"
type ProjectReleaseBindingRevisionSpec struct {
	// Revision is the sequence number of this revision within its ProjectReleaseBinding.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Minimum=1
	Revision int64 `json:"revision"`

	// Cause records why this revision was created.
	// +kubebuilder:validation:Required
	Cause RevisionCause `json:"cause"`

	// SnapshotHash is the hash of the binding spec captured in this revision.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	SnapshotHash string `json:"snapshotHash"`

	// Message is the optional reason given for the change this revision records,
	// copied from the binding's openchoreo.dev/change-message annotation.
	// +optional
	// +kubebuilder:validation:MaxLength=1024
	Message string `json:"message,omitempty"`

	// BindingSpec is a copy of the ProjectReleaseBinding spec at the time of this revision.
	// Its projectRelease is the ProjectRelease the revision pins.
	// +kubebuilder:validation:Required
	BindingSpec ProjectReleaseBindingSpec `json:"bindingSpec"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=prbr;prbrs
// +kubebuilder:printcolumn:name="Revision",type=integer,JSONPath=`.spec.revision`
// +kubebuilder:printcolumn:name="Release",type=string,JSONPath=`.spec.bindingSpec.projectRelease`
// +kubebuilder:printcolumn:name="Cause",type=string,JSONPath=`.spec.cause`
// +kubebuilder:printcolumn:name="Health",type=string,JSONPath=`.status.health`
// +kubebuilder:printcolumn:name="Active",type=boolean,JSONPath=`.status.active`
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// ProjectReleaseBindingRevision is the Schema for the projectreleasebindingrevisions API.
// Records one revision of a ProjectReleaseBinding; owned by that ProjectReleaseBinding.
type ProjectReleaseBindingRevision struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec is required: without it the spec immutability rule would not run,
	// so a spec could be removed and a different one set.
	// +kubebuilder:validation:Required
	Spec   ProjectReleaseBindingRevisionSpec `json:"spec"`
	Status BindingRevisionStatus             `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// ProjectReleaseBindingRevisionList contains a list of ProjectReleaseBindingRevision.
type ProjectReleaseBindingRevisionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ProjectReleaseBindingRevision `json:"items"`
}

// GetConditions returns the conditions from the status.
func (r *ProjectReleaseBindingRevision) GetConditions() []metav1.Condition {
	return r.Status.Conditions
}

// SetConditions sets the conditions in the status.
func (r *ProjectReleaseBindingRevision) SetConditions(conditions []metav1.Condition) {
	r.Status.Conditions = conditions
}

func init() {
	SchemeBuilder.Register(&ProjectReleaseBindingRevision{}, &ProjectReleaseBindingRevisionList{})
}
