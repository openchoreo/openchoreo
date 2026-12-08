// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package componentrelease

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services"
	componentsvc "github.com/openchoreo/openchoreo/internal/openchoreo-api/services/component"
	componentvalidation "github.com/openchoreo/openchoreo/internal/validation/component"
)

// componentReleaseService handles component release business logic without authorization checks.
// Other services within this layer should use this directly to avoid double authz.
type componentReleaseService struct {
	k8sClient      client.Client
	releaseBuilder componentsvc.ReleaseSpecBuilder
	logger         *slog.Logger
}

var componentReleaseTypeMeta = metav1.TypeMeta{
	APIVersion: openchoreov1alpha1.GroupVersion.String(),
	Kind:       "ComponentRelease",
}

var _ Service = (*componentReleaseService)(nil)

// NewService creates a new component release service without authorization.
func NewService(k8sClient client.Client, logger *slog.Logger) Service {
	return &componentReleaseService{
		k8sClient:      k8sClient,
		releaseBuilder: componentsvc.NewReleaseSpecBuilder(k8sClient, logger),
		logger:         logger,
	}
}

func (s *componentReleaseService) ListComponentReleases(ctx context.Context, namespaceName, componentName string, opts services.ListOptions) (*services.ListResult[openchoreov1alpha1.ComponentRelease], error) {
	s.logger.Debug("Listing component releases", "namespace", namespaceName, "component", componentName, "limit", opts.Limit, "cursor", opts.Cursor)

	listFn := func(ctx context.Context, pageOpts services.ListOptions) (*services.ListResult[openchoreov1alpha1.ComponentRelease], error) {
		commonOpts, err := services.BuildListOptions(pageOpts)
		if err != nil {
			return nil, err
		}
		listOpts := append([]client.ListOption{client.InNamespace(namespaceName)}, commonOpts...)

		var crList openchoreov1alpha1.ComponentReleaseList
		if err := s.k8sClient.List(ctx, &crList, listOpts...); err != nil {
			s.logger.Error("Failed to list component releases", "error", err)
			return nil, fmt.Errorf("failed to list component releases: %w", err)
		}

		for i := range crList.Items {
			crList.Items[i].TypeMeta = componentReleaseTypeMeta
		}

		result := &services.ListResult[openchoreov1alpha1.ComponentRelease]{
			Items:      crList.Items,
			NextCursor: crList.Continue,
		}
		if crList.RemainingItemCount != nil {
			remaining := *crList.RemainingItemCount
			result.RemainingCount = &remaining
		}
		return result, nil
	}

	// Apply component filter if specified
	if componentName != "" {
		filteredFn := services.PreFilteredList(
			listFn,
			func(cr openchoreov1alpha1.ComponentRelease) bool {
				return cr.Spec.Owner.ComponentName == componentName
			},
		)
		return filteredFn(ctx, opts)
	}

	return listFn(ctx, opts)
}

func (s *componentReleaseService) GetComponentRelease(ctx context.Context, namespaceName, componentReleaseName string) (*openchoreov1alpha1.ComponentRelease, error) {
	s.logger.Debug("Getting component release", "namespace", namespaceName, "componentRelease", componentReleaseName)

	cr := &openchoreov1alpha1.ComponentRelease{}
	key := client.ObjectKey{
		Name:      componentReleaseName,
		Namespace: namespaceName,
	}

	if err := s.k8sClient.Get(ctx, key, cr); err != nil {
		if client.IgnoreNotFound(err) == nil {
			s.logger.Warn("Component release not found", "namespace", namespaceName, "componentRelease", componentReleaseName)
			return nil, ErrComponentReleaseNotFound
		}
		s.logger.Error("Failed to get component release", "error", err)
		return nil, fmt.Errorf("failed to get component release: %w", err)
	}

	cr.TypeMeta = componentReleaseTypeMeta
	return cr, nil
}

