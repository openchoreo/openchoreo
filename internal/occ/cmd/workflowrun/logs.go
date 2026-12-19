// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package workflowrun

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/openriti-platform/openriti/internal/occ/cmd/config"
	"github.com/openriti-platform/openriti/internal/occ/cmdutil"
	"github.com/openriti-platform/openriti/internal/occ/logformat"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
)

const (
	defaultPlaneName = "default"
	outputText       = "text"
)

// Logs fetches and displays logs for a workflow run
func (w *WorkflowRun) Logs(params LogsParams) error {
	if err := logformat.Validate(params.Output); err != nil {
		return err
	}

	if err := cmdutil.RequireFields("logs", "workflowrun", map[string]string{"namespace": params.Namespace}); err != nil {
		return err
	}

	// Validate --since early so both live and archived paths get consistent error handling
	if params.Since != "" {
		d, err := time.ParseDuration(params.Since)
		if err != nil {
			return fmt.Errorf("invalid --since value %q: %w", params.Since, err)
		}
		if d <= 0 {
			return fmt.Errorf("invalid --since value %q: duration must be positive", params.Since)
		}
	}

	ctx := context.Background()

	apiClient := w.client

	// Get workflow run status to check if live logs are available
	status, err := apiClient.GetWorkflowRunStatus(ctx, params.Namespace, params.WorkflowRunName)
	if err != nil {
		return fmt.Errorf("failed to get workflow run status: %w", err)
	}

	if status.HasLiveObservability {
		return w.fetchLiveLogs(ctx, apiClient, params)
	}

	return w.fetchArchivedLogs(ctx, apiClient, params)
}

// fetchLiveLogs fetches logs from the OpenRiti API (workflow plane proxy)
func (w *WorkflowRun) fetchLiveLogs(ctx context.Context, apiClient client.Interface, params LogsParams) error {
	sinceSeconds := parseSinceToSeconds(params.Since)

	if params.Follow {
		return w.followLiveLogs(ctx, apiClient, params, sinceSeconds)
	}

	logParams := &gen.GetWorkflowRunLogsParams{}
	if sinceSeconds > 0 {
		logParams.SinceSeconds = &sinceSeconds
	}

	entries, err := apiClient.GetWorkflowRunLogs(ctx, params.Namespace, params.WorkflowRunName, logParams)
	if err != nil {
		return fmt.Errorf("failed to get live logs: %w", err)
	}

	return printLogEntries(entries, params.Output)
}

// followLiveLogs continuously polls for new live logs
func (w *WorkflowRun) followLiveLogs(ctx context.Context, apiClient client.Interface, params LogsParams, sinceSeconds int64) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Initial fetch
	logParams := &gen.GetWorkflowRunLogsParams{}
	if sinceSeconds > 0 {
		logParams.SinceSeconds = &sinceSeconds
	}

	entries, err := apiClient.GetWorkflowRunLogs(ctx, params.Namespace, params.WorkflowRunName, logParams)
	if err != nil {
		return fmt.Errorf("failed to get live logs: %w", err)
	}
	if err := printLogEntries(entries, params.Output); err != nil {
		return err
	}

	// Track the last-seen timestamp to avoid printing duplicates
	var lastSeen time.Time
	if len(entries) > 0 {
		if ts := entries[len(entries)-1].Timestamp; ts != nil {
			lastSeen = *ts
		}
	}

	// Poll with a window large enough to not miss logs, deduplicate client-side
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	pollInterval := int64(5)

	for {
		select {
		case <-ctx.Done():
			printLogStatus(params.Output, "\nStopping log streaming...")
			return nil
		case <-ticker.C:
			// Check if the run still has live observability
			status, err := apiClient.GetWorkflowRunStatus(ctx, params.Namespace, params.WorkflowRunName)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				fmt.Fprintf(os.Stderr, "Error checking workflow run status: %v\n", err)
				continue
			}

			if !status.HasLiveObservability {
				printLogStatus(params.Output, "\nWorkflow run completed. Live logs are no longer available.")
				return nil
			}

			p := &gen.GetWorkflowRunLogsParams{
				SinceSeconds: &pollInterval,
			}
			entries, err := apiClient.GetWorkflowRunLogs(ctx, params.Namespace, params.WorkflowRunName, p)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				fmt.Fprintf(os.Stderr, "Error fetching logs: %v\n", err)
				continue
			}

			// Filter out entries already printed
			newEntries := filterNewEntries(entries, lastSeen)
			if err := printLogEntries(newEntries, params.Output); err != nil {
				return err
			}

			// Advance the cursor
			if len(newEntries) > 0 {
				if ts := newEntries[len(newEntries)-1].Timestamp; ts != nil {
					lastSeen = *ts
				}
			}
		}
	}
}

