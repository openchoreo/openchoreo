// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package revision

import (
	"context"
	"errors"
	"net"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/controller/renderedrelease"
)

// Condition types and reasons read from a binding's status. Both binding
// controllers use these names; they are repeated here rather than imported
// because the controllers import this package.
const (
	conditionResourcesReady = "ResourcesReady"

	reasonResourcesProgressing = "ResourcesProgressing"
	reasonResourcesDegraded    = "ResourcesDegraded"
	reasonResourcesNotReady    = "ResourcesNotReady"
	reasonResourceApplyFailed  = "ResourceApplyFailed"
	reasonJobRunning           = "JobRunning"
	reasonJobFailed            = "JobFailed"
)

// Observation is what a binding controller knows, at the end of a reconcile,
// about how the binding's current spec is doing on the data plane.
type Observation struct {
	// Generation is the binding's metadata.generation. Conditions computed for
	// an earlier generation describe an earlier spec and are not used.
	Generation int64
	// Conditions are the binding's status conditions as this reconcile left them.
	Conditions []metav1.Condition
	// SyncFailed is true when this reconcile could not render the binding's
	// spec or write its RenderedRelease, for a reason a retry does not fix (see
	// Retryable). It is what this reconcile ran into, not the binding's Synced
	// condition: that condition is only refreshed by a reconcile that gets as
	// far as setting it, so a failure it still reports can be one a later
	// reconcile already got past.
	SyncFailed bool
	// HoldConditions are the condition types a binding sets False, for its
	// current generation, while it holds its rollout -- for a ReleaseBinding, a
	// connection or resource dependency not yet resolved. A held binding does
	// not evaluate its resources, so ResourcesReady may still describe what it
	// last evaluated.
	HoldConditions []string
	// Undeploy is true when the binding asks for its resources to be removed.
	Undeploy bool
	// RenderedRelease is the binding's data-plane RenderedRelease as this
	// reconcile wrote it, or nil when the reconcile did not get that far. For an
	// undeploy it is any of the binding's RenderedReleases that still exists,
	// nil once all are gone.
	RenderedRelease *openchoreov1alpha1.RenderedRelease
}

// Health maps an observation to the health of the revision recording the
// binding's current spec:
//
//   - Undeploy: Progressing while a RenderedRelease still exists, Healthy once
//     all are gone (removal is what the revision asked for).
//   - Failed when this reconcile could not render or write the spec for a
//     reason a retry does not fix (SyncFailed), when the RenderedRelease reports
//     an apply failure for its current generation, or when ResourcesReady
//     reports an apply failure, a failed Job, or not-ready resources.
//   - Progressing while the RenderedRelease does not exist yet, while its
//     resource health still describes an earlier generation (old pods can be
//     serving and healthy), while the binding holds its rollout (a
//     HoldConditions condition is False), and while ResourcesReady has not been
//     evaluated for this spec -- or reports progressing resources or a running
//     Job.
//   - Healthy when ResourcesReady is True for this spec and the RenderedRelease
//     health is current.
//   - Degraded when ResourcesReady reports degraded resources.
//   - Unknown when ResourcesReady is missing or reports unknown resources.
func (o Observation) Health() openchoreov1alpha1.RevisionHealth {
	if o.Undeploy {
		if o.RenderedRelease == nil {
			return openchoreov1alpha1.RevisionHealthHealthy
		}
		return openchoreov1alpha1.RevisionHealthProgressing
	}

	if o.SyncFailed {
		return openchoreov1alpha1.RevisionHealthFailed
	}

	if o.RenderedRelease == nil {
		return openchoreov1alpha1.RevisionHealthProgressing
	}
	applied := apimeta.FindStatusCondition(o.RenderedRelease.Status.Conditions, renderedrelease.ConditionResourcesApplied)
	if applied == nil || applied.ObservedGeneration != o.RenderedRelease.Generation {
		// The renderedrelease controller has not reported on this generation yet,
		// so the resource health beside it still describes the previous spec.
		return openchoreov1alpha1.RevisionHealthProgressing
	}
	if applied.Status == metav1.ConditionFalse {
		return openchoreov1alpha1.RevisionHealthFailed
	}

	for _, hold := range o.HoldConditions {
		if c := o.current(hold); c != nil && c.Status == metav1.ConditionFalse {
			// The binding returned before evaluating its resources, so a
			// ResourcesReady from an earlier reconcile can describe another
			// RenderedRelease.
			return openchoreov1alpha1.RevisionHealthProgressing
		}
	}

	ready := apimeta.FindStatusCondition(o.Conditions, conditionResourcesReady)
	if ready == nil {
		return openchoreov1alpha1.RevisionHealthUnknown
	}
	if ready.ObservedGeneration != o.Generation {
		// Not yet evaluated for this spec (a guard returned early, or the
		// RenderedRelease was just written).
		return openchoreov1alpha1.RevisionHealthProgressing
	}
	if ready.Status == metav1.ConditionTrue {
		return openchoreov1alpha1.RevisionHealthHealthy
	}
	switch ready.Reason {
	case reasonResourcesProgressing, reasonJobRunning:
		return openchoreov1alpha1.RevisionHealthProgressing
	case reasonResourcesDegraded:
		return openchoreov1alpha1.RevisionHealthDegraded
	case reasonResourceApplyFailed, reasonJobFailed, reasonResourcesNotReady:
		return openchoreov1alpha1.RevisionHealthFailed
	default:
		return openchoreov1alpha1.RevisionHealthUnknown
	}
}

// current returns the condition of the given type when it was computed for the
// observed generation, and nil otherwise.
func (o Observation) current(conditionType string) *metav1.Condition {
	c := apimeta.FindStatusCondition(o.Conditions, conditionType)
	if c == nil || c.ObservedGeneration != o.Generation {
		return nil
	}
	return c
}

// Retryable reports whether err, which stopped a reconcile from rendering or
// writing a binding's RenderedRelease, is one a retry is expected to clear: an
// apiserver conflict, timeout, throttling or internal or unavailable server, a
// network error, or a cancelled or expired context. Such an error says nothing
// about the spec, so it does not fail the revision. Anything else -- the
// apiserver rejecting the object, a missing or forbidden object, an error the
// controller raised itself -- does.
func Retryable(err error) bool {
	if apierrors.IsConflict(err) || apierrors.IsServerTimeout(err) || apierrors.IsTimeout(err) ||
		apierrors.IsTooManyRequests(err) || apierrors.IsServiceUnavailable(err) ||
		apierrors.IsInternalError(err) || apierrors.IsUnexpectedServerError(err) {
		return true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}