func (s *componentReleaseService) CreateComponentRelease(ctx context.Context, namespaceName string, cr *openchoreov1alpha1.ComponentRelease) (*openchoreov1alpha1.ComponentRelease, error) {
	if cr == nil {
		return nil, ErrComponentReleaseNil
	}

	s.logger.Debug("Creating component release", "namespace", namespaceName, "componentRelease", cr.Name)

	// Check if component release already exists
	existing := &openchoreov1alpha1.ComponentRelease{}
	key := client.ObjectKey{
		Name:      cr.Name,
		Namespace: namespaceName,
	}
	if err := s.k8sClient.Get(ctx, key, existing); err == nil {
		return nil, ErrComponentReleaseAlreadyExists
	} else if client.IgnoreNotFound(err) != nil {
		return nil, fmt.Errorf("failed to check component release existence: %w", err)
	}

	owner := cr.Spec.Owner
	if err := services.ValidateReleaseLineOwner(ctx, s.k8sClient, namespaceName,
		owner.ProjectName, owner.ComponentName, owner.ReleaseLine); err != nil {
		return nil, err
	}

	if err := s.validateAgainstLiveState(ctx, namespaceName, cr); err != nil {
		return nil, err
	}

	cr.Namespace = namespaceName
	cr.Status = openchoreov1alpha1.ComponentReleaseStatus{}

	if err := s.k8sClient.Create(ctx, cr); err != nil {
		if apierrors.IsAlreadyExists(err) {
			s.logger.Warn("Component release already exists", "namespace", namespaceName, "componentRelease", cr.Name)
			return nil, ErrComponentReleaseAlreadyExists
		}
		if vErr := services.ExtractValidationError(err); vErr != nil {
			return nil, vErr
		}
		s.logger.Error("Failed to create component release CR", "error", err)
		return nil, fmt.Errorf("failed to create component release: %w", err)
	}

	cr.TypeMeta = componentReleaseTypeMeta
	s.logger.Debug("Component release created successfully", "namespace", namespaceName, "componentRelease", cr.Name)
	return cr, nil
}

// validateAgainstLiveState rejects a ComponentRelease whose owner project or ComponentType/Trait snapshot
// differs from what the live component produces, or whose profile traits break the type's trait rules.
func (s *componentReleaseService) validateAgainstLiveState(ctx context.Context, namespaceName string, cr *openchoreov1alpha1.ComponentRelease) error {
	owner := cr.Spec.Owner
	expected, err := s.releaseBuilder.BuildReleaseSpec(ctx, namespaceName, owner.ComponentName, owner.ReleaseLine)
	if err != nil {
		return buildReleaseValidationError(err)
	}

	if owner.ProjectName != "" && owner.ProjectName != expected.Owner.ProjectName {
		return &services.ValidationError{
			Msg: fmt.Sprintf("spec.owner.projectName %q does not match component %q (project %q)",
				owner.ProjectName, owner.ComponentName, expected.Owner.ProjectName),
			StatusCode: http.StatusUnprocessableEntity,
		}
	}

	ct := cr.Spec.ComponentType
	if ct.Kind != expected.ComponentType.Kind || ct.Name != expected.ComponentType.Name {
		return &services.ValidationError{
			Msg: fmt.Sprintf("spec.componentType %s %q does not match the type referenced by component %q (%s %q); "+
				"generate the release from the component instead of supplying the type snapshot",
				ct.Kind, ct.Name, owner.ComponentName, expected.ComponentType.Kind, expected.ComponentType.Name),
			StatusCode: http.StatusUnprocessableEntity,
		}
	}
	if eq, err := services.DefaultedJSONEqual(ct.Spec, expected.ComponentType.Spec, componentTypeSchema(ct.Kind)); err != nil {
		return fmt.Errorf("failed to compare component types: %w", err)
	} else if !eq {
		return &services.ValidationError{
			Msg: fmt.Sprintf("spec.componentType.spec does not match %s %q referenced by component %q; "+
				"generate the release from the component instead of supplying the type snapshot",
				ct.Kind, ct.Name, owner.ComponentName),
			StatusCode: http.StatusUnprocessableEntity,
		}
	}

	submitted := traitsByRef(cr.Spec.Traits)
	if len(submitted) != len(cr.Spec.Traits) {
		return &services.ValidationError{
			Msg: fmt.Sprintf("spec.traits has duplicate (kind, name) entries for component %q; "+
				"generate the release from the component instead of supplying trait snapshots", owner.ComponentName),
			StatusCode: http.StatusUnprocessableEntity,
		}
	}
	if err := validateTraitsMatch(submitted, traitsByRef(expected.Traits), owner.ComponentName); err != nil {
		return err
	}

	return validateProfileTraits(cr.Spec.ComponentProfile, &expected.ComponentType.Spec)
}

// validateProfileTraits applies the Component trait rules (allowedTraits and instance-name
// uniqueness) to the profile traits, which the release binding renders as component traits.
func validateProfileTraits(profile *openchoreov1alpha1.ComponentProfile, ctSpec *openchoreov1alpha1.ComponentTypeSpec) error {
	if profile == nil || len(profile.Traits) == 0 {
		return nil
	}
	compTraits := make([]openchoreov1alpha1.ComponentTrait, 0, len(profile.Traits))
	for _, t := range profile.Traits {
		compTraits = append(compTraits, openchoreov1alpha1.ComponentTrait(t))
	}
	if err := componentvalidation.ValidateAllowedTraits(compTraits, ctSpec.AllowedTraits); err != nil {
		return &services.ValidationError{Msg: "spec.componentProfile.traits: " + err.Error(), StatusCode: http.StatusUnprocessableEntity}
	}
	if err := componentvalidation.ValidateTraitInstanceNameUniqueness(compTraits, ctSpec.Traits); err != nil {
		return &services.ValidationError{Msg: "spec.componentProfile.traits: " + err.Error(), StatusCode: http.StatusUnprocessableEntity}
	}
	return nil
}

