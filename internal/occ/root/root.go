// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package root

import (
	"github.com/spf13/cobra"

	"github.com/openriti-platform/openriti/internal/occ/cmd/apply"
	"github.com/openriti-platform/openriti/internal/occ/cmd/auditlogs"
	"github.com/openriti-platform/openriti/internal/occ/cmd/authzrole"
	"github.com/openriti-platform/openriti/internal/occ/cmd/authzrolebinding"
	"github.com/openriti-platform/openriti/internal/occ/cmd/clusterauthzrole"
	"github.com/openriti-platform/openriti/internal/occ/cmd/clusterauthzrolebinding"
	"github.com/openriti-platform/openriti/internal/occ/cmd/clustercomponenttype"
	"github.com/openriti-platform/openriti/internal/occ/cmd/clusterdataplane"
	"github.com/openriti-platform/openriti/internal/occ/cmd/clusterendpointtype"
	"github.com/openriti-platform/openriti/internal/occ/cmd/clusterobservabilityplane"
	"github.com/openriti-platform/openriti/internal/occ/cmd/clusterprojecttype"
	"github.com/openriti-platform/openriti/internal/occ/cmd/clusterresourcetype"
	"github.com/openriti-platform/openriti/internal/occ/cmd/clustertrait"
	"github.com/openriti-platform/openriti/internal/occ/cmd/clusterworkflow"
	"github.com/openriti-platform/openriti/internal/occ/cmd/clusterworkflowplane"
	"github.com/openriti-platform/openriti/internal/occ/cmd/component"
	"github.com/openriti-platform/openriti/internal/occ/cmd/componentrelease"
	"github.com/openriti-platform/openriti/internal/occ/cmd/componenttype"
	"github.com/openriti-platform/openriti/internal/occ/cmd/config"
	"github.com/openriti-platform/openriti/internal/occ/cmd/dataplane"
	"github.com/openriti-platform/openriti/internal/occ/cmd/deploymentpipeline"
	"github.com/openriti-platform/openriti/internal/occ/cmd/endpoint"
	"github.com/openriti-platform/openriti/internal/occ/cmd/endpointrelease"
	"github.com/openriti-platform/openriti/internal/occ/cmd/endpointreleasebinding"
	"github.com/openriti-platform/openriti/internal/occ/cmd/endpointtype"
	"github.com/openriti-platform/openriti/internal/occ/cmd/environment"
	"github.com/openriti-platform/openriti/internal/occ/cmd/export"
	"github.com/openriti-platform/openriti/internal/occ/cmd/login"
	"github.com/openriti-platform/openriti/internal/occ/cmd/logout"
	"github.com/openriti-platform/openriti/internal/occ/cmd/namespace"
	"github.com/openriti-platform/openriti/internal/occ/cmd/observabilityalertsnotificationchannel"
	"github.com/openriti-platform/openriti/internal/occ/cmd/observabilityplane"
	"github.com/openriti-platform/openriti/internal/occ/cmd/project"
	"github.com/openriti-platform/openriti/internal/occ/cmd/projectrelease"
	"github.com/openriti-platform/openriti/internal/occ/cmd/projectreleasebinding"
	"github.com/openriti-platform/openriti/internal/occ/cmd/projectreleasebindingrevision"
	"github.com/openriti-platform/openriti/internal/occ/cmd/projecttype"
	"github.com/openriti-platform/openriti/internal/occ/cmd/releasebinding"
	"github.com/openriti-platform/openriti/internal/occ/cmd/releasebindingrevision"
	"github.com/openriti-platform/openriti/internal/occ/cmd/remote"
	"github.com/openriti-platform/openriti/internal/occ/cmd/resource"
	"github.com/openriti-platform/openriti/internal/occ/cmd/resourcerelease"
	"github.com/openriti-platform/openriti/internal/occ/cmd/resourcereleasebinding"
	"github.com/openriti-platform/openriti/internal/occ/cmd/resourcereleasebindingrevision"
	"github.com/openriti-platform/openriti/internal/occ/cmd/resourcetype"
	"github.com/openriti-platform/openriti/internal/occ/cmd/secret"
	"github.com/openriti-platform/openriti/internal/occ/cmd/secretreference"
	"github.com/openriti-platform/openriti/internal/occ/cmd/trait"
	"github.com/openriti-platform/openriti/internal/occ/cmd/version"
	"github.com/openriti-platform/openriti/internal/occ/cmd/workflow"
	"github.com/openriti-platform/openriti/internal/occ/cmd/workflowplane"
	"github.com/openriti-platform/openriti/internal/occ/cmd/workflowrun"
	"github.com/openriti-platform/openriti/internal/occ/cmd/workload"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
)

