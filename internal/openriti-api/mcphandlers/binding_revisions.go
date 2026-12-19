// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package mcphandlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/bindingrevision"
	"github.com/openriti-platform/openriti/internal/revision"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
	"github.com/openriti-platform/openriti/pkg/mcp/tools"
)

// ---------------------------------------------------------------------------
// ReleaseBindingRevision
// ---------------------------------------------------------------------------

func (h *MCPHandler) ListReleaseBindingRevisions(
	ctx context.Context, namespaceName, componentName, environment, bindingName string, opts tools.ListOpts,
) (any, error) {
	result, err := h.services.ReleaseBindingService.ListReleaseBindingRevisions(
		ctx, namespaceName, componentName, environment, bindingName, toServiceListOptions(opts))
	if err != nil {
		return nil, err
	}
	return wrapTransformedList(
		"release_binding_revisions", result.Items, result.NextCursor, releaseBindingRevisionSummary,
	), nil
}

func (h *MCPHandler) GetReleaseBindingRevision(
	ctx context.Context, namespaceName, revisionName string,
) (any, error) {
	rev, err := h.services.ReleaseBindingService.GetReleaseBindingRevision(ctx, namespaceName, revisionName)
	if err != nil {
		return nil, err
	}
	m := releaseBindingRevisionSummary(*rev)
	m["snapshotHash"] = rev.Spec.SnapshotHash
	m["bindingSpec"] = exactSpecToMap(rev.Spec.BindingSpec)
	if conds := conditionsSummary(rev.Status.Conditions); conds != nil {
		m["conditions"] = conds
	}
	return m, nil
}

func (h *MCPHandler) RollbackReleaseBinding(
	ctx context.Context, namespaceName, bindingName string, revision int64, dryRun bool, message string,
	expectedBindingGeneration int64,
) (any, error) {
	// Every call is audited, dry runs (the default) included: dryRun tells a
	// preview, which changes nothing, from an applied rollback. Set before the
	// call is validated or run, so that a rejected, failed or denied call is
	// marked too; the message is added once it is valid.
	audit.SetResource(ctx, &audit.Resource{
		Namespace: namespaceName, Name: bindingName, Metadata: rollbackAuditMetadata(dryRun, revision, "", 0),
	})
	// The tools always name a revision: an implicit target (revision 0, the
	// previously active revision) is not offered to agents.
	if revision < 1 {
		return nil, &services.ValidationError{Msg: "revision must be at least 1"}
	}
	message, err := bindingrevision.NormalizeMessage(message)
	if err != nil {
		return nil, err
	}
	if err := checkExpectedGeneration(dryRun, expectedBindingGeneration); err != nil {
		return nil, err
	}
	if dryRun {
		// A dry run checks nothing against a previewed state: it is the preview.
		expectedBindingGeneration = 0
	}
	audit.SetResource(ctx, &audit.Resource{
		Namespace: namespaceName, Name: bindingName, Metadata: rollbackAuditMetadata(dryRun, revision, message, expectedBindingGeneration),
	})
	result, err := h.services.ReleaseBindingService.RollbackReleaseBinding(ctx, namespaceName, bindingName,
		bindingrevision.RollbackRequest{Revision: revision, DryRun: dryRun, Message: message,
			ExpectedBindingGeneration: expectedBindingGeneration})
	if err != nil {
		return nil, err
	}
	audit.SetResource(ctx, &audit.Resource{
		Namespace: namespaceName, Name: bindingName,
		Metadata: rollbackAuditResultMetadata(dryRun, revision, message, expectedBindingGeneration, result),
	})
	return rollbackResult(bindingName, result), nil
}

func releaseBindingRevisionSummary(rev openritiv1alpha1.ReleaseBindingRevision) map[string]any {
	m := revisionSummary(&rev, rev.Spec.Revision, rev.Spec.Cause, rev.Status)
	m["componentName"] = rev.Spec.BindingSpec.Owner.ComponentName
	m["environment"] = rev.Spec.BindingSpec.Environment
	m["componentRelease"] = rev.Spec.BindingSpec.ReleaseName
	m["displayName"] = revision.DisplayName(rev.Spec.BindingSpec.Owner.ComponentName, rev.Spec.Revision)
	m["state"] = string(rev.Spec.BindingSpec.State)
	return m
}

// ---------------------------------------------------------------------------
// ResourceReleaseBindingRevision
// ---------------------------------------------------------------------------

