// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

// Package remote implements `occ remote` (tunnel one or more workloads' dependencies
// to the developer's machine).
package remote

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/openchoreo/openchoreo/internal/occ/auth"
	"github.com/openchoreo/openchoreo/internal/occ/cmdutil"
	"github.com/openchoreo/openchoreo/internal/occ/flags"
	"github.com/openchoreo/openchoreo/internal/releaseline"
)

// NewRemoteCmd builds the `remote` command.
func NewRemoteCmd() *cobra.Command {
	var (
		printEnv    bool
		noSecrets   bool
		showSecrets bool
		dryRun      bool
		localArgs   []string
	)

	cmd := &cobra.Command{
		Use:   "remote <path> [path...] [-- command [args...]]",
		Short: "Tunnel one or more workloads' dependencies to your machine",
		Long: "Resolve each workload's declared dependencies for an environment, open a local " +
			"TCP listener for each remote one, and start a subshell whose environment points at " +
			"those listeners — so the app runs locally against the environment's real upstreams.\n\n" +
			"Each argument is a path. A file contributes every Workload document it holds, and " +
			"a directory contributes every Workload document beneath it, recursively, so " +
			"`occ remote components/` is shorthand for naming each workload file in that tree. " +
			"Use --dry-run to see what a path expands to.\n\n" +
			"Every workload in the resolved set is treated as running on your machine. When one " +
			"of them declares an endpoint dependency on another's own component, that dependency " +
			"is wired directly to a local host:port instead of being tunneled — see --local.\n\n" +
			"To run a command instead of the subshell, put it after --. It gets the same " +
			"environment, the tunnels stay up while it runs, and occ exits with its exit code. " +
			"occ's own output goes to stderr, leaving stdout to the command. " +
			"When occ is asked to stop, the command's process group gets SIGTERM and 10 seconds " +
			"to exit before it is killed. Processes that leave the group, such as daemons, are " +
			"not stopped. On Windows, occ kills only the command, at once. This suits tools " +
			"that start their own processes, such as local orchestrators and IDE launchers.\n\n" +
			"Values a dependency publishes through a Secret or ConfigMap are read in the data " +
			"plane and returned over the tunnel, so they never pass through the control plane. " +
			"They are placed in the subshell's environment (or, for file bindings, in a " +
			"session-scoped directory removed on exit) and are not printed unless you ask for " +
			"them with --print-env --show-secrets. Use --no-secrets to skip fetching them.",
		Example: "  occ remote comp1/workload.yaml --env development\n" +
			"  occ remote comp1/workload.yaml comp2/workload.yaml --env development\n" +
			"  occ remote components/ --env development\n" +
			"  occ remote components/ ../shared/gateway.yaml --env development\n" +
			"  occ remote components/ --dry-run\n" +
			"  occ remote comp1/workload.yaml comp2/workload.yaml --local comp2=127.0.0.1:9091 --env development\n" +
			"  occ remote comp1/workload.yaml --env development -- npm run dev",
		Args: func(cmd *cobra.Command, args []string) error {
			_, _, err := sessionArgs(args, cmd.ArgsLenAtDash())
			return err
		},
		PreRunE: func(cmd *cobra.Command, args []string) error {
			if _, command, _ := sessionArgs(args, cmd.ArgsLenAtDash()); len(command) > 0 {
				switch {
				case printEnv:
					return errors.New("--print-env cannot be combined with a command after --")
				case dryRun:
					return errors.New("--dry-run cannot be combined with a command after --")
				}
			}
			// --dry-run reads local files only.
			if dryRun {
				return nil
			}
			return auth.RequireLogin()(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, command, err := sessionArgs(args, cmd.ArgsLenAtDash())
			if err != nil {
				return err
			}
			overrides, err := parseLocalOverrides(localArgs)
			if err != nil {
				return err
			}

			// --dry-run reads local files only, so it must not need a control plane.
			var resolver Resolver
			if !dryRun {
				if resolver, err = newHTTPResolver(); err != nil {
					return err
				}
			}
			// Tunnels live for the session; Ctrl-C / SIGTERM tears everything down.
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			// A command owns stdout, so a program can read what it prints.
			progress := cmd.OutOrStdout()
			if len(command) > 0 {
				progress = cmd.ErrOrStderr()
			}
			err = New(resolver).Connect(ctx, ConnectParams{
				WorkloadPaths:  paths,
				Namespace:      flags.GetNamespace(cmd),
				Environment:    flags.GetEnvironment(cmd),
				LocalOverrides: overrides,
				PrintEnv:       printEnv,
				ShowSecrets:    showSecrets,
				NoSecrets:      noSecrets,
				DryRun:         dryRun,
				Command:        command,
			}, progress)
			// The command already reported its own failure; occ only passes its code on.
			var exitErr *cmdutil.ExitCodeError
			if errors.As(err, &exitErr) {
				cmd.SilenceErrors = true
			}
			return err
		},
	}

	cmd.Flags().BoolVar(&printEnv, "print-env", false,
		"Print resolved env bindings and hold tunnels open instead of spawning a subshell")
	cmd.Flags().BoolVar(&showSecrets, "show-secrets", false,
		"With --print-env, print fetched secret and configmap values in full instead of "+
			"redacting them. The values land in your terminal scrollback")
	cmd.Flags().BoolVar(&noSecrets, "no-secrets", false,
		"Do not fetch secret- or configmap-backed dependency values; report them as "+
			"unresolved instead, so no credential enters the local process")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false,
		"Print the workloads the given paths expand to and exit, without resolving "+
			"dependencies or contacting the control plane")
	cmd.Flags().StringArrayVar(&localArgs, "local", nil,
		"Override the local host:port for a cross-linked dependency's provider component "+
			"(component=host:port, or component@line=host:port for a release line), e.g. --local "+
			"comp2=127.0.0.1:9091. Repeatable. Defaults to "+
			"127.0.0.1:<the provider's declared endpoint port> when not given.")
	// --no-secrets fetches nothing, so there is nothing for --show-secrets to print.
	cmd.MarkFlagsMutuallyExclusive("show-secrets", "no-secrets")
	cmd.MarkFlagsMutuallyExclusive("dry-run", "print-env")
	flags.AddNamespace(cmd)
	flags.AddEnvironment(cmd)
	return cmd
}