// validateTraitsMatch requires the submitted traits to match the expected ones by (kind, name)
// reference, comparing specs with their schema defaults applied.
func validateTraitsMatch(submitted, expected map[string]openchoreov1alpha1.ComponentReleaseTrait, componentName string) error {
	mismatch := func() error {
		return &services.ValidationError{
			Msg: fmt.Sprintf("spec.traits do not match the traits of component %q and its ComponentType; "+
				"generate the release from the component instead of supplying trait snapshots", componentName),
			StatusCode: http.StatusUnprocessableEntity,
		}
	}
	if len(submitted) != len(expected) {
		return mismatch()
	}
	for ref, submittedTrait := range submitted {
		expectedTrait, ok := expected[ref]
		if !ok {
			return mismatch()
		}
		eq, err := services.DefaultedJSONEqual(submittedTrait.Spec, expectedTrait.Spec, traitSchema(submittedTrait.Kind))
		if err != nil {
			return fmt.Errorf("failed to compare traits: %w", err)
		}
		if !eq {
			return mismatch()
		}
	}
	return nil
}

// buildReleaseValidationError maps unresolvable references and invalid live component or
// release-line state to 422; other BuildReleaseSpec failures stay 500.
func buildReleaseValidationError(err error) error {
	var vErr *services.ValidationError
	if errors.As(err, &vErr) {
		return vErr
	}
	if errors.Is(err, componentsvc.ErrComponentNotFound) ||
		errors.Is(err, componentsvc.ErrWorkloadNotFound) ||
		errors.Is(err, componentsvc.ErrComponentTypeNotFound) ||
		errors.Is(err, componentsvc.ErrTraitNotFound) ||
		errors.Is(err, componentsvc.ErrReleaseLineNotFound) ||
		errors.Is(err, componentsvc.ErrValidation) {
		return &services.ValidationError{
			Msg:        fmt.Sprintf("cannot validate release against the component's current state: %v", err),
			StatusCode: http.StatusUnprocessableEntity,
		}
	}
	return fmt.Errorf("failed to build release from live state: %w", err)
}

// traitsByRef keys traits by (kind, name). Callers must reject duplicate references,
// which the map collapses.
func traitsByRef(traits []openchoreov1alpha1.ComponentReleaseTrait) map[string]openchoreov1alpha1.ComponentReleaseTrait {
	byRef := make(map[string]openchoreov1alpha1.ComponentReleaseTrait, len(traits))
	for _, t := range traits {
		byRef[string(t.Kind)+"/"+t.Name] = t
	}
	return byRef
}

// componentTypeSchema returns the structural schema for a component type snapshot, matching
// the ref's scope so the API-server defaults applied before comparison are the right ones.
func componentTypeSchema(kind openchoreov1alpha1.ComponentTypeRefKind) services.TypeSpecSchema {
	if kind == openchoreov1alpha1.ComponentTypeRefKindClusterComponentType {
		return services.ClusterComponentTypeSpecSchema
	}
	return services.ComponentTypeSpecSchema
}

// traitSchema returns the structural schema for a trait snapshot, matching the ref's scope.
func traitSchema(kind openchoreov1alpha1.TraitRefKind) services.TypeSpecSchema {
	if kind == openchoreov1alpha1.TraitRefKindClusterTrait {
		return services.ClusterTraitSpecSchema
	}
	return services.TraitSpecSchema
}

func (s *componentReleaseService) DeleteComponentRelease(ctx context.Context, namespaceName, componentReleaseName string) error {
	s.logger.Debug("Deleting component release", "namespace", namespaceName, "componentRelease", componentReleaseName)

	cr := &openchoreov1alpha1.ComponentRelease{}
	cr.Name = componentReleaseName
	cr.Namespace = namespaceName

	if err := s.k8sClient.Delete(ctx, cr); err != nil {
		if apierrors.IsNotFound(err) {
			return ErrComponentReleaseNotFound
		}
		s.logger.Error("Failed to delete component release CR", "error", err)
		return fmt.Errorf("failed to delete component release: %w", err)
	}

	s.logger.Debug("Component release deleted successfully", "namespace", namespaceName, "componentRelease", componentReleaseName)
	return nil
}
