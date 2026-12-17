// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ReleaseBindingRevisionSpec defines the recorded state of one ReleaseBinding revision.
// The spec is fixed after creation; only status may change.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="revision spec is immutable; only status may change"
// +kubebuilder:validation:XValidation:rule="has(self.bindingSpec.releaseName) && size(self.bindingSpec.releaseName) > 0",message="bindingSpec.releaseName must name the ComponentRelease the revision binds"
type ReleaseBindingRevisionSpec struct {
	// Revision is the sequence number of this revision within its ReleaseBinding.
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

	// BindingSpec is a copy of the ReleaseBinding spec at the time of this revision.
	// Its releaseName is the ComponentRelease the revision binds.
	// +kubebuilder:validation:Required
	BindingSpec ReleaseBindingSpec `json:"bindingSpec"`
}

// MaxRevisionActivations is the number of activations a revision's status keeps.
const MaxRevisionActivations = 10

// RevisionActivation records one time a revision became its binding's active
// revision.
type RevisionActivation struct {
	// ActivatedAt is when the controller made the revision active.
	// +kubebuilder:validation:Required
	ActivatedAt metav1.Time `json:"activatedAt"`

	// BindingGeneration is the binding's metadata.generation the revision
	// became active at.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Minimum=0
	BindingGeneration int64 `json:"bindingGeneration"`

	// ReplacedRevision is the number of the revision that was active before
	// this one; omitted when none was.
	// +optional
	// +kubebuilder:validation:Minimum=0
	ReplacedRevision int64 `json:"replacedRevision,omitempty"`

	// Message is the reason given for the change that made the revision
	// active, taken from the binding's openchoreo.dev/change-message
	// annotation: for a rollback, the rollback's message.
	// +optional
	// +kubebuilder:validation:MaxLength=1024
	Message string `json:"message,omitempty"`
}

// BindingRevisionStatus defines the observed state of a ReleaseBindingRevision or
// ResourceReleaseBindingRevision. It is written by the controller and keeps changing
// after the revision is created.
type BindingRevisionStatus struct {
	// Health is the observed health of this revision.
	// +optional
	Health RevisionHealth `json:"health,omitempty"`

	// Active is true for the revision recording the spec the binding last
	// recorded: the one it is rolling out or running. It is set when the spec is
	// recorded, before the rollout, so Health reports whether the rollout
	// succeeded. A spec the controller cannot record yet, such as one pinning a
	// release that does not exist, leaves the previous revision active, so Active
	// does not guarantee that the revision matches the binding's latest spec.
	// +optional
	Active bool `json:"active,omitempty"`

	// KnownGood is true once this revision has stayed Healthy, while active, for
	// the controller's known-good window (--revision-known-good-window, 60s by
	// default; with a zero window the first Healthy observation is enough).
	// Once set it stays set, whatever the revision's health later. A revision
	// that undeploys its component never becomes known-good.
	// +optional
	KnownGood bool `json:"knownGood,omitempty"`

	// ObservedAt is when the controller set this revision's health to its
	// current value: when the revision became active or its health last
	// changed. A later observation of the same health leaves it unchanged.
	// +optional
	ObservedAt *metav1.Time `json:"observedAt,omitempty"`

	// HealthySince is when this revision last became healthy.
	// +optional
	HealthySince *metav1.Time `json:"healthySince,omitempty"`

	// Activations records the times this revision became the binding's active
	// revision, newest first: when it was created, and each time the binding's
	// spec returned to it later, as a rollback does. Only the most recent
	// MaxRevisionActivations are kept. The controller writes them, so a
	// revision made active again by editing the binding directly is recorded
	// as well as one made active through the API.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=10
	Activations []RevisionActivation `json:"activations,omitempty"`

	// Conditions represent the latest available observations of the revision's state.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,shortName=rbr;rbrs
// +kubebuilder:printcolumn:name="Revision",type=integer,JSONPath=`.spec.revision`
// +kubebuilder:printcolumn:name="Release",type=string,JSONPath=`.spec.bindingSpec.releaseName`
// +kubebuilder:printcolumn:name="Cause",type=string,JSONPath=`.spec.cause`
// +kubebuilder:printcolumn:name="Health",type=string,JSONPath=`.status.health`
// +kubebuilder:printcolumn:name="Active",type=boolean,JSONPath=`.status.active`
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// ReleaseBindingRevision is the Schema for the releasebindingrevisions API.
// Records one revision of a ReleaseBinding; owned by that ReleaseBinding.
type ReleaseBindingRevision struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec is required: without it the spec immutability rule would not run,
	// so a spec could be removed and a different one set.
	// +kubebuilder:validation:Required
	Spec   ReleaseBindingRevisionSpec `json:"spec"`
	Status BindingRevisionStatus      `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// ReleaseBindingRevisionList contains a list of ReleaseBindingRevision.
type ReleaseBindingRevisionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ReleaseBindingRevision `json:"items"`
}

// GetConditions returns the conditions from the status.
func (r *ReleaseBindingRevision) GetConditions() []metav1.Condition {
	return r.Status.Conditions
}

// SetConditions sets the conditions in the status.
func (r *ReleaseBindingRevision) SetConditions(conditions []metav1.Condition) {
	r.Status.Conditions = conditions
}

func init() {
	SchemeBuilder.Register(&ReleaseBindingRevision{}, &ReleaseBindingRevisionList{})
}
