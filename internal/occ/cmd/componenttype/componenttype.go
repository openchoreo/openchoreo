// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package componenttype

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"

	"sigs.k8s.io/yaml"

	"github.com/openriti-platform/openriti/internal/occ/cmd/pagination"
	"github.com/openriti-platform/openriti/internal/occ/cmd/utils"
	"github.com/openriti-platform/openriti/internal/occ/cmdutil"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
)

// ComponentType implements component type operations
type ComponentType struct {
	client client.Interface
}

// New creates a new component type implementation
func New(c client.Interface) *ComponentType {
	return &ComponentType{client: c}
}

// List lists all component types in a namespace
func (ct *ComponentType) List(params ListParams) error {
	if err := cmdutil.RequireFields("list", "componenttype", map[string]string{"namespace": params.Namespace}); err != nil {
		return err
	}

	ctx := context.Background()

	items, err := pagination.FetchAll(func(limit int, cursor string) ([]gen.ComponentType, string, error) {
		p := &gen.ListComponentTypesParams{}
		p.Limit = &limit
		if cursor != "" {
			p.Cursor = &cursor
		}
		result, err := ct.client.ListComponentTypes(ctx, params.Namespace, p)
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
	return printList(items)
}

// Get retrieves a single component type and outputs it as YAML
func (ct *ComponentType) Get(params GetParams) error {
	if err := cmdutil.RequireFields("get", "componenttype", map[string]string{"namespace": params.Namespace}); err != nil {
		return err
	}

	ctx := context.Background()

	result, err := ct.client.GetComponentType(ctx, params.Namespace, params.ComponentTypeName)
	if err != nil {
		return err
	}

	data, err := yaml.Marshal(result)
	if err != nil {
		return fmt.Errorf("failed to marshal component type to YAML: %w", err)
	}

	fmt.Print(string(data))
	return nil
}

// Delete deletes a single component type
func (ct *ComponentType) Delete(params DeleteParams) error {
	if err := cmdutil.RequireFields("delete", "componenttype", map[string]string{"namespace": params.Namespace, "name": params.ComponentTypeName}); err != nil {
		return err
	}

	ctx := context.Background()

	if err := ct.client.DeleteComponentType(ctx, params.Namespace, params.ComponentTypeName); err != nil {
		return err
	}

	fmt.Printf("ComponentType '%s' deleted\n", params.ComponentTypeName)
	return nil
}

func printList(items []gen.ComponentType) error {
	if len(items) == 0 {
		fmt.Println("No component types found")
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "NAME\tWORKLOAD TYPE\tAGE")

	for _, ct := range items {
		workloadType := ""
		if ct.Spec != nil {
			workloadType = string(ct.Spec.WorkloadType)
		}
		age := ""
		if ct.Metadata.CreationTimestamp != nil {
			age = utils.FormatAge(*ct.Metadata.CreationTimestamp)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n",
			ct.Metadata.Name,
			workloadType,
			age)
	}

	return w.Flush()
}
