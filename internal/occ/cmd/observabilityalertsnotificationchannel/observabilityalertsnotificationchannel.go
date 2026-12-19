// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package observabilityalertsnotificationchannel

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

// ObservabilityAlertsNotificationChannel implements observability alerts notification channel operations
type ObservabilityAlertsNotificationChannel struct {
	client client.Interface
}

// New creates a new observability alerts notification channel implementation
func New(c client.Interface) *ObservabilityAlertsNotificationChannel {
	return &ObservabilityAlertsNotificationChannel{client: c}
}

// List lists all observability alerts notification channels in a namespace
func (o *ObservabilityAlertsNotificationChannel) List(params ListParams) error {
	if err := cmdutil.RequireFields("list", "observabilityalertsnotificationchannel", map[string]string{"namespace": params.Namespace}); err != nil {
		return err
	}

	ctx := context.Background()
	items, err := pagination.FetchAll(func(limit int, cursor string) ([]gen.ObservabilityAlertsNotificationChannel, string, error) {
		p := &gen.ListObservabilityAlertsNotificationChannelsParams{}
		p.Limit = &limit
		if cursor != "" {
			p.Cursor = &cursor
		}
		result, err := o.client.ListObservabilityAlertsNotificationChannels(ctx, params.Namespace, p)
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

// Get retrieves a single observability alerts notification channel and outputs it as YAML
func (o *ObservabilityAlertsNotificationChannel) Get(params GetParams) error {
	if err := cmdutil.RequireFields("get", "observabilityalertsnotificationchannel", map[string]string{"namespace": params.Namespace}); err != nil {
		return err
	}

	ctx := context.Background()
	result, err := o.client.GetObservabilityAlertsNotificationChannel(ctx, params.Namespace, params.ChannelName)
	if err != nil {
		return err
	}

	data, err := yaml.Marshal(result)
	if err != nil {
		return fmt.Errorf("failed to marshal observability alerts notification channel to YAML: %w", err)
	}

	fmt.Print(string(data))
	return nil
}

// Delete deletes a single observability alerts notification channel
func (o *ObservabilityAlertsNotificationChannel) Delete(params DeleteParams) error {
	if err := cmdutil.RequireFields("delete", "observabilityalertsnotificationchannel", map[string]string{"namespace": params.Namespace, "name": params.ChannelName}); err != nil {
		return err
	}

	ctx := context.Background()
	if err := o.client.DeleteObservabilityAlertsNotificationChannel(ctx, params.Namespace, params.ChannelName); err != nil {
		return err
	}

	fmt.Printf("ObservabilityAlertsNotificationChannel '%s' deleted\n", params.ChannelName)
	return nil
}

func printList(items []gen.ObservabilityAlertsNotificationChannel) error {
	if len(items) == 0 {
		fmt.Println("No observability alerts notification channels found")
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "NAME\tTYPE\tENVIRONMENT\tSTATUS\tSECRETS\tAGE")

	for _, ch := range items {
		channelType := ""
		env := ""
		if ch.Spec != nil {
			channelType = string(ch.Spec.Type)
			env = ch.Spec.Environment
		}
		age := ""
		if ch.Metadata.CreationTimestamp != nil {
			age = utils.FormatAge(*ch.Metadata.CreationTimestamp)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			ch.Metadata.Name,
			channelType,
			env,
			conditionReason(ch.Status, "Ready"),
			conditionReason(ch.Status, "SecretsReady"),
			age)
	}

	return w.Flush()
}

// conditionReason returns the reason of the channel's condition of the given type, or "" if it is not set.
// The SecretsReady reason shows where the channel's secret values come from, including the deprecated
// DeprecatedKubernetesSecret.
func conditionReason(status *gen.ObservabilityAlertsNotificationChannelStatus, conditionType string) string {
	if status == nil || status.Conditions == nil {
		return ""
	}
	for _, c := range *status.Conditions {
		if c.Type == conditionType {
			return c.Reason
		}
	}
	return ""
}
