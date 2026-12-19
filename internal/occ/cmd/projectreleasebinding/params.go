// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package projectreleasebinding

// ListParams defines parameters for listing project release bindings
type ListParams struct {
	Namespace string
	Project   string
}

// GetParams defines parameters for getting a single project release binding
type GetParams struct {
	Namespace                 string
	ProjectReleaseBindingName string
}

// DeleteParams defines parameters for deleting a single project release binding
type DeleteParams struct {
	Namespace                 string
	ProjectReleaseBindingName string
}

// RollbackParams defines parameters for rolling a project release binding back
// to one of its revisions
type RollbackParams struct {
	Namespace                 string
	ProjectReleaseBindingName string
	Revision                  int64
	DryRun                    bool
	Yes                       bool
	// Message is an optional reason for the rollback.
	Message string
}

func (p RollbackParams) GetNamespace() string { return p.Namespace }
