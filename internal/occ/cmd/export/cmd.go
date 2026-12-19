// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package export

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/openriti-platform/openriti/internal/occ/auth"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
)

// NewExportCmd builds the command for exporting configuration as YAML files.
func NewExportCmd(f client.NewClientFunc) *cobra.Command {
	var params Params
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export OpenRiti configuration as YAML manifests",
		Long: `Export supported OpenRiti configuration across the cluster into a GitOps
directory tree, with one YAML manifest per resource. Requires unrestricted
read access to all supported resource kinds.

Re-export skips identical files and replaces changed managed manifests,
including local edits. It removes files for resources deleted from the cluster.
Unrelated files are preserved. Status and server metadata are removed from
exported manifests.

By default, resources are exported in the mono-repository layout. Use
--multi-repo to write platform and application repositories under the output
directory, or --mono-repo to explicitly select the default layout.

Releases include the last three calendar months (UTC), binding-referenced
releases, and releases without creation timestamps. Use --all-releases for the
complete history. Existing older release files are preserved while their
releases remain in the cluster.

Shows export progress and a summary of file changes and release history.`,
		Example: `  occ export -o ./gitops-export
  occ export --output /path/to/gitops-repository
  occ export -o .
  occ export -o ./gitops-export --mono-repo
  occ export -o ./gitops-export --multi-repo
  occ export -o ./gitops-export --all-releases`,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.NoArgs(cmd, args); err != nil {
				return err
			}
			return params.validate()
		},
		PreRunE: auth.RequireLogin(),
		RunE: func(cmd *cobra.Command, _ []string) error {
			needsConfirmation, err := needsLayoutSwitchConfirmation(cmd.Context(), params.OutputDir, params.MultiRepo)
			if err != nil {
				return err
			}
			if needsConfirmation {
				input, ok := cmd.InOrStdin().(*os.File)
				if !ok || !term.IsTerminal(int(input.Fd())) {
					return fmt.Errorf("cannot switch export layouts without an interactive terminal")
				}
				confirmed, err := confirmLayoutSwitch(cmd.InOrStdin(), cmd.OutOrStdout(), params.MultiRepo)
				if err != nil {
					return err
				}
				if !confirmed {
					_, err := fmt.Fprintln(cmd.OutOrStdout(), "Export cancelled.")
					return err
				}
			}
			c, err := f()
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Exporting resources..."); err != nil {
				return err
			}
			result, err := Run(cmd.Context(), c, params)
			if err != nil {
				return err
			}
			for _, warning := range result.Warnings {
				if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", warning); err != nil {
					return err
				}
			}
			return writeExportSummary(cmd.OutOrStdout(), result)
		},
	}
	cmd.Flags().StringVarP(&params.OutputDir, "output", "o", "", "Directory for exported YAML manifests (required)")
	cmd.Flags().BoolVar(&params.AllReleases, "all-releases", false, "Export all releases instead of recent and binding-referenced releases")
	cmd.Flags().BoolVar(&params.MultiRepo, "multi-repo", false, "Export platform and application repositories under the output directory")
	cmd.Flags().BoolVar(&params.MonoRepo, "mono-repo", false, "Export in the default mono-repository layout")
	cmd.MarkFlagsMutuallyExclusive("multi-repo", "mono-repo")
	_ = cmd.MarkFlagRequired("output")
	return cmd
}

func confirmLayoutSwitch(input io.Reader, output io.Writer, multiRepo bool) (bool, error) {
	target := "mono-repo"
	existing := "multi-repo"
	if multiRepo {
		target = "multi-repo"
		existing = "mono-repo"
	}
	prompt := fmt.Sprintf("Replace the existing %s export with %s layout? [y/N] ", existing, target)
	if _, err := fmt.Fprint(output, prompt); err != nil {
		return false, err
	}
	answer, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && err != io.EOF {
		return false, err
	}
	if _, err := fmt.Fprintln(output); err != nil {
		return false, err
	}
	return strings.EqualFold(strings.TrimSpace(answer), "y") ||
		strings.EqualFold(strings.TrimSpace(answer), "yes"), nil
}

func writeExportSummary(output io.Writer, result *ExportResult) error {
	summary := fmt.Sprintf("\nExport completed\n  Output:      %s\n  Resources:   %d selected resource(s)\n\n"+
		"Files:\n  CREATED   UPDATED   UNCHANGED   DELETED\n  %-10d%-10d%-12d%d\n\nRelease history:\n",
		result.OutputDir, len(result.Files), result.Counts.Created, result.Counts.Updated, result.Counts.Unchanged, result.Counts.Deleted)
	if result.ReleaseCutoff == nil {
		summary += "  Policy:        All releases\n"
	} else {
		summary += fmt.Sprintf("  Policy:        Last 3 calendar months, plus binding-referenced releases\n"+
			"  Cutoff (UTC):  %s (inclusive)\n",
			result.ReleaseCutoff.UTC().Format(time.RFC3339Nano))
	}
	_, err := fmt.Fprint(output, summary)
	return err
}
