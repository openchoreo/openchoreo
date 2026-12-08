// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"io"
	"slices"
	"strings"
	"testing"
)

func TestSessionArgs(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		dash        int
		wantPaths   []string
		wantCommand []string
		wantErr     string
	}{
		{name: "paths only", args: []string{"a.yaml", "dir/"}, dash: -1, wantPaths: []string{"a.yaml", "dir/"}},
		{name: "no paths", args: nil, dash: -1, wantErr: "at least one workload path is required"},
		{
			name: "paths and command", args: []string{"a.yaml", "npm", "run", "dev"}, dash: 1,
			wantPaths: []string{"a.yaml"}, wantCommand: []string{"npm", "run", "dev"},
		},
		{name: "command without paths", args: []string{"npm"}, dash: 0, wantErr: "before --"},
		{name: "dash without command", args: []string{"a.yaml"}, dash: 1, wantErr: "no command after --"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paths, command, err := sessionArgs(tt.args, tt.dash)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("sessionArgs: %v", err)
			}
			if !slices.Equal(paths, tt.wantPaths) || !slices.Equal(command, tt.wantCommand) {
				t.Errorf("got paths=%q command=%q, want paths=%q command=%q", paths, command, tt.wantPaths, tt.wantCommand)
			}
		})
	}
}

func TestRemoteCmdRejectsCommandWithPrintOnlyModes(t *testing.T) {
	tests := []struct {
		args    []string
		wantErr string
	}{
		{args: []string{"a.yaml", "--print-env", "--", "npm", "run", "dev"}, wantErr: "--print-env cannot be combined"},
		{args: []string{"a.yaml", "--dry-run", "--", "npm", "run", "dev"}, wantErr: "--dry-run cannot be combined"},
		{args: []string{"--", "npm"}, wantErr: "at least one workload path is required before --"},
		{args: []string{"a.yaml", "--"}, wantErr: "no command after --"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			cmd := NewRemoteCmd()
			cmd.SetArgs(tt.args)
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidateOutputFlags(t *testing.T) {
	tests := []struct {
		name          string
		format        string
		printEnv      bool
		envFile       string
		advertiseHost string
		wantErr       string
	}{
		{name: "defaults"},
		{name: "json to stdout", format: "json", printEnv: true},
		{name: "dotenv to a file", format: "dotenv", envFile: ".env"},
		{name: "unknown format", format: "yaml", printEnv: true, wantErr: "--format must be json or dotenv"},
		{name: "format with nothing to format", format: "json", wantErr: "--format needs --print-env or --env-file"},
		{name: "hostname", advertiseHost: "host.docker.internal"},
		{name: "IPv4", advertiseHost: "172.17.0.1"},
		{name: "IPv6", advertiseHost: "fd00::1"},
		{name: "host and port", advertiseHost: "host.docker.internal:5432", wantErr: "not a hostname or IP address"},
		{name: "URL", advertiseHost: "http://host.docker.internal", wantErr: "not a hostname or IP address"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateOutputFlags(tt.format, tt.printEnv, tt.envFile, tt.advertiseHost)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestRemoteCmdRejectsHostnameBind(t *testing.T) {
	cmd := NewRemoteCmd()
	cmd.SetArgs([]string{"a.yaml", "--dry-run", "--bind", "localhost"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "not an IP address") {
		t.Fatalf("err = %v, want --bind localhost rejected", err)
	}
}

func TestRemoteCmdRejectsEnvFileWithDryRun(t *testing.T) {
	cmd := NewRemoteCmd()
	cmd.SetArgs([]string{"a.yaml", "--dry-run", "--env-file", ".env"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "env-file") {
		t.Fatalf("err = %v, want --dry-run and --env-file rejected together", err)
	}
}

func TestRemoteCmdRejectsStatusFileWithDryRun(t *testing.T) {
	cmd := NewRemoteCmd()
	cmd.SetArgs([]string{"a.yaml", "--dry-run", "--status-file", "status.json"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "status-file") {
		t.Fatalf("err = %v, want --dry-run and --status-file rejected together", err)
	}
}