// BuildRootCmd assembles the root command with all subcommands.
func BuildRootCmd() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:   "occ",
		Short: "OpenRiti CLI",
		Long:  "occ is the command-line interface for OpenRiti.",
	}

	f := client.NewClientFunc(func() (client.Interface, error) {
		return client.NewClient()
	})

	rootCmd.AddCommand(
		apply.NewApplyCmd(f),
		export.NewExportCmd(f),
		login.NewLoginCmd(),
		logout.NewLogoutCmd(),
		config.NewConfigCmd(),
		version.NewVersionCmd(),
		componentrelease.NewComponentReleaseCmd(f),
		resourcerelease.NewResourceReleaseCmd(f),
		endpointrelease.NewEndpointReleaseCmd(f),
		projectrelease.NewProjectReleaseCmd(f),
		resourcereleasebinding.NewResourceReleaseBindingCmd(f),
		resourcereleasebindingrevision.NewResourceReleaseBindingRevisionCmd(f),
		endpointreleasebinding.NewEndpointReleaseBindingCmd(f),
		projectreleasebinding.NewProjectReleaseBindingCmd(f),
		projectreleasebindingrevision.NewProjectReleaseBindingRevisionCmd(f),
		releasebinding.NewReleaseBindingCmd(f),
		releasebindingrevision.NewReleaseBindingRevisionCmd(f),
		namespace.NewNamespaceCmd(f),
		project.NewProjectCmd(f),
		component.NewComponentCmd(f),
		resource.NewResourceCmd(f),
		endpoint.NewEndpointCmd(f),
		environment.NewEnvironmentCmd(f),
		dataplane.NewDataPlaneCmd(f),
		workflowplane.NewWorkflowPlaneCmd(f),
		observabilityplane.NewObservabilityPlaneCmd(f),
		componenttype.NewComponentTypeCmd(f),
		resourcetype.NewResourceTypeCmd(f),
		endpointtype.NewEndpointTypeCmd(f),
		projecttype.NewProjectTypeCmd(f),
		clustercomponenttype.NewClusterComponentTypeCmd(f),
		clusterresourcetype.NewClusterResourceTypeCmd(f),
		clusterendpointtype.NewClusterEndpointTypeCmd(f),
		clusterprojecttype.NewClusterProjectTypeCmd(f),
		clusterdataplane.NewClusterDataPlaneCmd(f),
		clusterobservabilityplane.NewClusterObservabilityPlaneCmd(f),
		clusterworkflowplane.NewClusterWorkflowPlaneCmd(f),
		trait.NewTraitCmd(f),
		clustertrait.NewClusterTraitCmd(f),
		clusterworkflow.NewClusterWorkflowCmd(f),
		clusterauthzrole.NewClusterAuthzRoleCmd(f),
		clusterauthzrolebinding.NewClusterAuthzRoleBindingCmd(f),
		authzrole.NewAuthzRoleCmd(f),
		authzrolebinding.NewAuthzRoleBindingCmd(f),
		workflow.NewWorkflowCmd(f),
		workflowrun.NewWorkflowRunCmd(f),
		secretreference.NewSecretReferenceCmd(f),
		secret.NewSecretCmd(f),
		workload.NewWorkloadCmd(f),
		deploymentpipeline.NewDeploymentPipelineCmd(f),
		observabilityalertsnotificationchannel.NewObservabilityAlertsNotificationChannelCmd(f),
		auditlogs.NewAuditLogsCmd(f),
		remote.NewRemoteCmd(),
	)

	return rootCmd
}