// filterNewEntries returns only log entries whose timestamp is strictly after lastSeen.
func filterNewEntries(entries []gen.WorkflowRunLogEntry, lastSeen time.Time) []gen.WorkflowRunLogEntry {
	if lastSeen.IsZero() {
		return entries
	}
	var filtered []gen.WorkflowRunLogEntry
	for _, e := range entries {
		if e.Timestamp != nil && e.Timestamp.After(lastSeen) {
			filtered = append(filtered, e)
		}
	}
	return filtered
}

// fetchArchivedLogs fetches logs from the observer (OpenSearch)
func (w *WorkflowRun) fetchArchivedLogs(ctx context.Context, apiClient client.Interface, params LogsParams) error {
	// Get the workflow run to find its workflow name and UID
	workflowRun, err := apiClient.GetWorkflowRun(ctx, params.Namespace, params.WorkflowRunName)
	if err != nil {
		return fmt.Errorf("failed to get workflow run: %w", err)
	}

	workflowName := ""
	if workflowRun.Spec != nil {
		workflowName = workflowRun.Spec.Workflow.Name
	}
	if workflowName == "" {
		return fmt.Errorf("workflow run %s has no workflow reference", params.WorkflowRunName)
	}

	// Resolve the observer URL from the workflow plane chain
	observerURL, err := resolveObserverURL(ctx, apiClient, params.Namespace, workflowName)
	if err != nil {
		return fmt.Errorf("failed to resolve observer URL: %w", err)
	}

	// Get credential for observer API auth
	credential, err := config.GetCurrentCredential()
	if err != nil {
		return fmt.Errorf("failed to get credentials: %w", err)
	}
	if credential == nil {
		return fmt.Errorf("no current credential available")
	}

	// Calculate time range
	since := params.Since
	if since == "" {
		since = "720h" // default 30 days for archived logs
	}
	duration, err := time.ParseDuration(since)
	if err != nil {
		return fmt.Errorf("invalid duration format for --since: %w", err)
	}

	startTime := time.Now().Add(-duration)
	endTime := time.Now()

	obsClient := client.NewObserverClient(observerURL, credential.Token)
	logResponse, err := obsClient.FetchWorkflowRunLogs(ctx, params.WorkflowRunName, client.WorkflowRunLogsRequest{
		NamespaceName: params.Namespace,
		StartTime:     startTime.Format(time.RFC3339),
		EndTime:       endTime.Format(time.RFC3339),
		SortOrder:     "asc",
	})
	if err != nil {
		return fmt.Errorf("failed to fetch archived logs from observer %s: %w", observerURL, err)
	}

	if len(logResponse.Logs) == 0 {
		printLogStatus(params.Output, "No logs found for this workflow run")
		return nil
	}

	if params.Output != "" && params.Output != outputText {
		if err := printFormattedLogs(logResponse.Logs, params.Output); err != nil {
			return err
		}
	} else {
		for _, log := range logResponse.Logs {
			fmt.Printf("%s %s\n", log.Timestamp.Format(time.RFC3339Nano), log.Log)
		}
	}

	if params.Follow {
		printLogStatus(params.Output, "\nNote: Follow mode is not available for archived logs (workflow run has already completed)")
	}

	return nil
}

// resolveObserverURL resolves the observer URL by traversing:
// Workflow.WorkflowPlaneRef -> WorkflowPlane/ClusterWorkflowPlane -> ObservabilityPlane/ClusterObservabilityPlane -> ObserverURL
// workflowName must be non-empty and the workflow's workflowPlaneRef is always set by CRD defaulting.
func resolveObserverURL(ctx context.Context, apiClient client.Interface, namespace, workflowName string) (string, error) {
	// Resolve workflow plane from the workflow's workflowPlaneRef
	obsPlaneRef, clusterObsPlaneRef := resolveWorkflowPlaneObsRef(ctx, apiClient, namespace, workflowName)

	// Resolve observer URL from the observability plane
	return resolveObserverURLFromObsRef(ctx, apiClient, namespace, obsPlaneRef, clusterObsPlaneRef)
}

