// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package projectreleasebindingrevision

// ListParams defines parameters for listing a project release binding's revisions
type ListParams struct {
	Namespace string
	// Binding lists one binding's revisions. Without it, the revisions of every
	// binding in the namespace are listed, narrowed by Project and Environment.
	Binding     string
	Project     string
	Environment string
}

func (p ListParams) GetNamespace() string { return p.Namespace }

// GetParams defines parameters for getting one project release binding revision
type GetParams struct {
	Namespace string
	Binding   string
	Revision  int64
	// Name is the revision name given, checked against the revision selected;
	// empty when the revision was named by number only.
	Name   string
	Output string
}

func (p GetParams) GetNamespace() string { return p.Namespace }

// DeleteParams defines parameters for deleting one project release binding revision
type DeleteParams struct {
	Namespace string
	Binding   string
	Revision  int64
	// Name is the revision name given, checked against the revision selected;
	// empty when the revision was named by number only.
	Name   string
	DryRun bool
	Yes    bool
}

func (p DeleteParams) GetNamespace() string { return p.Namespace }
