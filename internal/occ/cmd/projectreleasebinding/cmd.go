// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package projectreleasebinding

import (
	"github.com/spf13/cobra"

	"github.com/openriti-platform/openriti/internal/occ/auth"
	"github.com/openriti-platform/openriti/internal/occ/cmd/bindingrevision"
	"github.com/openriti-platform/openriti/internal/occ/cmdutil"
	"github.com/openriti-platform/openriti/internal/occ/flags"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
)

func NewProjectReleaseBindingCmd(f client.NewClientFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "projectreleasebinding",
		Aliases: []string{"projectreleasebindings", "prb"},
		Short:   "Manage project release bindings",
		Long:    "Commands for managing project release bindings.",
	}
	cmd.AddCommand(
		newListCmd(f),
		newGetCmd(f),
		newDeleteCmd(f),
		newRollbackCmd(f),
	)
	return cmd
}

func newListCmd(f client.NewClientFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List project release bindings",
		Long:  `List all project release bindings in a namespace, optionally filtered by project.`,
		Example: `  # List all project release bindings in a namespace
  occ projectreleasebinding list --namespace acme-corp

  # List bindings for a specific project
  occ projectreleasebinding list --namespace acme-corp --project online-store`,
		PreRunE: auth.RequireLogin(),
		RunE: func(cmd *cobra.Command, args []string) error {
			cl, err := f()
			if err != nil {
				return err
			}
			return New(cl).List(ListParams{
				Namespace: flags.GetNamespace(cmd),
				Project:   flags.GetProject(cmd),
			})
		},
	}
	flags.AddNamespace(cmd)
	flags.AddProject(cmd)
	return cmd
}

func newGetCmd(f client.NewClientFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get [PROJECT_RELEASE_BINDING_NAME]",
		Short: "Get a project release binding",
		Long:  `Get a project release binding and display its details in YAML format.`,
		Example: `  # Get a project release binding
  occ projectreleasebinding get online-store-dev --namespace acme-corp`,
		Args:    cmdutil.ExactOneArgWithUsage(),
		PreRunE: auth.RequireLogin(),
		RunE: func(cmd *cobra.Command, args []string) error {
			cl, err := f()
			if err != nil {
				return err
			}
			return New(cl).Get(GetParams{
				Namespace:                 flags.GetNamespace(cmd),
				ProjectReleaseBindingName: args[0],
			})
		},
	}
	flags.AddNamespace(cmd)
	return cmd
}

func newDeleteCmd(f client.NewClientFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete [PROJECT_RELEASE_BINDING_NAME]",
		Short: "Delete a project release binding",
		Long:  `Delete a project release binding by name.`,
		Example: `  # Delete a project release binding
  occ projectreleasebinding delete online-store-dev --namespace acme-corp`,
		Args:    cmdutil.ExactOneArgWithUsage(),
		PreRunE: auth.RequireLogin(),
		RunE: func(cmd *cobra.Command, args []string) error {
			cl, err := f()
			if err != nil {
				return err
			}
			return New(cl).Delete(DeleteParams{
				Namespace:                 flags.GetNamespace(cmd),
				ProjectReleaseBindingName: args[0],
			})
		},
	}
	flags.AddNamespace(cmd)
	return cmd
}

func newRollbackCmd(f client.NewClientFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rollback [PROJECT_RELEASE_BINDING_NAME]",
		Short: "Roll a project release binding back to one of its revisions",
		Long: `Restore the binding spec recorded by one of the binding's revisions -- the
ProjectRelease it pinned and its environment configs: the one named with
--revision or, without it, the revision that was active immediately before the
current one (like kubectl rollout undo). That follows activation history, not
revision numbers. If it was deleted, or the history cannot say which it was,
nothing is changed; name a revision instead. List the revisions with
"occ projectreleasebindingrevision list --binding <name>".

Rolling a project back re-applies the older release's resources to the
project's namespace, so resources only the current release declares are
removed; the preview warns which. Bindings in Observe mode record no revisions
and cannot be rolled back.

The rollback is previewed first: the spec fields it changes and any pre-flight
warnings are printed, and you are asked to confirm. No revision is created: the
controller makes the target revision active again, under its own name and number.`,
		Example: `  # Roll back to the previously active revision, confirming interactively
  occ projectreleasebinding rollback online-store-development --namespace acme-corp

  # Preview a rollback to revision 3 without changing anything
  occ projectreleasebinding rollback online-store-development --namespace acme-corp --revision 3 --dry-run

  # Roll back to revision 3 without a prompt (for scripts), recording why
  occ projectreleasebinding rollback online-store-development --namespace acme-corp --revision 3 --yes -m "r4 broke the gateway"`,
		Args:    cmdutil.ExactOneArgWithUsage(),
		PreRunE: auth.RequireLogin(),
		RunE: func(cmd *cobra.Command, args []string) error {
			cl, err := f()
			if err != nil {
				return err
			}
			revision, err := bindingrevision.GetRollbackRevision(cmd)
			if err != nil {
				return err
			}
			return New(cl).Rollback(RollbackParams{
				Namespace:                 flags.GetNamespace(cmd),
				ProjectReleaseBindingName: args[0],
				Revision:                  revision,
				DryRun:                    bindingrevision.GetDryRun(cmd),
				Yes:                       bindingrevision.GetYes(cmd),
				Message:                   flags.GetMessage(cmd),
			})
		},
	}
	AddRollbackFlags(cmd)
	return cmd
}

// AddRollbackFlags adds the flags of a project release binding rollback, shared
// with its short form, occ project rollback.
func AddRollbackFlags(cmd *cobra.Command) {
	flags.AddNamespace(cmd)
	bindingrevision.AddRollbackRevision(cmd)
	bindingrevision.AddDryRun(cmd, "Show the changes and warnings the rollback would produce without applying it")
	bindingrevision.AddYes(cmd, "Roll back without a preview or confirmation; the warnings are printed with the result")
	flags.AddMessage(cmd, "Optional reason for the rollback, shown on the binding's events and in the audit log")
}
