// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clustercomponenttype

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"

	"sigs.k8s.io/yaml"

	"github.com/openriti-platform/openriti/internal/occ/cmd/pagination"
	"github.com/openriti-platform/openriti/internal/occ/cmd/utils"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
)

// ClusterComponentType implements cluster component type operations
type ClusterComponentType struct {
	client client.Interface
}

// New creates a new cluster component type implementation
func New(c client.Interface) *ClusterComponentType {
	return &ClusterComponentType{client: c}
}

// List lists all cluster-scoped component types
func (c *ClusterComponentType) List() error {
	ctx := context.Background()

	items, err := pagination.FetchAll(func(limit int, cursor string) ([]gen.ClusterComponentType, string, error) {
		p := &gen.ListClusterComponentTypesParams{}
		p.Limit = &limit
		if cursor != "" {
			p.Cursor = &cursor
		}
		result, err := c.client.ListClusterComponentTypes(ctx, p)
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

// Get retrieves a single cluster component type and outputs it as YAML
func (c *ClusterComponentType) Get(params GetParams) error {
	ctx := context.Background()

	result, err := c.client.GetClusterComponentType(ctx, params.ClusterComponentTypeName)
	if err != nil {
		return err
	}

	data, err := yaml.Marshal(result)
	if err != nil {
		return fmt.Errorf("failed to marshal cluster component type to YAML: %w", err)
	}

	fmt.Print(string(data))
	return nil
}

// Delete deletes a single cluster component type
func (c *ClusterComponentType) Delete(params DeleteParams) error {
	ctx := context.Background()

	if err := c.client.DeleteClusterComponentType(ctx, params.ClusterComponentTypeName); err != nil {
		return err
	}

	fmt.Printf("ClusterComponentType '%s' deleted\n", params.ClusterComponentTypeName)
	return nil
}

func printList(items []gen.ClusterComponentType) error {
	if len(items) == 0 {
		fmt.Println("No cluster component types found")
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
