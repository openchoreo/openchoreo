// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package resource

import (
	"k8s.io/apimachinery/pkg/runtime"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/pkg/hash"
)

// ReleaseSpec captures the immutable inputs that uniquely identify a
// ResourceRelease. Owner is intentionally excluded so the hash represents the
// configuration, not the ownership pointer (mirrors component.ReleaseSpec).
type ReleaseSpec struct {
	ResourceType openritiv1alpha1.ResourceReleaseResourceType `json:"resourceType"`
	Parameters   *runtime.RawExtension                        `json:"parameters,omitempty"`

	// LocalDevAddresses is the raw annotation, hashed alongside the spec so an edit to
	// the declarations cuts a new release.
	LocalDevAddresses string `json:"localDevAddresses,omitempty"`
}

// computeReleaseHash returns a deterministic hash for a ReleaseSpec. Same
// underlying algorithm as component.ComputeReleaseHash, with a value receiver
// since the spec is small, never mutated, and "no spec" is not a meaningful
// state at any caller.
func computeReleaseHash(spec ReleaseSpec) string {
	return hash.ComputeHash(spec, nil)
}
