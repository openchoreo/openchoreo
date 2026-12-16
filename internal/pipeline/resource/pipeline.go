// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

// Package resourcepipeline renders ResourceType templates and resolves
// ResourceType outputs for a single ResourceReleaseBinding. It depends on
// internal/template (the shared CEL engine) and internal/schema (OpenAPI v3
// helpers); it does not import controller-runtime.
//
// Two CEL contexts are used: a base context (metadata, parameters,
// environmentConfigs, dataplane) for manifest rendering, and the same base
// extended with applied.<id> for output resolution and readyWhen checks.
// The base context is computed once per call by buildBaseContext;
// withApplied layers applied.<id> on top.
//
// The pipeline exposes three methods:
//   - RenderManifests walks ResourceTypeSpec.Resources[] and returns the
//     rendered entries. Runs against the base context only — applied.<id>
//     is not yet available because the rendered objects haven't been
//     applied to the data plane.
//   - ResolveOutputs walks ResourceTypeSpec.Outputs[] and evaluates each
//     output's CEL against the base context plus the observed applied
//     status, which the controller passes in.
//   - EvaluateReadyWhen evaluates a per-entry readyWhen CEL expression
//     against the same context as ResolveOutputs.
package resourcepipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"k8s.io/apimachinery/pkg/runtime"

	"github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/schema"
	"github.com/openriti-platform/openriti/internal/template"
)

// Option is a function that configures a Pipeline.
type Option func(*Pipeline)

// WithCostLimit sets the maximum accumulated cost for a single CEL expression
// evaluated by this pipeline's template engine. Zero selects the engine's
// built-in safe default; it never means unlimited.
func WithCostLimit(limit uint64) Option {
	return func(p *Pipeline) {
		p.celCostLimit = limit
	}
}

// WithRenderTimeout bounds the wall-clock duration of each call into this pipeline. The
// deadline is derived inside every entry point rather than by the caller, so it covers
// exactly one rendering step and never spans the work around it - an API read before, a
// status write after. Zero or negative means no deadline; the CEL cost limits remain the
// primary bound.
func WithRenderTimeout(timeout time.Duration) Option {
	return func(p *Pipeline) {
		p.renderTimeout = timeout
	}
}

// NewPipeline returns a Pipeline backed by a fresh template.Engine. The
// engine's CEL env and program caches accumulate across calls; reuse the
// Pipeline instance to keep them warm.
func NewPipeline(opts ...Option) *Pipeline {
	p := &Pipeline{}
	for _, opt := range opts {
		opt(p)
	}
	// Guarded so a future engine-injecting Option (as the component pipeline has for
	// benchmarking) is not silently overwritten here.
	if p.templateEngine == nil {
		p.templateEngine = template.NewEngineWithOptions(
			template.WithCostLimit(p.celCostLimit),
		)
	}
	return p
}

// RenderManifests walks ResourceTypeSpec.Resources[] and returns one
// RenderedEntry per template that passes its IncludeWhen check, in spec
// order. The output's ID matches the input ResourceTypeSpec.Resources[].ID
// verbatim so the binding controller can correlate the observed applied
// status back to the originating template entry when calling ResolveOutputs.
// CEL evaluation errors abort the call and return a nil RenderOutput.
func (p *Pipeline) RenderManifests(ctx context.Context, input *RenderInput) (*RenderOutput, error) {
	ctx, cancel := template.WithRenderTimeout(ctx, p.renderTimeout)
	defer cancel()

	if err := validateInput(input); err != nil {
		return nil, err
	}

	spec := resourceTypeSpec(input)
	celContext, err := buildBaseContext(input)
	if err != nil {
		return nil, err
	}

	entries := make([]RenderedEntry, 0, len(spec.Resources))
	for i := range spec.Resources {
		entry := &spec.Resources[i]

		include, err := p.shouldInclude(ctx, entry.IncludeWhen, celContext)
		if err != nil {
			return nil, fmt.Errorf("evaluate includeWhen for resource %q: %w", entry.ID, err)
		}
		if !include {
			continue
		}

		obj, err := p.renderTemplate(ctx, entry.Template, celContext)
		if err != nil {
			return nil, fmt.Errorf("render resource %q: %w", entry.ID, err)
		}

		entries = append(entries, RenderedEntry{
			ID:     entry.ID,
			Object: obj,
		})
	}

	return &RenderOutput{Entries: entries}, nil
}