// sessionArgs splits the positional args at -- (dash is cobra's ArgsLenAtDash, -1 when
// there is none) into the workload paths and the command to run instead of the subshell.
func sessionArgs(args []string, dash int) (paths, command []string, err error) {
	if dash < 0 {
		if len(args) == 0 {
			return nil, nil, errors.New("at least one workload path is required")
		}
		return args, nil, nil
	}
	paths, command = args[:dash], args[dash:]
	if len(paths) == 0 {
		return nil, nil, errors.New("at least one workload path is required before --")
	}
	if len(command) == 0 {
		return nil, nil, errors.New("no command after --")
	}
	return paths, command, nil
}

// parseLocalOverrides parses --local component=host:port values into a lookup keyed
// by componentRef. component@line names a release line, and component@main its main line.
func parseLocalOverrides(raw []string) (map[string]LocalTarget, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	overrides := make(map[string]LocalTarget, len(raw))
	for _, v := range raw {
		component, hostport, ok := strings.Cut(v, "=")
		if !ok || component == "" || hostport == "" {
			return nil, fmt.Errorf("invalid --local value %q: expected component=host:port", v)
		}
		if name, line, hasLine := strings.Cut(component, "@"); hasLine {
			if name == "" || line == "" {
				return nil, fmt.Errorf("invalid --local value %q: expected component@line=host:port", v)
			}
			component = componentRef(name, releaseline.Normalize(line))
		}
		host, portStr, err := net.SplitHostPort(hostport)
		if err != nil {
			return nil, fmt.Errorf("invalid --local value %q: %w", v, err)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			return nil, fmt.Errorf("invalid --local value %q: port must be numeric", v)
		}
		overrides[component] = LocalTarget{Host: host, Port: port}
	}
	return overrides, nil
}
