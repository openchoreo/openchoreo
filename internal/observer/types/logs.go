// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package types

import (
	"encoding/json"
	"fmt"
)

// ComponentSearchScope defines the search scope for component logs
// Matches OpenAPI ComponentSearchScope schema
type ComponentSearchScope struct {
	Namespace   string `json:"namespace" validate:"required"`
	Project     string `json:"project,omitempty"`
	Component   string `json:"component,omitempty"`
	Environment string `json:"environment,omitempty"`
	ReleaseLine string `json:"releaseLine,omitempty"`
	// AllReleaseLines covers every line of the component. Without it, a component scope covers its main line.
	AllReleaseLines bool `json:"allReleaseLines,omitempty"`
}

// WorkflowSearchScope defines the search scope for workflow run logs
// Matches OpenAPI WorkflowSearchScope schema
type WorkflowSearchScope struct {
	Namespace       string `json:"namespace" validate:"required"`
	WorkflowRunName string `json:"workflowRunName,omitempty"`
	TaskName        string `json:"taskName,omitempty"`
}

// ResourceSearchScope selects the logs, events or metrics of one Resource in one environment.
// Matches OpenAPI ResourceSearchScope schema
type ResourceSearchScope struct {
	Namespace   string `json:"namespace"`
	Project     string `json:"project"`
	Resource    string `json:"resource"`
	Environment string `json:"environment"`
}

// resourceScopeExclusiveFields mark the component and workflow scopes. A scope that names a
// resource can't set any of them.
var resourceScopeExclusiveFields = []string{"component", "releaseLine", "workflowRunName"}

// decodeResourceScope returns the resource scope in a searchScope object, or nil when the
// object doesn't name a resource.
func decodeResourceScope(data []byte, raw map[string]json.RawMessage) (*ResourceSearchScope, error) {
	if _, ok := raw["resource"]; !ok {
		return nil, nil
	}
	for _, field := range resourceScopeExclusiveFields {
		if _, ok := raw[field]; ok {
			return nil, fmt.Errorf("searchScope cannot mix resource with %s", field)
		}
	}
	var scope ResourceSearchScope
	if err := json.Unmarshal(data, &scope); err != nil {
		return nil, fmt.Errorf("failed to unmarshal as ResourceSearchScope: %w", err)
	}
	return &scope, nil
}

// LogsQueryRequest represents the request body for POST /api/v1/logs/query
// Matches OpenAPI LogsQueryRequest schema
type LogsQueryRequest struct {
	// SearchScope defines where to search for logs (component, resource or workflow)
	SearchScope *SearchScope `json:"searchScope" validate:"required"`

	// Time range for the query (required)
	StartTime string `json:"startTime" validate:"required"`
	EndTime   string `json:"endTime" validate:"required"`

	// Optional filters
	SearchPhrase string   `json:"searchPhrase,omitempty"`
	RegexPhrase  string   `json:"regexPhrase,omitempty"`
	LogLevels    []string `json:"logLevels,omitempty"`

	// Pagination and sorting
	Limit     int    `json:"limit,omitempty"`
	SortOrder string `json:"sortOrder,omitempty"` // asc or desc, default: desc
}

// SearchScope is a union type for component, resource or workflow search scope
// Implements oneOf from OpenAPI spec - can be a ComponentSearchScope, ResourceSearchScope or WorkflowSearchScope
type SearchScope struct {
	Component *ComponentSearchScope `json:"-"`
	Resource  *ResourceSearchScope  `json:"-"`
	Workflow  *WorkflowSearchScope  `json:"-"`
}