// shouldInclude evaluates an optional includeWhen expression. Empty
// expression means "always include". The expression is required to be
// ${...}-wrapped at the CRD level; here we just delegate to the template
// engine and assert the result is a bool.
func (p *Pipeline) shouldInclude(ctx context.Context, expr string, celContext map[string]any) (bool, error) {
	if expr == "" {
		return true, nil
	}
	result, err := p.templateEngine.Render(ctx, expr, celContext)
	if err != nil {
		return false, err
	}
	b, ok := result.(bool)
	if !ok {
		return false, fmt.Errorf("includeWhen must evaluate to bool, got %T", result)
	}
	return b, nil
}

// validateInput checks the minimum invariants every public method needs.
// ResourceType and Resource are load-bearing; metadata/dataplane validation
// is the controller's responsibility.
func validateInput(input *RenderInput) error {
	if input == nil {
		return fmt.Errorf("input is nil")
	}
	if input.ResourceType == nil {
		return fmt.Errorf("input.ResourceType is nil")
	}
	if input.Resource == nil {
		return fmt.Errorf("input.Resource is nil")
	}
	return nil
}

// resourceTypeSpec returns the ResourceTypeSpec from the input ResourceType
// for inline use. Callers must have validated input.
func resourceTypeSpec(input *RenderInput) *v1alpha1.ResourceTypeSpec {
	return &input.ResourceType.Spec
}

// ResolveOutputs evaluates ResourceTypeSpec.Outputs[] against the base CEL
// context plus applied.<id>, and returns one ResolvedOutput per entry.
// Per-output errors are collected and returned as a joined error;
// successfully-resolved outputs are still returned in the slice so the
// controller can write the partial result into status.outputs.
//
// The observed argument maps each ResourceType.spec.resources[].id to its
// .status content (the controller decodes this from the RawExtension at
// RenderedRelease.status.resources[<id>].status before calling).
func (p *Pipeline) ResolveOutputs(
	ctx context.Context,
	input *RenderInput,
	observed map[string]map[string]any,
) ([]ResolvedOutput, error) {
	ctx, cancel := template.WithRenderTimeout(ctx, p.renderTimeout)
	defer cancel()

	if err := validateInput(input); err != nil {
		return nil, err
	}

	spec := resourceTypeSpec(input)
	base, err := buildBaseContext(input)
	if err != nil {
		return nil, err
	}
	celContext := withApplied(base, observed)

	resolved := make([]ResolvedOutput, 0, len(spec.Outputs))
	var errs []error
	for i := range spec.Outputs {
		out := &spec.Outputs[i]
		ro, err := p.resolveOutput(ctx, out, celContext)
		if err != nil {
			errs = append(errs, fmt.Errorf("output %q: %w", out.Name, err))
			if template.IsRenderAborted(err) {
				break
			}
			continue
		}
		resolved = append(resolved, ro)
	}

	return resolved, errors.Join(errs...)
}

// resolveOutput dispatches on the source kind declared on a single
// ResourceTypeOutput and renders the relevant CEL expressions.
func (p *Pipeline) resolveOutput(
	ctx context.Context,
	out *v1alpha1.ResourceTypeOutput,
	celContext map[string]any,
) (ResolvedOutput, error) {
	res := ResolvedOutput{Name: out.Name}

	switch {
	case out.Value != "":
		v, err := p.renderStringValue(ctx, out.Value, celContext)
		if err != nil {
			return res, err
		}
		res.Value = v
	case out.SecretKeyRef != nil:
		ref, err := p.renderKeyRef(ctx, out.SecretKeyRef.Name, out.SecretKeyRef.Key, celContext)
		if err != nil {
			return res, err
		}
		res.SecretKeyRef = &v1alpha1.SecretKeyRef{Name: ref.name, Key: ref.key}
	case out.ConfigMapKeyRef != nil:
		ref, err := p.renderKeyRef(ctx, out.ConfigMapKeyRef.Name, out.ConfigMapKeyRef.Key, celContext)
		if err != nil {
			return res, err
		}
		res.ConfigMapKeyRef = &v1alpha1.ConfigMapKeyRef{Name: ref.name, Key: ref.key}
	default:
		return res, fmt.Errorf("no source kind set (value, secretKeyRef, or configMapKeyRef)")
	}
	return res, nil
}

type renderedKeyRef struct {
	name string
	key  string
}

