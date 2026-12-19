// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package projectreleasebinding

import (
	"context"
	"fmt"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/labels"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services/bindingrevision"
	"github.com/openchoreo/openchoreo/internal/revision"
)

var projectReleaseBindingRevisionTypeMeta = metav1.TypeMeta{
	APIVersion: openchoreov1alpha1.GroupVersion.String(),
	Kind:       "ProjectReleaseBindingRevision",
}

// ListProjectReleaseBindingRevisions returns the revisions of a project's
// release bindings, optionally for one environment, ordered by environment and
// then by revision number, newest first. See the ReleaseBinding service for why
// the history is read whole and paged with an offset cursor.
func (s *projectReleaseBindingService) ListProjectReleaseBindingRevisions(ctx context.Context, namespaceName,
	projectName, environment, binding string, opts services.ListOptions) (*services.ListResult[openchoreov1alpha1.ProjectReleaseBindingRevision], error) {
	if err := s.validateProjectExists(ctx, namespaceName, projectName); err != nil {
		return nil, err
	}

	selector := client.MatchingLabels{labels.LabelKeyProjectName: revision.LabelValue(projectName)}
	if environment != "" {
		selector[labels.LabelKeyEnvironmentName] = revision.LabelValue(environment)
	}
	var list openchoreov1alpha1.ProjectReleaseBindingRevisionList
	if err := s.k8sClient.List(ctx, &list, client.InNamespace(namespaceName), selector); err != nil {
		return nil, fmt.Errorf("failed to list project release binding revisions: %w", err)
	}

	items := make([]openchoreov1alpha1.ProjectReleaseBindingRevision, 0, len(list.Items))
	for i := range list.Items {
		rev := list.Items[i]
		spec := rev.Spec.BindingSpec
		if spec.Owner.ProjectName != projectName || (environment != "" && spec.Environment != environment) {
			continue
		}
		if binding != "" && !bindingrevision.OwnedByBinding(&rev, "ProjectReleaseBinding", binding) {
			continue
		}
		rev.TypeMeta = projectReleaseBindingRevisionTypeMeta
		items = append(items, rev)
	}
	bindingrevision.SortRevisions(items, projectReleaseBindingRevisionSortKey)
	return bindingrevision.Paginate(items, projectReleaseBindingRevisionSortKey, opts)
}

// projectReleaseBindingRevisionSortKey is rev's place in a list of revisions.
func projectReleaseBindingRevisionSortKey(rev openchoreov1alpha1.ProjectReleaseBindingRevision) bindingrevision.SortKey {
	return bindingrevision.SortKey{Environment: rev.Spec.BindingSpec.Environment, Revision: rev.Spec.Revision, Name: rev.Name}
}

// GetProjectReleaseBindingRevision returns one revision by name.
func (s *projectReleaseBindingService) GetProjectReleaseBindingRevision(ctx context.Context, namespaceName,
	revisionName string) (*openchoreov1alpha1.ProjectReleaseBindingRevision, error) {
	rev := &openchoreov1alpha1.ProjectReleaseBindingRevision{}
	if err := s.k8sClient.Get(ctx, client.ObjectKey{Namespace: namespaceName, Name: revisionName}, rev); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, bindingrevision.ErrRevisionNotFound
		}
		return nil, fmt.Errorf("failed to get project release binding revision: %w", err)
	}
	rev.TypeMeta = projectReleaseBindingRevisionTypeMeta
	return rev, nil
}

