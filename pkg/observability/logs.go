// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

// Package observability provides public interfaces for component observability.
// External Go modules can implement these interfaces to provide custom
// logging adapters while the Observer handles authentication, authorization,
// and HTTP request handling.
package observability

import (
	"context"
	"net/http"
	"time"
)

// LogTimestampFormat is the format for log timestamps exchanged with the Observer,
// both in log entries it returns and in the time bounds of log queries sent to it.
// It keeps sub-second precision so consecutive log queries do not overlap or skip entries.
const LogTimestampFormat = time.RFC3339Nano

// ReleaseLineAppliedHeader is the response header with which an adapter confirms that it applied
// the release line part of a component scope. Adapters without release line support omit it, and
// the result then covers the component's main line only.
const ReleaseLineAppliedHeader = "OpenChoreo-Release-Line-Applied"

// ReleaseLineApplied reports whether an adapter response confirms it filtered by release line.
func ReleaseLineApplied(header http.Header) bool {
	return header.Get(ReleaseLineAppliedHeader) == "true"
}

// RegexPhraseAppliedHeader is the response header with which an adapter confirms that it applied
// regexPhrase. Adapters without regexPhrase support omit it, and their result isn't filtered by
// the pattern.
const RegexPhraseAppliedHeader = "OpenChoreo-Regex-Phrase-Applied"

// RegexPhraseApplied reports whether an adapter response confirms it filtered by regexPhrase.
func RegexPhraseApplied(header http.Header) bool {
	return header.Get(RegexPhraseAppliedHeader) == "true"
}

// ComponentApplicationLogsParams holds parameters for component application log queries
type ComponentApplicationLogsParams struct {
	ComponentID   string    `json:"componentId"`
	EnvironmentID string    `json:"environmentId"`
	ProjectID     string    `json:"projectId"`
	Namespace     string    `json:"namespace"`
	StartTime     time.Time `json:"startTime"`
	EndTime       time.Time `json:"endTime"`
	SearchPhrase  string    `json:"searchPhrase"`
	RegexPhrase   string    `json:"regexPhrase,omitempty"`
	LogLevels     []string  `json:"logLevels"`
	Versions      []string  `json:"versions"`
	VersionIDs    []string  `json:"versionIds"`
	Limit         int       `json:"limit"`
	SortOrder     string    `json:"sortOrder"`
	// ReleaseLineID restricts the logs to one release line of the component.
	ReleaseLineID string `json:"releaseLineId,omitempty"`
	// AllReleaseLines covers every line of the component instead of its main line.
	AllReleaseLines bool `json:"allReleaseLines,omitempty"`
}

// ResourceLogsParams holds parameters for the log queries of one Resource in one environment.
type ResourceLogsParams struct {
	ResourceID    string    `json:"resourceId"`
	EnvironmentID string    `json:"environmentId"`
	ProjectID     string    `json:"projectId"`
	Namespace     string    `json:"namespace"`
	StartTime     time.Time `json:"startTime"`
	EndTime       time.Time `json:"endTime"`
	SearchPhrase  string    `json:"searchPhrase"`
	RegexPhrase   string    `json:"regexPhrase,omitempty"`
	LogLevels     []string  `json:"logLevels"`
	Limit         int       `json:"limit"`
	SortOrder     string    `json:"sortOrder"`
}

// WorkflowLogsParams holds parameters for workflow log queries
type WorkflowLogsParams struct {
	Namespace       string    `json:"namespace"`
	WorkflowRunName string    `json:"workflowRunName"`
	TaskName        string    `json:"taskName"`
	StartTime       time.Time `json:"startTime"`
	EndTime         time.Time `json:"endTime"`
	SearchPhrase    string    `json:"searchPhrase"`
	RegexPhrase     string    `json:"regexPhrase,omitempty"`
	LogLevels       []string  `json:"logLevels"`
	Limit           int       `json:"limit"`
	SortOrder       string    `json:"sortOrder"`
}