// renderKeyRef evaluates the {name, key} pair shared by SecretKeyRef and
// ConfigMapKeyRef outputs.
func (p *Pipeline) renderKeyRef(
	ctx context.Context,
	nameExpr, keyExpr string,
	celContext map[string]any,
) (renderedKeyRef, error) {
	name, err := p.renderStringValue(ctx, nameExpr, celContext)
	if err != nil {
		return renderedKeyRef{}, fmt.Errorf("name: %w", err)
	}
	key, err := p.renderStringValue(ctx, keyExpr, celContext)
	if err != nil {
		return renderedKeyRef{}, fmt.Errorf("key: %w", err)
	}
	return renderedKeyRef{name: name, key: key}, nil
}

// renderStringValue evaluates a CEL-templated string expression and asserts
// the result is a string. Used for output values, secret/configmap names
// and keys, all of which the API documents as string-typed.
func (p *Pipeline) renderStringValue(ctx context.Context, expr string, celContext map[string]any) (string, error) {
	result, err := p.templateEngine.Render(ctx, expr, celContext)
	if err != nil {
		return "", err
	}
	s, ok := result.(string)
	if !ok {
		return "", fmt.Errorf("expected string, got %T", result)
	}
	return s, nil
}

// EvaluateReadyWhen evaluates a per-entry readyWhen expression against the
// same context as ResolveOutputs (base + applied.<id>). An empty expression
// returns (true, nil); the controller then falls back to per-Kind health
// inference from RenderedRelease.status.resources[].healthStatus.
//
// readyWhen is a ${...}-wrapped CEL expression matching the IncludeWhen
// pattern; CRD validation enforces the wrapping at admission. The
// expression must evaluate to a boolean.
func (p *Pipeline) EvaluateReadyWhen(
	ctx context.Context,
	input *RenderInput,
	observed map[string]map[string]any,
	expr string,
) (bool, error) {
	if expr == "" {
		return true, nil
	}
	ctx, cancel := template.WithRenderTimeout(ctx, p.renderTimeout)
	defer cancel()

	if err := validateInput(input); err != nil {
		return false, err
	}

	base, err := buildBaseContext(input)
	if err != nil {
		return false, err
	}
	celContext := withApplied(base, observed)

	result, err := p.templateEngine.Render(ctx, expr, celContext)
	if err != nil {
		return false, err
	}
	b, ok := result.(bool)
	if !ok {
		return false, fmt.Errorf("readyWhen must evaluate to bool, got %T", result)
	}
	return b, nil
}

// renderTemplate JSON-decodes a runtime.RawExtension template body into a
// map, evaluates CEL expressions in keys and values against ctx, and strips
// omit-sentinel keys.
func (p *Pipeline) renderTemplate(
	ctx context.Context,
	raw *runtime.RawExtension,
	celContext map[string]any,
) (map[string]any, error) {
	if raw == nil || len(raw.Raw) == 0 {
		return nil, fmt.Errorf("template is empty")
	}

	var data map[string]any
	if err := json.Unmarshal(raw.Raw, &data); err != nil {
		return nil, fmt.Errorf("unmarshal template: %w", err)
	}

	rendered, err := p.templateEngine.Render(ctx, data, celContext)
	if err != nil {
		return nil, err
	}

	cleaned := template.RemoveOmittedFields(rendered)

	out, ok := cleaned.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("rendered template is not a map (got %T)", cleaned)
	}

	return out, nil
}

