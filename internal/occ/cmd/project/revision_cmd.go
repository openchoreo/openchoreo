// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package project

import (
	"github.com/spf13/cobra"

	"github.com/openriti-platform/openriti/internal/occ/auth"
	"github.com/openriti-platform/openriti/internal/occ/cmd/bindingrevision"
	"github.com/openriti-platform/openriti/internal/occ/cmd/projectreleasebinding"
	"github.com/openriti-platform/openriti/internal/occ/cmd/projectreleasebindingrevision"
	"github.com/openriti-platform/openriti/internal/occ/cmdutil"
	"github.com/openriti-platform/openriti/internal/occ/flags"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
)

// The commands in this file are short forms of the projectreleasebinding rollback and
// projectreleasebindingrevision commands. They take the binding as an argument
// instead of --binding and run the same operations.

func newRevisionsCmd(f client.NewClientFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "revisions BINDING_NAME",
		Short: "List the revisions of a project release binding",
		Long: `List the revisions of one project release binding, newest first.

Short form of "occ projectreleasebindingrevision list --binding BINDING_NAME".`,
		Example: `  # List the revisions of a project release binding
  occ project revisions online-store-development --namespace acme-corp`,
		Args:    cmdutil.ExactOneArgWithUsage(),
		PreRunE: auth.RequireLogin(),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := bindingrevision.RequireBindingName(args[0]); err != nil {
				return err
			}
			cl, err := f()
			if err != nil {
				return err
			}
			return projectreleasebindingrevision.New(cl).List(projectreleasebindingrevision.ListParams{
				Namespace: flags.GetNamespace(cmd),
				Binding:   args[0],
			})
		},
	}
	flags.AddNamespace(cmd)
	return cmd
}

func newRevisionCmd(f client.NewClientFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "revision",
		Short: "Show or delete one revision of a project release binding",
		Long: `Show or delete one revision of a project release binding. To list a binding's
revisions, use "occ project revisions BINDING_NAME".`,
	}
	cmd.AddCommand(
		newRevisionGetCmd(f),
		newRevisionDeleteCmd(f),
	)
	return cmd
}

func newRevisionGetCmd(f client.NewClientFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get BINDING_NAME REVISION",
		Short: "Get a revision of a project release binding",
		Long: `Get one revision of a project release binding, as a table row followed by each time it became active
(when, the revision it replaced, and the reason given), or in full as YAML.

REVISION is the revision number (3), r3, or the revision's name.

Short form of "occ projectreleasebindingrevision get REVISION --binding BINDING_NAME".`,
		Example: `  # Show revision 3 of a project release binding
  occ project revision get online-store-development 3 --namespace acme-corp

  # Show the full revision, including the binding spec it recorded
  occ project revision get online-store-development 3 --namespace acme-corp -o yaml`,
		Args:    cobra.ExactArgs(2),
		PreRunE: auth.RequireLogin(),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := bindingrevision.RequireBindingName(args[0]); err != nil {
				return err
			}
			cl, err := f()
			if err != nil {
				return err
			}
			revision, err := bindingrevision.ParseRevisionName(args[1])
			if err != nil {
				return err
			}
			return projectreleasebindingrevision.New(cl).Get(projectreleasebindingrevision.GetParams{
				Namespace: flags.GetNamespace(cmd),
				Binding:   args[0],
				Revision:  revision,
				Name:      bindingrevision.NameArg(args[1]),
				Output:    bindingrevision.GetOutput(cmd),
			})
		},
	}
	flags.AddNamespace(cmd)
	bindingrevision.AddOutput(cmd)
	return cmd
}

func newRevisionDeleteCmd(f client.NewClientFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete BINDING_NAME REVISION",
		Short: "Delete a revision of a project release binding",
		Long: `Delete one revision from a project release binding's history. It can no longer be
rolled back to. The revision is shown and you are asked to confirm.

REVISION is the revision number (2), r2, or the revision's name.

Short form of "occ projectreleasebindingrevision delete REVISION --binding BINDING_NAME".`,
		Example: `  # Check that revision 2 can be deleted, without deleting it
  occ project revision delete online-store-development 2 --namespace acme-corp --dry-run

  # Delete revision 2, confirming interactively
  occ project revision delete online-store-development 2 --namespace acme-corp

  # Delete without a prompt (for scripts)
  occ project revision delete online-store-development 2 --namespace acme-corp --yes`,
		Args:    cobra.ExactArgs(2),
		PreRunE: auth.RequireLogin(),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := bindingrevision.RequireBindingName(args[0]); err != nil {
				return err
			}
			cl, err := f()
			if err != nil {
				return err
			}
			revision, err := bindingrevision.ParseRevisionName(args[1])
			if err != nil {
				return err
			}
			return projectreleasebindingrevision.New(cl).Delete(projectreleasebindingrevision.DeleteParams{
				Namespace: flags.GetNamespace(cmd),
				Binding:   args[0],
				Revision:  revision,
				Name:      bindingrevision.NameArg(args[1]),
				DryRun:    bindingrevision.GetDryRun(cmd),
				Yes:       bindingrevision.GetYes(cmd),
			})
		},
	}
	flags.AddNamespace(cmd)
	bindingrevision.AddDryRun(cmd, "Check that the revision can be deleted without deleting it")
	bindingrevision.AddYes(cmd, "Delete without asking for confirmation")
	return cmd
}

func newRollbackCmd(f client.NewClientFunc) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rollback BINDING_NAME",
		Short: "Roll a project release binding back to one of its revisions",
		Long: `Roll a project release binding back to the revision named with --revision or,
without it, to the revision that was active immediately before the current one.
The rollback is previewed first, including which resources it removes from the
project's namespace, and you are asked to confirm.

Short form of "occ projectreleasebinding rollback BINDING_NAME", which describes
the rollback in full.`,
		Example: `  # Roll back to the previously active revision, confirming interactively
  occ project rollback online-store-development --namespace acme-corp

  # Preview a rollback to revision 3 without changing anything
  occ project rollback online-store-development --namespace acme-corp --revision 3 --dry-run

  # Roll back to revision 3 without a prompt, recording why
  occ project rollback online-store-development --namespace acme-corp --revision 3 --yes --message "r4 broke the gateway"`,
		Args:    cmdutil.ExactOneArgWithUsage(),
		PreRunE: auth.RequireLogin(),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := bindingrevision.RequireBindingName(args[0]); err != nil {
				return err
			}
			cl, err := f()
			if err != nil {
				return err
			}
			revision, err := bindingrevision.GetRollbackRevision(cmd)
			if err != nil {
				return err
			}
			return projectreleasebinding.New(cl).Rollback(projectreleasebinding.RollbackParams{
				Namespace:                 flags.GetNamespace(cmd),
				ProjectReleaseBindingName: args[0],
				Revision:                  revision,
				DryRun:                    bindingrevision.GetDryRun(cmd),
				Yes:                       bindingrevision.GetYes(cmd),
				Message:                   flags.GetMessage(cmd),
			})
		},
	}
	projectreleasebinding.AddRollbackFlags(cmd)
	return cmd
}