func (h *MCPHandler) ListResourceReleaseBindingRevisions(
	ctx context.Context, namespaceName, resourceName, environment, bindingName string, opts tools.ListOpts,
) (any, error) {
	result, err := h.services.ResourceReleaseBindingService.ListResourceReleaseBindingRevisions(
		ctx, namespaceName, resourceName, environment, bindingName, toServiceListOptions(opts))
	if err != nil {
		return nil, err
	}
	return wrapTransformedList(
		"resource_release_binding_revisions", result.Items, result.NextCursor, resourceReleaseBindingRevisionSummary,
	), nil
}

func (h *MCPHandler) GetResourceReleaseBindingRevision(
	ctx context.Context, namespaceName, revisionName string,
) (any, error) {
	rev, err := h.services.ResourceReleaseBindingService.GetResourceReleaseBindingRevision(ctx, namespaceName, revisionName)
	if err != nil {
		return nil, err
	}
	m := resourceReleaseBindingRevisionSummary(*rev)
	m["snapshotHash"] = rev.Spec.SnapshotHash
	m["bindingSpec"] = exactSpecToMap(rev.Spec.BindingSpec)
	if conds := conditionsSummary(rev.Status.Conditions); conds != nil {
		m["conditions"] = conds
	}
	return m, nil
}

func (h *MCPHandler) RollbackResourceReleaseBinding(
	ctx context.Context, namespaceName, bindingName string, revision int64, dryRun bool, message string,
	expectedBindingGeneration int64,
) (any, error) {
	// Every call is audited, dry runs (the default) included: dryRun tells a
	// preview, which changes nothing, from an applied rollback. Set before the
	// call is validated or run, so that a rejected, failed or denied call is
	// marked too; the message is added once it is valid.
	audit.SetResource(ctx, &audit.Resource{
		Namespace: namespaceName, Name: bindingName, Metadata: rollbackAuditMetadata(dryRun, revision, "", 0),
	})
	// The tools always name a revision: an implicit target (revision 0, the
	// previously active revision) is not offered to agents.
	if revision < 1 {
		return nil, &services.ValidationError{Msg: "revision must be at least 1"}
	}
	message, err := bindingrevision.NormalizeMessage(message)
	if err != nil {
		return nil, err
	}
	if err := checkExpectedGeneration(dryRun, expectedBindingGeneration); err != nil {
		return nil, err
	}
	if dryRun {
		// A dry run checks nothing against a previewed state: it is the preview.
		expectedBindingGeneration = 0
	}
	audit.SetResource(ctx, &audit.Resource{
		Namespace: namespaceName, Name: bindingName, Metadata: rollbackAuditMetadata(dryRun, revision, message, expectedBindingGeneration),
	})
	result, err := h.services.ResourceReleaseBindingService.RollbackResourceReleaseBinding(ctx, namespaceName,
		bindingName, bindingrevision.RollbackRequest{Revision: revision, DryRun: dryRun, Message: message,
			ExpectedBindingGeneration: expectedBindingGeneration})
	if err != nil {
		return nil, err
	}
	audit.SetResource(ctx, &audit.Resource{
		Namespace: namespaceName, Name: bindingName,
		Metadata: rollbackAuditResultMetadata(dryRun, revision, message, expectedBindingGeneration, result),
	})
	return rollbackResult(bindingName, result), nil
}

func resourceReleaseBindingRevisionSummary(rev openritiv1alpha1.ResourceReleaseBindingRevision) map[string]any {
	m := revisionSummary(&rev, rev.Spec.Revision, rev.Spec.Cause, rev.Status)
	m["resourceName"] = rev.Spec.BindingSpec.Owner.ResourceName
	m["environment"] = rev.Spec.BindingSpec.Environment
	m["resourceRelease"] = rev.Spec.BindingSpec.ResourceRelease
	m["displayName"] = revision.DisplayName(rev.Spec.BindingSpec.Owner.ResourceName, rev.Spec.Revision)
	return m
}

// ---------------------------------------------------------------------------
// Shared
// ---------------------------------------------------------------------------

