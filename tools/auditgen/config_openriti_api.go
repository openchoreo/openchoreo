// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	apiaudit "github.com/openriti-platform/openriti/internal/openriti-api/audit"
	"github.com/openriti-platform/openriti/tools/internal/auditgen"
)

// apiExcludedOperationIDs comes from internal/openriti-api/audit rather than
// being restated here, so there is one place to change.
//
// GenerateRelease is not in it: ComponentService.GenerateRelease calls
// s.k8sClient.Create on a new ComponentRelease, so it needs a real definition
// — apiGenerateReleaseOverride below — rather than an exemption.
var apiExcludedOperationIDs = excludedOperationIDs(apiaudit.RESTExemptions)

// apiGenerateReleaseOverride replaces deriveDefinition's generic verb+resourceType
// derivation for GenerateRelease: the path's own resource segment ("components")
// names the parent the release is generated *from*, not the resource actually
// created (a new ComponentRelease), so the generic rule would both misclassify
// ResourceType and wrongly treat {componentName} as the created resource's own
// identifying path parameter.
var apiGenerateReleaseOverride = auditgen.OperationDef{
	ID: "GenerateRelease", Action: "generate_release", ResourceType: "componentrelease",
	Category: "CategoryManagement",
}

// apiAccessReadOverrides define the reads audited for what they disclose:
// secret values and live container logs. Derivation has no verb for a GET, so
// an override is the only way a read gets a definition.
var apiAccessReadOverrides = []auditgen.OperationDef{
	{
		ID: "GetSecret", Action: "read_secret", ResourceType: "secret",
		Category: "CategoryAccess", RESTResourceParam: "secretName",
	},
	{
		ID: "ListSecrets", Action: "list_secrets", ResourceType: "secret",
		Category: "CategoryAccess",
	},
	{
		ID: "GetReleaseBindingK8sResourceLogs", Action: "read_resource_logs", ResourceType: "releasebinding",
		Category: "CategoryAccess", RESTResourceParam: "releaseBindingName",
	},
	{
		ID: "GetWorkflowRunLogs", Action: "read_workflow_run_logs", ResourceType: "workflowrun",
		Category: "CategoryAccess", RESTResourceParam: "runName",
	},
}

// apiActionSuffixSegments are trailing path segments that name a verb on an
// otherwise ordinary resource path, not a further level of resource
// hierarchy — e.g. ".../releasebindings/{releaseBindingName}/trigger". They
// are skipped when locating both the resource's own path parameter and its
// resource-kind segment.
var apiActionSuffixSegments = map[string]bool{
	"trigger":          true,
	"generate-release": true,
	"rollback":         true,
}

// apiResourceCategories maps every resource kind (the plural REST path segment)
// that a state-modifying operation can target to its audit Category. This is
// exhaustive, not a default-plus-exceptions table: deriveDefinition fails
// generation for any kind segment missing here, so adding a new resource
// kind to the API forces a deliberate category choice instead of silently
// landing in CategoryManagement. Add the new kind's entry here as part of
// that change.
var apiResourceCategories = map[string]string{
	"authzroles":               "CategoryAuthorization",
	"authzrolebindings":        "CategoryAuthorization",
	"clusterauthzroles":        "CategoryAuthorization",
	"clusterauthzrolebindings": "CategoryAuthorization",

	"clustercomponenttypes":                   "CategoryManagement",
	"clusterdataplanes":                       "CategoryManagement",
	"clusterendpointtypes":                    "CategoryManagement",
	"clusterobservabilityplanes":              "CategoryManagement",
	"clusterprojecttypes":                     "CategoryManagement",
	"clusterresourcetypes":                    "CategoryManagement",
	"clustertraits":                           "CategoryManagement",
	"clusterworkflows":                        "CategoryManagement",
	"clusterworkflowplanes":                   "CategoryManagement",
	"components":                              "CategoryManagement",
	"componentreleases":                       "CategoryManagement",
	"componenttypes":                          "CategoryManagement",
	"dataplanes":                              "CategoryManagement",
	"deploymentpipelines":                     "CategoryManagement",
	"endpoints":                               "CategoryManagement",
	"endpointreleases":                        "CategoryManagement",
	"endpointreleasebindings":                 "CategoryManagement",
	"endpointtypes":                           "CategoryManagement",
	"environments":                            "CategoryManagement",
	"gitsecrets":                              "CategoryManagement",
	"namespaces":                              "CategoryManagement",
	"observabilityalertsnotificationchannels": "CategoryManagement",
	"observabilityplanes":                     "CategoryManagement",
	"projects":                                "CategoryManagement",
	"projectreleases":                         "CategoryManagement",
	"projectreleasebindings":                  "CategoryManagement",
	"projecttypes":                            "CategoryManagement",
	"releasebindings":                         "CategoryManagement",
	"releaselines":                            "CategoryManagement",
	"releasebindingrevisions":                 "CategoryManagement",
	"resources":                               "CategoryManagement",
	"resourcereleases":                        "CategoryManagement",
	"resourcereleasebindings":                 "CategoryManagement",
	"resourcereleasebindingrevisions":         "CategoryManagement",
	"projectreleasebindingrevisions":          "CategoryManagement",
	"resourcetypes":                           "CategoryManagement",
	"secrets":                                 "CategoryManagement",
	"secretreferences":                        "CategoryManagement",
	"traits":                                  "CategoryManagement",
	"workflows":                               "CategoryManagement",
	"workflowplanes":                          "CategoryManagement",
	"workflowruns":                            "CategoryManagement",
	"workloads":                               "CategoryManagement",
}

// apiSingularOverrides names resource-kind segments whose singular form isn't a
// bare trailing-"s" strip. Empty today — every kind currently in the spec
// singularizes mechanically — but kept as an explicit map rather than adding
// general inflector logic to singularize for cases that don't exist yet.
var apiSingularOverrides = map[string]string{}

// apiConfig returns openriti-api's own auditgen.Config.
func apiConfig() auditgen.Config {
	overrides := map[string]auditgen.OperationDef{
		apiGenerateReleaseOverride.ID: apiGenerateReleaseOverride,
	}
	for _, def := range apiAccessReadOverrides {
		overrides[def.ID] = def
	}
	return auditgen.Config{
		ResourceCategories:   apiResourceCategories,
		ExcludedOperationIDs: apiExcludedOperationIDs,
		SingularOverrides:    apiSingularOverrides,
		ActionSuffixSegments: apiActionSuffixSegments,
		Overrides:            overrides,
	}
}