// resolveWorkflowPlaneObsRef resolves the workflow plane and returns its observability plane reference.
// workflowName is always non-empty (validated at call site) and workflowPlaneRef is always set by CRD defaulting.
func resolveWorkflowPlaneObsRef(ctx context.Context, apiClient client.Interface, namespace, workflowName string) (*gen.ObservabilityPlaneRef, *gen.ClusterObservabilityPlaneRef) {
	wf, err := apiClient.GetWorkflow(ctx, namespace, workflowName)
	if err != nil || wf.Spec == nil || wf.Spec.WorkflowPlaneRef == nil {
		return nil, nil
	}

	ref := wf.Spec.WorkflowPlaneRef
	switch ref.Kind {
	case gen.WorkflowPlaneRefKindWorkflowPlane:
		wp, err := apiClient.GetWorkflowPlane(ctx, namespace, ref.Name)
		if err == nil && wp.Spec != nil && wp.Spec.ObservabilityPlaneRef != nil {
			return wp.Spec.ObservabilityPlaneRef, nil
		}
	case gen.WorkflowPlaneRefKindClusterWorkflowPlane:
		cwp, err := apiClient.GetClusterWorkflowPlane(ctx, ref.Name)
		if err == nil && cwp.Spec != nil && cwp.Spec.ObservabilityPlaneRef != nil {
			return nil, cwp.Spec.ObservabilityPlaneRef
		}
	}

	return nil, nil
}

// resolveObserverURLFromObsRef resolves the observer URL from observability plane references
func resolveObserverURLFromObsRef(ctx context.Context, apiClient client.Interface, namespace string, obsRef *gen.ObservabilityPlaneRef, clusterObsRef *gen.ClusterObservabilityPlaneRef) (string, error) {
	// If we have a namespaced observability plane ref
	if obsRef != nil {
		switch obsRef.Kind {
		case gen.ObservabilityPlaneRefKindObservabilityPlane:
			op, err := apiClient.GetObservabilityPlane(ctx, namespace, obsRef.Name)
			if err != nil {
				return "", fmt.Errorf("failed to get observability plane %s: %w", obsRef.Name, err)
			}
			if op.Spec != nil && op.Spec.ObserverURL != nil {
				return *op.Spec.ObserverURL, nil
			}
		case gen.ObservabilityPlaneRefKindClusterObservabilityPlane:
			cop, err := apiClient.GetClusterObservabilityPlane(ctx, obsRef.Name)
			if err != nil {
				return "", fmt.Errorf("failed to get cluster observability plane %s: %w", obsRef.Name, err)
			}
			if cop.Spec != nil && cop.Spec.ObserverURL != nil {
				return *cop.Spec.ObserverURL, nil
			}
		}
	}

	// If we have a cluster observability plane ref
	if clusterObsRef != nil {
		cop, err := apiClient.GetClusterObservabilityPlane(ctx, clusterObsRef.Name)
		if err != nil {
			return "", fmt.Errorf("failed to get cluster observability plane %s: %w", clusterObsRef.Name, err)
		}
		if cop.Spec != nil && cop.Spec.ObserverURL != nil {
			return *cop.Spec.ObserverURL, nil
		}
	}

	// Fallback: try default ObservabilityPlane in namespace, then default ClusterObservabilityPlane
	op, err := apiClient.GetObservabilityPlane(ctx, namespace, defaultPlaneName)
	if err == nil && op.Spec != nil && op.Spec.ObserverURL != nil {
		return *op.Spec.ObserverURL, nil
	}

	cop, err := apiClient.GetClusterObservabilityPlane(ctx, defaultPlaneName)
	if err == nil && cop.Spec != nil && cop.Spec.ObserverURL != nil {
		return *cop.Spec.ObserverURL, nil
	}

	return "", fmt.Errorf("no observer URL configured: could not find an observability plane with a configured observer URL")
}

// printLogEntries prints workflow run log entries to stdout
func printLogEntries(entries []gen.WorkflowRunLogEntry, logFormat string) error {
	if logFormat != "" && logFormat != outputText {
		return printFormattedLogs(entries, logFormat)
	}
	for _, entry := range entries {
		if entry.Timestamp != nil {
			fmt.Printf("%s %s\n", entry.Timestamp.Format(time.RFC3339), entry.Log)
		} else {
			fmt.Println(entry.Log)
		}
	}
	return nil
}

// printFormattedLogs emits JSON objects or selected columns for each entry.
func printFormattedLogs[T any](entries []T, format string) error {
	columns, err := logformat.ParseColumns(format)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	for _, entry := range entries {
		if columns != nil {
			if err := columns.Print(os.Stdout, entry); err != nil {
				return err
			}
			continue
		}
		if err := encoder.Encode(entry); err != nil {
			return fmt.Errorf("failed to encode log entry: %w", err)
		}
	}
	return nil
}

// printLogStatus keeps status messages off stdout for JSON and custom columns.
func printLogStatus(logFormat, message string) {
	out := os.Stdout
	if logFormat != "" && logFormat != outputText {
		out = os.Stderr
	}
	fmt.Fprintln(out, message)
}

// parseSinceToSeconds converts a duration string (e.g., "5m", "1h") to seconds
func parseSinceToSeconds(since string) int64 {
	if since == "" {
		return 0
	}
	d, err := time.ParseDuration(since)
	if err != nil {
		return 0
	}
	return int64(d.Seconds())
}
