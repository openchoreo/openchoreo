// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package projectreleasebindingrevision

import (
	"context"
	"fmt"
	"os"
	"sort"

	"k8s.io/utils/ptr"

	"github.com/openriti-platform/openriti/internal/occ/cmd/bindingrevision"
	"github.com/openriti-platform/openriti/internal/occ/cmd/pagination"
	"github.com/openriti-platform/openriti/internal/occ/cmdutil"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
)

// ProjectReleaseBindingRevision implements project release binding revision operations
type ProjectReleaseBindingRevision struct {
	client  client.Interface
	confirm bindingrevision.Confirmer
}

// New creates a new ProjectReleaseBindingRevision
func New(c client.Interface) *ProjectReleaseBindingRevision {
	return &ProjectReleaseBindingRevision{client: c, confirm: bindingrevision.ConfirmOnTerminal}
}

// List lists a project release binding's revisions, newest first
func (r *ProjectReleaseBindingRevision) List(params ListParams) error {
	if err := cmdutil.RequireFields("list", "projectreleasebindingrevision",
		map[string]string{"namespace": params.Namespace}); err != nil {
		return err
	}
	if params.Binding == "" {
		return r.listAll(context.Background(), params)
	}
	revs, err := r.revisions(context.Background(), params.Namespace, params.Binding)
	if err != nil {
		return err
	}
	rows := make([]bindingrevision.Row, 0, len(revs))
	for i := range revs {
		rows = append(rows, toRow(&revs[i]))
	}
	return bindingrevision.PrintTable(os.Stdout, rows)
}

// listAll lists the revisions of every project release binding in the namespace,
// optionally narrowed to one project and one environment: binding by binding in
// name order, each binding's revisions newest first.
func (r *ProjectReleaseBindingRevision) listAll(ctx context.Context, params ListParams) error {
	bindings, err := pagination.FetchAll(func(limit int, cursor string) ([]gen.ProjectReleaseBinding, string, error) {
		p := &gen.ListProjectReleaseBindingsParams{Limit: &limit}
		if params.Project != "" {
			p.Project = &params.Project
		}
		if cursor != "" {
			p.Cursor = &cursor
		}
		result, err := r.client.ListProjectReleaseBindings(ctx, params.Namespace, p)
		if err != nil {
			return nil, "", err
		}
		next := ""
		if result.Pagination.NextCursor != nil {
			next = *result.Pagination.NextCursor
		}
		return result.Items, next, nil
	})
	if err != nil {
		return err
	}
	sort.Slice(bindings, func(i, j int) bool { return bindings[i].Metadata.Name < bindings[j].Metadata.Name })

	var rows []bindingrevision.Row
	for _, b := range bindings {
		if b.Spec == nil {
			continue
		}
		environment := b.Spec.Environment
		if params.Environment != "" && environment != params.Environment {
			continue
		}
		if params.Project != "" && b.Spec.Owner.ProjectName != params.Project {
			continue
		}
		revs, err := r.revisionsOf(ctx, params.Namespace, b.Spec.Owner.ProjectName, b.Spec.Environment, b.Metadata.Name)
		if err != nil {
			return fmt.Errorf("list revisions of project release binding %q: %w", b.Metadata.Name, err)
		}
		for i := range revs {
			row := toRow(&revs[i])
			row.Project = b.Spec.Owner.ProjectName
			row.Binding = b.Metadata.Name
			row.Environment = environment
			rows = append(rows, row)
		}
	}
	return bindingrevision.PrintBindingTable(os.Stdout, rows, params.Project == "")
}

// Get shows one revision of a project release binding
func (r *ProjectReleaseBindingRevision) Get(params GetParams) error {
	if err := cmdutil.RequireFields("get", "projectreleasebindingrevision",
		map[string]string{"namespace": params.Namespace, "binding": params.Binding}); err != nil {
		return err
	}
	if params.Revision < 1 {
		return fmt.Errorf("--revision is required and must be at least 1")
	}
	if err := bindingrevision.ValidateOutput(params.Output); err != nil {
		return err
	}

	revs, err := r.revisions(context.Background(), params.Namespace, params.Binding)
	if err != nil {
		return err
	}
	for i := range revs {
		if revs[i].Spec.Revision != params.Revision {
			continue
		}
		if err := bindingrevision.CheckRevisionName(params.Name, revs[i].Metadata.Name,
			bindingrevision.DisplayName(revs[i].Spec.BindingSpec.Owner.ProjectName, revs[i].Spec.Revision)); err != nil {
			return err
		}
		if params.Output == bindingrevision.OutputYAML {
			return bindingrevision.PrintYAML(os.Stdout, revs[i])
		}
		if err := bindingrevision.PrintTable(os.Stdout, []bindingrevision.Row{toRow(&revs[i])}); err != nil {
			return err
		}
		return bindingrevision.PrintActivations(os.Stdout, revs[i].Spec.BindingSpec.Owner.ProjectName, revs[i].Status)
	}
	return fmt.Errorf("revision %d of project release binding %q not found", params.Revision, params.Binding)
}