// buildBaseContext returns the CEL context shared by manifest rendering and
// output resolution. ResolveOutputs and EvaluateReadyWhen call this and
// then layer applied.<id> on top via withApplied.
//
// Parameters are unmarshalled from Resource.Spec.Parameters.
// EnvironmentConfigs come from
// ResourceReleaseBinding.Spec.ResourceTypeEnvironmentConfigs when a binding
// is provided. Both are pruned to their respective OpenAPI v3 schemas with
// defaults applied before CEL evaluation (mirrors
// workflowpipeline.buildParameters at internal/pipeline/workflow/pipeline.go:251-279).
func buildBaseContext(input *RenderInput) (map[string]any, error) {
	spec := resourceTypeSpec(input)

	rawParams := input.Resource.Spec.Parameters
	rawEnvCfgs := bindingEnvironmentConfigs(input.ResourceReleaseBinding)

	parameters, err := extractAndDefault(rawParams, spec.Parameters)
	if err != nil {
		return nil, fmt.Errorf("resolve parameters: %w", err)
	}
	envConfigs, err := extractAndDefault(rawEnvCfgs, spec.EnvironmentConfigs)
	if err != nil {
		return nil, fmt.Errorf("resolve environmentConfigs: %w", err)
	}

	// Coerce nil Labels/Annotations to empty maps so the JSON round-trip
	// in structToMap emits {} instead of null, keeping CEL map indexing
	// (${metadata.labels["k"]}) safe even when callers leave them unset.
	md := input.Metadata
	if md.Labels == nil {
		md.Labels = map[string]string{}
	}
	if md.Annotations == nil {
		md.Annotations = map[string]string{}
	}

	// The top-level gateway alias must always be present in the rendered
	// map, even when no gateway is configured anywhere: buildEnv (see
	// internal/template/engine.go) declares CEL variables only for keys
	// actually present after the JSON round-trip, so a nil (omitempty)
	// pointer here makes the bare "gateway" identifier undeclared and any
	// expression referencing it fails to *compile* rather than safely
	// evaluating has(gateway...) to false. environment.gateway and
	// dataplane.gateway are unaffected: those stay nil so
	// has(environment.gateway) / has(dataplane.gateway) keep working as
	// documented.
	gateway := input.Environment.Gateway
	if gateway == nil {
		gateway = &GatewayData{}
	}

	return structToMap(BaseContext{
		Metadata:           md,
		Parameters:         parameters,
		EnvironmentConfigs: envConfigs,
		DataPlane:          input.DataPlane,
		Environment:        input.Environment,
		Gateway:            gateway,
	})
}

// bindingEnvironmentConfigs returns the raw environmentConfigs RawExtension
// from the binding, or nil when the binding (or the field) is unset.
// Webhook-style validation calls don't always have a binding; the binding
// controller always does.
func bindingEnvironmentConfigs(binding *v1alpha1.ResourceReleaseBinding) *runtime.RawExtension {
	if binding == nil {
		return nil
	}
	return binding.Spec.ResourceTypeEnvironmentConfigs
}

// extractAndDefault unmarshals raw into a map and overlays schema defaults.
// Both inputs are optional: nil raw yields an empty target before defaults;
// nil section yields the unmodified target. Mirrors
// workflowpipeline.extractParameters + buildParameters in spirit.
func extractAndDefault(raw *runtime.RawExtension, section *v1alpha1.SchemaSection) (map[string]any, error) {
	target, err := unmarshalRaw(raw)
	if err != nil {
		return nil, err
	}
	return applySchemaDefaults(target, section)
}

// unmarshalRaw decodes a RawExtension into a map. Empty input yields an
// empty map (absent values are valid; defaults are applied separately).
func unmarshalRaw(raw *runtime.RawExtension) (map[string]any, error) {
	if raw == nil || len(raw.Raw) == 0 {
		return map[string]any{}, nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw.Raw, &out); err != nil {
		return nil, fmt.Errorf("unmarshal: %w", err)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// withApplied returns a copy of base with applied.<id>.status populated from
// observed. The base map is not mutated. Output resolution and readyWhen
// evaluation share this layering: every entry in observed shows up under
// applied[id].status.* for CEL.
func withApplied(base map[string]any, observed map[string]map[string]any) map[string]any {
	ctx := make(map[string]any, len(base))
	maps.Copy(ctx, base)
	applied := make(map[string]any, len(observed))
	for id, status := range observed {
		applied[id] = map[string]any{"status": status}
	}
	ctx["applied"] = applied
	return ctx
}

// applySchemaDefaults overlays schema defaults onto target. Returns target
// unchanged when the section is nil/empty (no schema to consult). Resolves
// the structural schema once per call; callers are expected to be in the
// hot path of a single render.
func applySchemaDefaults(target map[string]any, section *v1alpha1.SchemaSection) (map[string]any, error) {
	if target == nil {
		target = map[string]any{}
	}
	structural, err := schema.ResolveSectionToStructural(section)
	if err != nil {
		return nil, err
	}
	if structural == nil {
		return target, nil
	}
	return schema.ApplyDefaults(target, structural), nil
}

// structToMap converts typed Go structs to map[string]any for CEL evaluation
// via JSON round-trip. CEL expressions access maps and primitives, not
// arbitrary Go structs, so this round-trip is the conversion mechanism.
// Field names come from the json tags on the source type. Mirrors
// internal/pipeline/component/context.structToMap.
func structToMap(v any) (map[string]any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return result, nil
}
