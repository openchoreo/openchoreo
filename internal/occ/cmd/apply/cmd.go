// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package apply

import (
	"github.com/spf13/cobra"

	"github.com/openriti-platform/openriti/internal/occ/auth"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
)

func NewApplyCmd(f client.NewClientFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "apply",
		Short: "Apply OpenRiti resources by file name or stdin",
		Long: `Apply a configuration file, directory, or standard input to create or update OpenRiti resources.

Examples:
  # Apply a namespace configuration
  occ apply -f namespace.yaml

  # Apply all YAML manifests in a directory
  occ apply -f manifests/

  # Apply resources from standard input
  cat namespace.yaml | occ apply -f -

  # Preview resources that would be created or updated without making changes
  occ apply -f namespace.yaml --dry-run`,
		PreRunE: auth.RequireLogin(),
		RunE: func(cmd *cobra.Command, args []string) error {
			filePath, _ := cmd.Flags().GetString("file")
			dryRun, _ := cmd.Flags().GetBool("dry-run")
			cl, err := f()
			if err != nil {
				return err
			}
			return Apply(cl.(*client.Client), Params{
				FilePath: filePath,
				DryRun:   dryRun,
			})
		},
	}
	cmd.Flags().StringP("file", "f", "", "Path to the configuration file or directory to apply, or '-' to read from standard input")
	cmd.Flags().Bool("dry-run", false, "Preview client-side changes without sending requests or performing server-side validation")
	return cmd
}