// LogEntry represents a parsed log entry for component logs
type LogEntry struct {
	Timestamp     time.Time         `json:"timestamp"`
	Log           string            `json:"log"`
	LogLevel      string            `json:"logLevel"`
	ComponentID   string            `json:"componentId"`
	EnvironmentID string            `json:"environmentId"`
	ProjectID     string            `json:"projectId"`
	Version       string            `json:"version"`
	VersionID     string            `json:"versionId"`
	Namespace     string            `json:"namespace"`
	PodID         string            `json:"podId"`
	ContainerName string            `json:"containerName"`
	Labels        map[string]string `json:"labels"`
	// Additional fields for logs API v1
	ComponentName   string `json:"componentName,omitempty"`
	EnvironmentName string `json:"environmentName,omitempty"`
	ProjectName     string `json:"projectName,omitempty"`
	NamespaceName   string `json:"namespaceName,omitempty"`
	PodNamespace    string `json:"podNamespace,omitempty"`
	PodName         string `json:"podName,omitempty"`
	// ReleaseLineName and ReleaseLineID identify the release line, empty for the main line.
	ReleaseLineName string `json:"releaseLineName,omitempty"`
	ReleaseLineID   string `json:"releaseLineId,omitempty"`
	// ResourceName and ResourceID identify the Resource, set for resource logs.
	ResourceName string `json:"resourceName,omitempty"`
	ResourceID   string `json:"resourceId,omitempty"`
}

// WorkflowLogEntry represents a parsed log entry for workflow logs
type WorkflowLogEntry struct {
	Timestamp     time.Time         `json:"timestamp"`
	Log           string            `json:"log"`
	LogLevel      string            `json:"logLevel"`
	PodNamespace  string            `json:"podNamespace,omitempty"`
	PodID         string            `json:"podId,omitempty"`
	PodName       string            `json:"podName,omitempty"`
	ContainerName string            `json:"containerName,omitempty"`
	Labels        map[string]string `json:"labels,omitempty"`
}

// ComponentApplicationLogsResult represents the result of a component log query
type ComponentApplicationLogsResult struct {
	Logs       []LogEntry `json:"logs"`
	TotalCount int        `json:"totalCount"`
	Took       int        `json:"took"`
	// ReleaseLineApplied is true when the adapter applied the release line part of the scope.
	ReleaseLineApplied bool `json:"releaseLineApplied,omitempty"`
	// RegexPhraseApplied is true when the adapter applied regexPhrase.
	RegexPhraseApplied bool `json:"regexPhraseApplied,omitempty"`
}

// ResourceLogsResult represents the result of a Resource log query
type ResourceLogsResult struct {
	Logs       []LogEntry `json:"logs"`
	TotalCount int        `json:"totalCount"`
	Took       int        `json:"took"`
	// RegexPhraseApplied is true when the adapter applied regexPhrase.
	RegexPhraseApplied bool `json:"regexPhraseApplied,omitempty"`
}

// WorkflowLogsResult represents the result of a workflow log query
type WorkflowLogsResult struct {
	Logs       []WorkflowLogEntry `json:"logs"`
	TotalCount int                `json:"totalCount"`
	Took       int                `json:"took"`
	// RegexPhraseApplied is true when the adapter applied regexPhrase.
	RegexPhraseApplied bool `json:"regexPhraseApplied,omitempty"`
}

// PlatformLogsParams holds parameters for platform log queries.
type PlatformLogsParams struct {
	ClusterInstances []string          `json:"clusterInstances"`
	Namespaces       []string          `json:"namespaces"`
	PodNames         []string          `json:"podNames"`
	ContainerNames   []string          `json:"containerNames"`
	Labels           map[string]string `json:"labels"`
	StartTime        time.Time         `json:"startTime"`
	EndTime          time.Time         `json:"endTime"`
	SearchPhrase     string            `json:"searchPhrase"`
	LogLevels        []string          `json:"logLevels"`
	Limit            int               `json:"limit"`
	SortOrder        string            `json:"sortOrder"`
}