// RollbackProjectReleaseBinding restores the binding spec recorded by an
// earlier revision -- the ProjectRelease it pinned and its environmentConfigs;
// see the ReleaseBinding service's RollbackReleaseBinding. The release check is
// on the revision's ProjectRelease, and the result warns
// (WarningResourcesRemoved) about the resources the current release declares
// and the target does not, which the rollback removes from the project's
// namespace.
//
// A binding in Observe mode applies nothing and records no revisions, so it is
// refused. A binding a GitOps tool applies from Git is refused with
// ErrGitOpsManaged, dry runs included.
func (s *projectReleaseBindingService) RollbackProjectReleaseBinding(ctx context.Context, namespaceName,
	bindingName string, req bindingrevision.RollbackRequest) (*bindingrevision.RollbackResult, error) {
	if req.Revision < 0 {
		return nil, &services.ValidationError{Msg: "revision must be at least 1, or omitted for the previously active revision"}
	}

	binding := &openchoreov1alpha1.ProjectReleaseBinding{}
	if err := s.k8sClient.Get(ctx, client.ObjectKey{Namespace: namespaceName, Name: bindingName}, binding); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, ErrProjectReleaseBindingNotFound
		}
		return nil, fmt.Errorf("failed to get project release binding: %w", err)
	}
	if err := bindingrevision.CheckBindingUID(binding, req.BindingUID, ErrProjectReleaseBindingNotFound); err != nil {
		return nil, err
	}
	if binding.Spec.IsObserve() {
		return nil, &services.ValidationError{Msg: fmt.Sprintf(
			"project release binding %q is in Observe mode: it applies nothing and records no revisions to roll back to", bindingName)}
	}

	if err := bindingrevision.RejectGitOpsManaged(binding, "project release binding"); err != nil {
		return nil, err
	}
	if err := bindingrevision.CheckExpectedGeneration(binding, "project release binding", req.ExpectedBindingGeneration); err != nil {
		return nil, err
	}

	revs, err := s.bindingRevisions(ctx, binding)
	if err != nil {
		return nil, err
	}
	targetRevision := req.Revision
	var inferred *bindingrevision.Warning
	if targetRevision == 0 {
		specHash, err := revision.ProjectReleaseBindingSpecHash(&binding.Spec)
		if err != nil {
			return nil, err
		}
		candidates := make([]bindingrevision.Candidate, len(revs))
		for i := range revs {
			candidates[i] = bindingrevision.Candidate{Object: &revs[i], Number: revs[i].Spec.Revision,
				SnapshotHash: revs[i].Spec.SnapshotHash}
		}
		if targetRevision, inferred, err = bindingrevision.PreviousRevision(candidates, binding.Status.HighestRevision,
			specHash); err != nil {
			return nil, err
		}
	}
	var target, active *openchoreov1alpha1.ProjectReleaseBindingRevision
	for i := range revs {
		if revs[i].Spec.Revision == targetRevision {
			target = &revs[i]
		}
		if active == nil || revision.MoreRecentlyActive(&revs[i], revs[i].Spec.Revision, active, active.Spec.Revision) {
			active = &revs[i]
		}
	}
	if target == nil {
		return nil, fmt.Errorf("%w: revision %d of project release binding %q has been deleted or never existed",
			bindingrevision.ErrRevisionNotFound, targetRevision, bindingName)
	}

	targetRelease := &openchoreov1alpha1.ProjectRelease{}
	if err := s.k8sClient.Get(ctx, client.ObjectKey{Namespace: namespaceName, Name: target.Spec.BindingSpec.ProjectRelease},
		targetRelease); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("%w: ProjectRelease %q bound by revision %d", bindingrevision.ErrReleaseDeleted,
				target.Spec.BindingSpec.ProjectRelease, targetRevision)
		}
		return nil, fmt.Errorf("failed to get project release: %w", err)
	}

	restored := *target.Spec.BindingSpec.DeepCopy()
	// The history limit configures the history and is not part of what a
	// revision records, so a rollback leaves the binding's current one in place.
	restored.RevisionHistoryLimit = binding.Spec.RevisionHistoryLimit

	currentHash, err := revision.ProjectReleaseBindingSpecHash(&binding.Spec)
	if err != nil {
		return nil, err
	}
	restoredHash, err := revision.ProjectReleaseBindingSpecHash(&restored)
	if err != nil {
		return nil, err
	}
	noSpecChange := currentHash == restoredHash

	changes, err := bindingrevision.SpecChanges(binding.Spec, restored)
	if err != nil {
		return nil, err
	}

	revertedFrom := active.Spec.Revision
	result := &bindingrevision.RollbackResult{
		RevisionName:        target.Name,
		RevisionDisplayName: revision.DisplayName(target.Spec.BindingSpec.Owner.ProjectName, target.Spec.Revision),
		Revision:            targetRevision,
		TargetRevision:      targetRevision,
		RevertedFrom:        &revertedFrom,
		BindingGeneration:   binding.Generation,
		DryRun:              req.DryRun,
		Changes:             changes,
	}

	result.Warnings = bindingrevision.CommonWarnings(targetRevision, target.Status, noSpecChange,
		active.Spec.SnapshotHash != currentHash)
	if inferred != nil {
		result.Warnings = append([]bindingrevision.Warning{*inferred}, result.Warnings...)
	}
	removed, err := s.resourcesRemoved(ctx, namespaceName, binding.Spec.ProjectRelease, targetRelease)
	if err != nil {
		return nil, err
	}
	if removed != nil {
		result.Warnings = append(result.Warnings, *removed)
	}

	if err := s.patchBindingSpec(ctx, binding, restored, req.Message, bindingName, req.DryRun); err != nil {
		return nil, err
	}
	if req.DryRun {
		return result, nil
	}
	s.logger.Info("Rolled back project release binding", "namespace", namespaceName, "projectReleaseBinding", bindingName,
		"targetRevision", targetRevision, "revertedFrom", revertedFrom)
	return result, nil
}

