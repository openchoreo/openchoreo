// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"io"
	"net"
)

// ConnectParams are the inputs to `occ remote`.
type ConnectParams struct {
	// WorkloadPaths are paths to one or more local files or directories. A file
	// contributes every Workload document it holds; a directory contributes every
	// Workload document beneath it, recursively. When an endpoint dependency declared
	// by one workload matches another discovered workload's own (namespace, project,
	// component) identity, it is wired directly to a local host:port instead of being
	// tunneled through the control plane.
	WorkloadPaths []string
	// Namespace is the control-plane namespace (org). Falls back to each workload
	// file's metadata.namespace when set there.
	Namespace string
	// Environment is the target environment to resolve dependencies for.
	Environment string
	// LocalOverrides overrides the local host:port for a cross-linked endpoint
	// dependency, keyed by the provider's component name. Absent entries default to
	// <the advertised host>:<the provider's own declared endpoint port>.
	LocalOverrides map[string]LocalTarget
	// PrintEnv, when set, prints the resolved env bindings and holds the tunnels open
	// instead of spawning a subshell.
	PrintEnv bool
	// ShowSecrets prints fetched values in full under --print-env instead of redacting
	// them. Explicit because the output lands in scrollback and pasted bug reports.
	ShowSecrets bool
	// NoSecrets skips fetching secret- and configmap-backed values over the tunnel, so
	// no credential enters the local process. Those bindings are reported as omitted
	// instead, which is how `occ remote` behaved before value resolution existed.
	NoSecrets bool
	// DryRun prints the workloads WorkloadPaths expand to and returns, without
	// resolving dependencies or contacting the control plane.
	DryRun bool
	// Command, when set, runs in place of the subshell with the same environment, and
	// the session ends when it exits.
	Command []string
	// EnvFile, when set, is written with the bindings once the tunnels are up and
	// removed when the session ends. Without Command it holds the tunnels open like
	// PrintEnv.
	EnvFile string
	// StatusFile, when set, is kept up to date with the session's state as JSON from the
	// start of the session, and removed when it ends.
	StatusFile string
	// Format is how PrintEnv and EnvFile render the bindings: formatJSON, formatDotenv,
	// or empty for the default (text for PrintEnv, dotenv for EnvFile).
	Format string
	// AdvertiseHost is the host written into the bindings in place of 127.0.0.1, for an
	// app that reaches this machine under another name, such as a container using
	// host.docker.internal. It does not change where the tunnels listen.
	AdvertiseHost string
	// Bind is the IP address every tunnel listens on, 127.0.0.1 when empty, such as the
	// Docker bridge address for containers on Linux.
	Bind string
	// EnvOut is where PrintEnv writes the bindings. Connect's out when nil.
	EnvOut io.Writer
}

// listenHost is the address every tunnel listens on. One address for all of them is
// what lets one host binding serve several addresses of the same resource.
func (p ConnectParams) listenHost() string {
	if p.Bind != "" {
		return p.Bind
	}
	return loopbackHost
}

// advertiseHost is the host the bindings point at: AdvertiseHost, else a specific Bind
// address, since loopback does not reach a listener bound elsewhere. A wildcard bind
// also accepts loopback connections, so it keeps 127.0.0.1.
func (p ConnectParams) advertiseHost() string {
	if p.AdvertiseHost != "" {
		return p.AdvertiseHost
	}
	if ip := net.ParseIP(p.Bind); ip != nil && !ip.IsUnspecified() {
		return p.Bind
	}
	return loopbackHost
}

// LocalTarget is a local host:port a cross-linked dependency should point at directly.
type LocalTarget struct {
	Host string
	Port int
}
