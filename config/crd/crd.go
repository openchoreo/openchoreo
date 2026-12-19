// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

// Package crd embeds the generated CRD YAML files so other packages
// can access them without filesystem reads at runtime.
package crd

import "embed"

//go:embed bases/openriti.dev_componenttypes.yaml
//go:embed bases/openriti.dev_clustercomponenttypes.yaml
//go:embed bases/openriti.dev_traits.yaml
//go:embed bases/openriti.dev_clustertraits.yaml
//go:embed bases/openriti.dev_workflows.yaml
//go:embed bases/openriti.dev_clusterworkflows.yaml
//go:embed bases/openriti.dev_endpointtypes.yaml
//go:embed bases/openriti.dev_clusterendpointtypes.yaml
var FS embed.FS