// UnmarshalJSON implements custom JSON unmarshaling to handle oneOf
// The JSON can be a ComponentSearchScope, ResourceSearchScope or WorkflowSearchScope directly
func (s *SearchScope) UnmarshalJSON(data []byte) error {
	// First, unmarshal into a map to check for distinguishing fields
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("failed to parse searchScope: %w", err)
	}

	// resource marks a ResourceSearchScope, which also has project and environment
	resource, err := decodeResourceScope(data, raw)
	if err != nil {
		return err
	}
	if resource != nil {
		s.Resource = resource
		return nil
	}

	// Check for distinguishing fields:
	// - workflowRunName indicates WorkflowSearchScope
	// - project, component, or environment indicates ComponentSearchScope
	_, hasWorkflowRunName := raw["workflowRunName"]
	_, hasProject := raw["project"]
	_, hasComponent := raw["component"]
	_, hasEnvironment := raw["environment"]

	// Reject mixed oneOf: workflowRunName cannot coexist with component-specific fields
	if hasWorkflowRunName && (hasProject || hasComponent || hasEnvironment) {
		return fmt.Errorf("searchScope cannot mix workflowRunName with project/component/environment")
	}

	if hasWorkflowRunName {
		var workflowScope WorkflowSearchScope
		if err := json.Unmarshal(data, &workflowScope); err != nil {
			return fmt.Errorf("failed to unmarshal as WorkflowSearchScope: %w", err)
		}
		s.Workflow = &workflowScope
		return nil
	}

	// Check for component-specific fields
	if hasProject || hasComponent || hasEnvironment {
		var componentScope ComponentSearchScope
		if err := json.Unmarshal(data, &componentScope); err != nil {
			return fmt.Errorf("failed to unmarshal as ComponentSearchScope: %w", err)
		}
		s.Component = &componentScope
		return nil
	}

	// If only namespace is present, default to ComponentSearchScope
	// (both types require namespace, but component scope is more common for namespace-only queries)
	var componentScope ComponentSearchScope
	if err := json.Unmarshal(data, &componentScope); err != nil {
		return fmt.Errorf("failed to unmarshal searchScope: %w", err)
	}
	s.Component = &componentScope
	return nil
}

// MarshalJSON implements custom JSON marshaling
func (s *SearchScope) MarshalJSON() ([]byte, error) {
	set := 0
	for _, scope := range []bool{s.Component != nil, s.Resource != nil, s.Workflow != nil} {
		if scope {
			set++
		}
	}
	if set > 1 {
		return nil, fmt.Errorf("searchScope must contain only one of component, resource or workflow")
	}
	if set == 0 {
		return nil, fmt.Errorf("searchScope must contain one of component, resource or workflow")
	}
	if s.Component != nil {
		return json.Marshal(s.Component)
	}
	if s.Resource != nil {
		return json.Marshal(s.Resource)
	}
	return json.Marshal(s.Workflow)
}

// LogMetadata contains metadata for a log entry
// Used for both component and workflow logs
// Matches OpenAPI ComponentLogEntry.metadata schema (workflow logs use a subset)
type LogMetadata struct {
	// Component-specific fields (empty for workflow logs)
	ComponentName   string `json:"componentName,omitempty"`
	ProjectName     string `json:"projectName,omitempty"`
	EnvironmentName string `json:"environmentName,omitempty"`
	NamespaceName   string `json:"namespaceName,omitempty"`
	ComponentUID    string `json:"componentUid,omitempty"`
	ProjectUID      string `json:"projectUid,omitempty"`
	EnvironmentUID  string `json:"environmentUid,omitempty"`
	// ReleaseLineName and ReleaseLineUID are empty for the component's main line.
	ReleaseLineName string `json:"releaseLineName,omitempty"`
	ReleaseLineUID  string `json:"releaseLineUid,omitempty"`
	// ResourceName and ResourceUID are set for resource-scoped queries.
	ResourceName  string `json:"resourceName,omitempty"`
	ResourceUID   string `json:"resourceUid,omitempty"`
	ContainerName string `json:"containerName,omitempty"`
	PodName       string `json:"podName,omitempty"`
	PodNamespace  string `json:"podNamespace,omitempty"`
}

// LogEntry represents a single log entry in the response
// Used for both component and workflow logs
// Matches OpenAPI ComponentLogEntry/WorkflowLogEntry schemas
type LogEntry struct {
	Timestamp string       `json:"timestamp"`
	Log       string       `json:"log"`
	Level     string       `json:"level,omitempty"`
	Metadata  *LogMetadata `json:"metadata,omitempty"`
}

// LogsQueryResponse represents the response for POST /api/v1/logs/query
// Matches OpenAPI LogsQueryResponse schema
type LogsQueryResponse struct {
	Logs   []LogEntry `json:"logs"`
	Total  int        `json:"total"`
	TookMs int        `json:"tookMs"`
	// RegexPhraseApplied is true when the logs adapter confirmed regexPhrase support.
	// The handler returns it as a response header.
	RegexPhraseApplied bool `json:"-"`
}