// PlatformLogEntry represents a parsed platform log record.
type PlatformLogEntry struct {
	Timestamp       time.Time         `json:"timestamp"`
	Log             string            `json:"log"`
	LogLevel        string            `json:"logLevel"`
	ClusterInstance string            `json:"clusterInstance"`
	NamespaceName   string            `json:"namespaceName"`
	PodName         string            `json:"podName"`
	ContainerName   string            `json:"containerName"`
	PodIP           string            `json:"podIp"`
	NodeName        string            `json:"nodeName"`
	ContainerImage  string            `json:"containerImage"`
	Labels          map[string]string `json:"labels,omitempty"`
}

// PlatformLogsResult represents the result of a platform log query
type PlatformLogsResult struct {
	Logs       []PlatformLogEntry `json:"logs"`
	TotalCount int                `json:"totalCount"`
	Took       int                `json:"took"`
}

// LogsAdapter defines the interface for logs adapter implementations
type LogsAdapter interface {
	// GetComponentApplicationLogs retrieves component application logs
	GetComponentApplicationLogs(ctx context.Context,
		params ComponentApplicationLogsParams) (*ComponentApplicationLogsResult, error)

	// GetWorkflowLogs retrieves workflow run logs
	GetWorkflowLogs(ctx context.Context,
		params WorkflowLogsParams) (*WorkflowLogsResult, error)
}

// ResourceLogsAdapter is implemented by logs adapters that can query the logs of a Resource.
// It is separate from LogsAdapter so existing implementations keep compiling, and the Observer
// reports resource scopes as not supported by an adapter that doesn't implement it.
type ResourceLogsAdapter interface {
	// GetResourceLogs retrieves the logs of one Resource in one environment
	GetResourceLogs(ctx context.Context, params ResourceLogsParams) (*ResourceLogsResult, error)
}

// PlatformLogFilterValuesParams asks what values one filter takes under a query.
type PlatformLogFilterValuesParams struct {
	// Query is the record query the values are drawn from. Its own selections for
	// Filter are ignored - a filter that counted its own selection would offer only
	// what is already picked.
	Query PlatformLogsParams `json:"query"`
	// Filter names the coordinate to list, as the query parameter that accepts it.
	Filter string `json:"filter"`
	// ValueSearch narrows the values returned, where Query.SearchPhrase narrows the
	// records they are drawn from.
	ValueSearch string `json:"valueSearch"`
	MaxValues   int    `json:"maxValues"`
}

// PlatformLogFilterValue is one value a filter takes, with how many records carry it.
// The count may be approximate on a high-cardinality filter, so it orders a list rather
// than totalling it.
type PlatformLogFilterValue struct {
	Value string `json:"value"`
	Count int64  `json:"count"`
}

// PlatformLogFilterValuesResult is the result of a filter values query.
type PlatformLogFilterValuesResult struct {
	Filter string                   `json:"filter"`
	Values []PlatformLogFilterValue `json:"values"`
	// TotalValues is how many distinct values match, of which at most MaxValues were
	// returned. Counting distinct values exactly is an expensive aggregation on a
	// high-cardinality field, so treat it as a sense of scale rather than a total.
	TotalValues int64 `json:"totalValues"`
	Took        int   `json:"took"`
}

// PlatformLogsAdapter defines the interface for fetching platform logs
type PlatformLogsAdapter interface {
	// GetPlatformLogs retrieves logs by raw Kubernetes coordinates, with no
	// project/component/environment correlation.
	GetPlatformLogs(ctx context.Context, params PlatformLogsParams) (*PlatformLogsResult, error)

	// GetPlatformLogFilterValues retrieves the distinct values one filter takes.
	// Separately declinable from GetPlatformLogs: an adapter may serve the records
	// without being able to aggregate them, and says so with a 501 rather than by
	// implementing a narrower interface.
	GetPlatformLogFilterValues(
		ctx context.Context, params PlatformLogFilterValuesParams,
	) (*PlatformLogFilterValuesResult, error)
}
