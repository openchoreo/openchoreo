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
		printEnv      bool
		noSecrets     bool
		showSecrets   bool
		dryRun        bool
		localArgs     []string
		envFile       string
		statusFile    string
		format        string
		advertiseHost string
		bind          string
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
			"For a tool that reads the bindings rather than inheriting them, --env-file writes " +
			"them to a file once the tunnels are up and removes it when the session ends, and " +
			"--print-env --format json or dotenv prints them on stdout with progress on stderr. " +
			"The JSON also lists each tunnel with the env vars that point at it. Use " +
			"--advertise-host when the app reaches this machine under another name, such as " +
			"host.docker.internal from a container, and --bind to listen on an address other " +
			"than 127.0.0.1, such as the Docker bridge on Linux. A specific --bind address is " +
			"also the host the bindings name. --status-file keeps a JSON file with the " +
			"session's state, for a tool that shows it or waits for the session to be ready.\n\n" +
			"Values a dependency publishes through a Secret or ConfigMap are read in the data " +
			"plane and returned over the tunnel, so they never pass through the control plane. " +
			"They are placed in the subshell's environment and any --env-file (or, for file " +
			"bindings, in a session-scoped directory removed on exit) and are not printed unless " +
			"you ask for them with --print-env --show-secrets. Use --no-secrets to skip fetching " +
			"them.",
		Example: "  occ remote comp1/workload.yaml --env development\n" +
			"  occ remote comp1/workload.yaml comp2/workload.yaml --env development\n" +
			"  occ remote components/ --env development\n" +
			"  occ remote components/ ../shared/gateway.yaml --env development\n" +
			"  occ remote components/ --dry-run\n" +
			"  occ remote comp1/workload.yaml comp2/workload.yaml --local comp2=127.0.0.1:9091 --env development\n" +
			"  occ remote comp1/workload.yaml --env development -- npm run dev\n" +
			"  occ remote comp1/workload.yaml --env development --env-file .env.local -- npm run dev\n" +
			"  occ remote comp1/workload.yaml --env development --advertise-host host.docker.internal --env-file .env.containers\n" +
			"  occ remote comp1/workload.yaml --env development --bind 172.17.0.1 --env-file .env.containers\n" +
			"  occ remote comp1/workload.yaml --env development --env-file bindings.json --format json --status-file status.json\n" +
			"  occ remote comp1/workload.yaml --env development --print-env --format json",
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
			if err := validateOutputFlags(format, printEnv, envFile, advertiseHost); err != nil {
				return err
			}
			if bind != "" {
				if err := validateBind(bind); err != nil {
					return err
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

			// A command, or bindings printed for a program, owns stdout.
			progress := cmd.OutOrStdout()
			if len(command) > 0 || (printEnv && format != "") {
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
				EnvFile:        envFile,
				StatusFile:     statusFile,
				Format:         format,
				AdvertiseHost:  advertiseHost,
				Bind:           bind,
				EnvOut:         cmd.OutOrStdout(),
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
			"127.0.0.1:<the provider's declared endpoint port> when not given, with the "+
			"advertised host in place of 127.0.0.1 (see --advertise-host and --bind).")
	cmd.Flags().StringVar(&envFile, "env-file", "", "Write the bindings to this file once the "+
		"tunnels are up, and remove it when the session ends. It holds fetched secret values "+
		"unless --no-secrets is set, and stays behind if occ is killed or crashes, for you to "+
		"delete. Without a command after --, the tunnels stay open until Ctrl-C")
	cmd.Flags().StringVar(&statusFile, "status-file", "", "Keep this file up to date with the "+
		"session's state as JSON: starting, ready or degraded, each workload's renewal and "+
		"expiry, and each tunnel's state. It is removed when the session ends, and names occ's "+
		"process ID so a reader can tell a file left behind by a crash")
	cmd.Flags().StringVar(&format, "format", "", "Format of --print-env and --env-file: "+
		"json or dotenv. With --print-env, the bindings go to stdout and progress to stderr. "+
		"Defaults to text for --print-env and dotenv for --env-file")
	cmd.Flags().StringVar(&advertiseHost, "advertise-host", "", "Host the bindings point at, "+
		"such as host.docker.internal for an app in a container. Defaults to 127.0.0.1, or to "+
		"a specific --bind address. It does not change where the tunnels listen")
	cmd.Flags().StringVar(&bind, "bind", "", "IP address the tunnels listen on instead of "+
		"127.0.0.1, such as 172.17.0.1 for containers on Linux or 0.0.0.0 for every interface. "+
		"A specific address is also the host the bindings point at unless --advertise-host is "+
		"set. Anything that can reach a non-loopback address can use the tunnels with your access")
	// --no-secrets fetches nothing, so there is nothing for --show-secrets to print.
	cmd.MarkFlagsMutuallyExclusive("show-secrets", "no-secrets")
	cmd.MarkFlagsMutuallyExclusive("dry-run", "print-env")
	cmd.MarkFlagsMutuallyExclusive("dry-run", "env-file")
	cmd.MarkFlagsMutuallyExclusive("dry-run", "status-file")
	flags.AddNamespace(cmd)
	flags.AddEnvironment(cmd)
	return cmd
}

// validateOutputFlags checks --format, --env-file, and --advertise-host.
func validateOutputFlags(format string, printEnv bool, envFile, advertiseHost string) error {
	switch format {
	case "", formatJSON, formatDotenv:
	default:
		return fmt.Errorf("--format must be %s or %s", formatJSON, formatDotenv)
	}
	if format != "" && !printEnv && envFile == "" {
		return errors.New("--format needs --print-env or --env-file")
	}
	if advertiseHost != "" {
		return validateAdvertiseHost(advertiseHost)
	}
	return nil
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
