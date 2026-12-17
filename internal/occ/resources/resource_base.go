// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package resources

// ResourceBase provides common fields and functionality for all resources.
type ResourceBase struct {
	namespace string
}

// ResourceBaseOption configures a ResourceBase.
type ResourceBaseOption func(*ResourceBase)

// NewResourceBase creates a new ResourceBase with options.
func NewResourceBase(opts ...ResourceBaseOption) *ResourceBase {
	base := &ResourceBase{}
	for _, opt := range opts {
		opt(base)
	}
	return base
}

// WithResourceNamespace sets the namespace for the resource.
func WithResourceNamespace(namespace string) ResourceBaseOption {
	return func(base *ResourceBase) {
		base.namespace = namespace
	}
}

func (base *ResourceBase) GetNamespace() string {
	return base.namespace
}

func (base *ResourceBase) SetNamespace(namespace string) {
	base.namespace = namespace
}