// revisionSummary returns the fields both revision kinds share. active and
// knownGood are always present, false included, since the tool descriptions
// tell agents to choose a rollback target by them.
func revisionSummary(obj metav1.Object, number int64, cause openritiv1alpha1.RevisionCause,
	status openritiv1alpha1.BindingRevisionStatus) map[string]any {
	m := map[string]any{
		"name":      obj.GetName(),
		"revision":  number,
		"cause":     string(cause),
		"active":    status.Active,
		"knownGood": status.KnownGood,
	}
	if ns := obj.GetNamespace(); ns != "" {
		m["namespace"] = ns
	}
	if ts := obj.GetCreationTimestamp(); !ts.IsZero() {
		m["createdAt"] = ts.UTC().Format("2006-01-02T15:04:05Z")
	}
	setIfNotEmpty(m, "health", string(status.Health))
	if status.HealthySince != nil {
		m["healthySince"] = status.HealthySince.UTC().Format("2006-01-02T15:04:05Z")
	}
	if len(status.Activations) > 0 {
		activations := make([]map[string]any, 0, len(status.Activations))
		for _, a := range status.Activations {
			entry := map[string]any{
				"activatedAt":       a.ActivatedAt.UTC().Format("2006-01-02T15:04:05Z"),
				"bindingGeneration": a.BindingGeneration,
			}
			if a.ReplacedRevision > 0 {
				entry["replacedRevision"] = a.ReplacedRevision
			}
			setIfNotEmpty(entry, "message", a.Message)
			activations = append(activations, entry)
		}
		m["activations"] = activations
	}
	return m
}

// rollbackResult reports a rollback or its dry run. applied tells the agent
// whether anything changed; for a dry run, nextStep repeats what the tool
// description requires before applying it.
func rollbackResult(bindingName string, result *bindingrevision.RollbackResult) map[string]any {
	changes := make([]map[string]any, 0, len(result.Changes))
	for _, c := range result.Changes {
		changes = append(changes, map[string]any{"field": c.Field, "current": c.Current, "target": c.Target})
	}
	warnings := make([]map[string]any, 0, len(result.Warnings))
	for _, w := range result.Warnings {
		warnings = append(warnings, map[string]any{"code": string(w.Code), "message": w.Message})
	}

	m := map[string]any{
		"binding":             bindingName,
		"targetRevision":      result.TargetRevision,
		"revision":            result.Revision,
		"revisionName":        result.RevisionName,
		"revisionDisplayName": result.RevisionDisplayName,
		"dryRun":              result.DryRun,
		"applied":             !result.DryRun,
		"changes":             changes,
		"warnings":            warnings,
	}
	if result.RevertedFrom != nil {
		m["revertedFrom"] = *result.RevertedFrom
	}
	if result.BindingGeneration != 0 {
		m["bindingGeneration"] = result.BindingGeneration
	}
	if result.DryRun {
		m["nextStep"] = fmt.Sprintf("Nothing was changed. Show the user the changes and every warning, ask them "+
			"to confirm, and only then call again with dry_run=false and expected_binding_generation=%d.",
			result.BindingGeneration)
	}
	return m
}

// exactSpecToMap converts a recorded binding spec to a map as specToMap does,
// but keeps numbers as written (json.Number): a config value above 2^53 would
// otherwise be rounded.
func exactSpecToMap(spec any) map[string]any {
	data, err := json.Marshal(spec)
	if err != nil {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil
	}
	return m
}

// checkExpectedGeneration requires an applied rollback to name the binding
// generation its dry run returned, so that an agent cannot apply a rollback it
// has not previewed, nor one the binding has moved on from since.
func checkExpectedGeneration(dryRun bool, expected int64) error {
	if dryRun {
		return nil
	}
	if expected < 1 {
		return &services.ValidationError{Msg: "expected_binding_generation is required with dry_run=false: " +
			"run the rollback with dry_run=true first and pass the bindingGeneration it returns"}
	}
	return nil
}

// rollbackAuditMetadata is the audit metadata of a rollback call: whether it was
// a dry run, the revision asked for, its message and the binding generation
// it was limited to, when given.
func rollbackAuditMetadata(dryRun bool, revision int64, message string, expectedBindingGeneration int64) map[string]any {
	metadata := map[string]any{"dryRun": dryRun}
	if revision > 0 {
		metadata["revision"] = revision
	}
	if message != "" {
		metadata["message"] = message
	}
	if expectedBindingGeneration > 0 {
		metadata["expectedBindingGeneration"] = expectedBindingGeneration
	}
	return metadata
}

// rollbackAuditResultMetadata is rollbackAuditMetadata with what the rollback
// did: the revision it restored and the one it replaced.
func rollbackAuditResultMetadata(dryRun bool, revision int64, message string, expectedBindingGeneration int64,
	result *bindingrevision.RollbackResult) map[string]any {
	metadata := rollbackAuditMetadata(dryRun, revision, message, expectedBindingGeneration)
	metadata["targetRevision"] = result.TargetRevision
	if result.RevertedFrom != nil {
		metadata["revertedFrom"] = *result.RevertedFrom
	}
	return metadata
}