// Delete deletes one revision of a project release binding: it shows the revision, checks
// with the server that it may be deleted, asks for confirmation unless Yes is
// set, and deletes it. The other revisions keep their numbers.
func (r *ProjectReleaseBindingRevision) Delete(params DeleteParams) error {
	if err := cmdutil.RequireFields("delete", "projectreleasebindingrevision",
		map[string]string{"namespace": params.Namespace, "binding": params.Binding}); err != nil {
		return err
	}
	if params.Revision < 1 {
		return fmt.Errorf("--revision is required and must be at least 1")
	}

	ctx := context.Background()
	revs, err := r.revisions(ctx, params.Namespace, params.Binding)
	if err != nil {
		return err
	}
	var target *gen.ProjectReleaseBindingRevision
	for i := range revs {
		if revs[i].Spec.Revision == params.Revision {
			target = &revs[i]
		}
	}
	if target == nil || target.Metadata.Name == "" {
		return fmt.Errorf("revision %d of project release binding %q not found; it may have been deleted",
			params.Revision, params.Binding)
	}
	if err := bindingrevision.CheckRevisionName(params.Name, target.Metadata.Name,
		bindingrevision.DisplayName(target.Spec.BindingSpec.Owner.ProjectName, target.Spec.Revision)); err != nil {
		return err
	}

	return bindingrevision.RunDelete(ctx, bindingrevision.DeleteOptions{
		Kind:     "project release binding",
		Binding:  params.Binding,
		Target:   toRow(target),
		Revision: params.Revision,
		DryRun:   params.DryRun,
		Yes:      params.Yes,
		Out:      os.Stdout,
		Confirm:  r.confirm,
	}, func(ctx context.Context, dryRun bool) (*gen.DeleteBindingRevisionResponse, error) {
		return r.client.DeleteProjectReleaseBindingRevision(ctx, params.Namespace, target.Metadata.Name,
			&gen.DeleteProjectReleaseBindingRevisionParams{Binding: &params.Binding, DryRun: &dryRun})
	})
}

// revisions returns a binding's revisions, newest first. A binding is the one
// binding of its project in its environment, so its history is that project's
// revisions in that environment.
func (r *ProjectReleaseBindingRevision) revisions(ctx context.Context, namespace, binding string) ([]gen.ProjectReleaseBindingRevision, error) {
	rb, err := r.client.GetProjectReleaseBinding(ctx, namespace, binding)
	if err != nil {
		return nil, err
	}
	if rb == nil || rb.Spec == nil {
		return nil, fmt.Errorf("project release binding %q not found in namespace %q", binding, namespace)
	}
	return r.revisionsOf(ctx, namespace, rb.Spec.Owner.ProjectName, rb.Spec.Environment, binding)
}

// revisionsOf returns the revisions of one binding of the project in one
// environment, filtered to the binding by name as well.
func (r *ProjectReleaseBindingRevision) revisionsOf(ctx context.Context, namespace, project, environment, binding string) ([]gen.ProjectReleaseBindingRevision, error) {
	return pagination.FetchAll(func(limit int, cursor string) ([]gen.ProjectReleaseBindingRevision, string, error) {
		p := &gen.ListProjectReleaseBindingRevisionsParams{Project: project, Environment: &environment, Binding: &binding, Limit: &limit}
		if cursor != "" {
			p.Cursor = &cursor
		}
		result, err := r.client.ListProjectReleaseBindingRevisions(ctx, namespace, p)
		if err != nil {
			return nil, "", err
		}
		next := ""
		if result.Pagination.NextCursor != nil {
			next = *result.Pagination.NextCursor
		}
		return result.Items, next, nil
	})
}

func toRow(rev *gen.ProjectReleaseBindingRevision) bindingrevision.Row {
	return bindingrevision.StatusRow(bindingrevision.Row{
		Name:      bindingrevision.DisplayName(rev.Spec.BindingSpec.Owner.ProjectName, rev.Spec.Revision),
		Cause:     string(rev.Spec.Cause),
		CreatedAt: rev.Metadata.CreationTimestamp,
		Message:   ptr.Deref(rev.Spec.Message, ""),
	}, rev.Status)
}