// resourcesRemoved warns when the current ProjectRelease declares resource
// templates the target does not: re-applying the target's resources removes
// what they rendered from the project's data-plane namespace. Templates are
// compared by id, so a template that the target keeps but renders differently
// (includeWhen, forEach) is not reported. It returns nil when no template is
// dropped, and when the current release is unset or gone, as there is then
// nothing it declares to compare.
func (s *projectReleaseBindingService) resourcesRemoved(ctx context.Context, namespaceName, currentRelease string,
	target *openchoreov1alpha1.ProjectRelease) (*bindingrevision.Warning, error) {
	if currentRelease == "" || currentRelease == target.Name {
		return nil, nil
	}
	current := &openchoreov1alpha1.ProjectRelease{}
	if err := s.k8sClient.Get(ctx, client.ObjectKey{Namespace: namespaceName, Name: currentRelease}, current); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get project release: %w", err)
	}
	return resourcesRemovedWarning(current, target), nil
}

// resourcesRemovedWarning lists, sorted, the resource template ids current
// declares and target does not, or returns nil when there are none.
func resourcesRemovedWarning(current, target *openchoreov1alpha1.ProjectRelease) *bindingrevision.Warning {
	kept := map[string]bool{}
	for _, r := range target.Spec.ProjectType.Spec.Resources {
		kept[r.ID] = true
	}
	var removed []string
	for _, r := range current.Spec.ProjectType.Spec.Resources {
		if !kept[r.ID] {
			removed = append(removed, r.ID)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	slices.Sort(removed)
	return &bindingrevision.Warning{Code: bindingrevision.WarningResourcesRemoved, Message: fmt.Sprintf(
		"ProjectRelease %q does not declare %s that %q does (%s); the rollback removes what %s from the project's namespace",
		target.Name, plural(len(removed), "resource template"), current.Name, quoteList(removed),
		map[bool]string{true: "it rendered", false: "they rendered"}[len(removed) == 1])}
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func quoteList(items []string) string {
	quoted := make([]string, len(items))
	for i, it := range items {
		quoted[i] = fmt.Sprintf("%q", it)
	}
	return strings.Join(quoted, ", ")
}

// patchBindingSpec writes spec to the binding (see bindingrevision.WriteSpec):
// conditional on the binding's spec being unchanged since it was read, and,
// with dryRun, run by the apiserver without persisting it.
func (s *projectReleaseBindingService) patchBindingSpec(ctx context.Context,
	binding *openchoreov1alpha1.ProjectReleaseBinding, spec openchoreov1alpha1.ProjectReleaseBindingSpec,
	message, bindingName string, dryRun bool) error {
	err := bindingrevision.WriteSpec(ctx, s.k8sClient, binding, spec, message, dryRun)
	switch {
	case err == nil:
		return nil
	case apierrors.IsConflict(err):
		return fmt.Errorf("%w: project release binding %q", bindingrevision.ErrConcurrentModification, bindingName)
	case apierrors.IsNotFound(err):
		return ErrProjectReleaseBindingNotFound
	}
	if vErr := services.ExtractValidationError(err); vErr != nil {
		return vErr
	}
	return fmt.Errorf("failed to roll back project release binding: %w", err)
}

// DeleteProjectReleaseBindingRevision deletes one revision of a project release
// binding, unless it is protected (see bindingrevision.DeleteRevision). With
// DryRun every check runs and nothing is deleted.
func (s *projectReleaseBindingService) DeleteProjectReleaseBindingRevision(ctx context.Context, namespaceName,
	revisionName string, req bindingrevision.DeleteRequest) (*bindingrevision.DeleteResult, error) {
	rev, err := s.GetProjectReleaseBindingRevision(ctx, namespaceName, revisionName)
	if err != nil {
		return nil, fmt.Errorf("%w: %q", err, revisionName)
	}
	owner := metav1.GetControllerOf(rev)
	if owner == nil || owner.Kind != "ProjectReleaseBinding" || (req.Binding != "" && owner.Name != req.Binding) {
		return nil, fmt.Errorf("%w: %q is not a revision of project release binding %q", bindingrevision.ErrRevisionNotFound,
			revisionName, req.Binding)
	}

	binding := &openchoreov1alpha1.ProjectReleaseBinding{}
	if err := s.k8sClient.Get(ctx, client.ObjectKey{Namespace: namespaceName, Name: owner.Name}, binding); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, ErrProjectReleaseBindingNotFound
		}
		return nil, fmt.Errorf("failed to get project release binding: %w", err)
	}
	if binding.UID != owner.UID {
		return nil, ErrProjectReleaseBindingNotFound
	}

	revs, err := s.bindingRevisions(ctx, binding)
	if err != nil {
		return nil, err
	}
	specHash, err := revision.ProjectReleaseBindingSpecHash(&binding.Spec)
	if err != nil {
		return nil, err
	}
	candidates := make([]bindingrevision.Candidate, len(revs))
	for i := range revs {
		candidates[i] = bindingrevision.Candidate{Object: &revs[i], Number: revs[i].Spec.Revision,
			SnapshotHash: revs[i].Spec.SnapshotHash, Status: revs[i].Status}
	}
	if _, err := bindingrevision.DeleteRevision(ctx, s.k8sClient, revisionName, candidates, bindingrevision.BindingState{
		Name:            binding.Name,
		CurrentRevision: binding.Status.CurrentRevision,
		HighestRevision: binding.Status.HighestRevision,
		SpecHash:        specHash,
	}, req.DryRun); err != nil {
		return nil, err
	}

	if !req.DryRun {
		s.logger.Info("Deleted project release binding revision", "namespace", namespaceName, "projectReleaseBinding", binding.Name,
			"revision", rev.Spec.Revision)
	}
	return &bindingrevision.DeleteResult{
		RevisionName:        rev.Name,
		RevisionDisplayName: revision.DisplayName(rev.Spec.BindingSpec.Owner.ProjectName, rev.Spec.Revision),
		Revision:            rev.Spec.Revision,
		Binding:             binding.Name,
		Environment:         binding.Spec.Environment,
		DryRun:              req.DryRun,
	}, nil
}

// bindingRevisions returns the binding's own revisions.
func (s *projectReleaseBindingService) bindingRevisions(ctx context.Context,
	binding *openchoreov1alpha1.ProjectReleaseBinding) ([]openchoreov1alpha1.ProjectReleaseBindingRevision, error) {
	var list openchoreov1alpha1.ProjectReleaseBindingRevisionList
	if err := s.k8sClient.List(ctx, &list, client.InNamespace(binding.Namespace),
		client.MatchingLabels{revision.LabelKeyBindingUID: string(binding.UID)}); err != nil {
		return nil, fmt.Errorf("failed to list project release binding revisions: %w", err)
	}
	owned := make([]openchoreov1alpha1.ProjectReleaseBindingRevision, 0, len(list.Items))
	for i := range list.Items {
		if ref := metav1.GetControllerOf(&list.Items[i]); ref != nil && ref.UID == binding.UID {
			owned = append(owned, list.Items[i])
		}
	}
	return owned, nil
}
