// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package authz

import (
	authzcore "github.com/openriti-platform/openriti/internal/authz/core"
)

// Domain errors re-exported from authz core for service layer consistency.
var (
	ErrRoleNotFound             = authzcore.ErrRoleNotFound
	ErrRoleAlreadyExists        = authzcore.ErrRoleAlreadyExists
	ErrRoleInUse                = authzcore.ErrRoleInUse
	ErrRoleBindingNotFound      = authzcore.ErrRoleMappingNotFound
	ErrRoleBindingAlreadyExists = authzcore.ErrRoleMappingAlreadyExists
)
