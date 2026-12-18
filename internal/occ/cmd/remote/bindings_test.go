// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openchoreo/openchoreo/internal/remoteconnect"
)

const (
	bindingsTestAgent  = "dp-default-doclet-development"
	bindingsTestSecret = `pa55'w0rd $HOME`
)

// bindingsTestRemote serves one tunneled Postgres address, a connection URL that embeds
// it, and a fetched password.
func bindingsTestRemote(t *testing.T) *Remote {
	t.Helper()
	echo := startEchoServer(t)
	resp := &remoteconnect.ResolveResponse{
		Capability: "test-capability",
		Targets: []remoteconnect.ResolvedTarget{{
			Key:   remoteconnect.ResourceTargetKey("doclet-postgres", "client"),
			Proto: "tcp",
			Resource: &remoteconnect.ResourceRender{
				Ref: "doclet-postgres", Address: "client", HostEnv: "DB_HOST", PortEnv: "DB_PORT",
				RemoteAddr: "pg.ns.svc:5432",
			},
			AgentID: bindingsTestAgent,
		}},
		Resources: []remoteconnect.ResourceBindings{{
			Ref:          "doclet-postgres",
			StaticEnv:    map[string]string{"DB_NAME": "doclet", "DB_URL": "postgres://app@pg.ns.svc:5432/doclet"},
			FetchEnv:     map[string]string{"DB_PASSWORD": "sec/doclet-postgres/password"},
			FetchAgentID: bindingsTestAgent,
		}},
		Agents: map[string]remoteconnect.AgentEndpoint{
			bindingsTestAgent: {Endpoint: "router:8443", ServerName: bindingsTestAgent + ".remote-connect"},
		},
	}
	d := New(&fakeResolver{resp: resp})
	d.dialTunnel = func(context.Context, remoteconnect.AgentEndpoint, func() string) (tunnel, error) {
		return &fakeTunnel{addr: echo.Addr().String(), values: map[string][]byte{
			"sec/doclet-postgres/password": []byte(bindingsTestSecret),
		}}, nil
	}
	d.runShell = func(context.Context, []string) error {
		t.Error("runShell called")
		return nil
	}
	d.confirmSecrets = func(io.Writer, []string) bool {
		t.Error("prompted for secrets")
		return false
	}
	return d
}

func bindingsTestParams(t *testing.T) ConnectParams {
	return ConnectParams{
		WorkloadPaths: []string{writeWorkloadFile(t)},
		Namespace:     "default",
		Environment:   "development",
	}
}

// watchWriter collects progress output and hands each write to on, so a test can act
// at a point in the session.
type watchWriter struct {
	mu  sync.Mutex
	buf bytes.Buffer
	on  func(string)
}

func (w *watchWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf.Write(p)
	w.mu.Unlock()
	if w.on != nil {
		w.on(string(p))
	}
	return len(p), nil
}

func (w *watchWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func TestConnectWritesEnvFileForCommand(t *testing.T) {
	d := bindingsTestRemote(t)
	envFile := filepath.Join(t.TempDir(), ".env.containers")
	var fileData string
	var mode fs.FileMode
	var cmdEnv map[string]string
	var roundTripErr error
	d.runCommand = func(_ context.Context, _, env []string) error {
		info, err := os.Stat(envFile)
		if err != nil {
			return err
		}
		mode = info.Mode().Perm()
		data, err := os.ReadFile(envFile)
		if err != nil {
			return err
		}
		fileData = string(data)
		cmdEnv = envToMap(env)
		// The bindings name the advertised host; the listener stays on loopback.
		roundTripErr = tunnelRoundTrip(net.JoinHostPort(loopbackHost, cmdEnv["DB_PORT"]), "hello-env-file")
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := bindingsTestParams(t)
	p.Command = []string{"docker", "compose", "up"}
	p.EnvFile = envFile
	p.AdvertiseHost = "host.docker.internal"
	if err := d.Connect(ctx, p, io.Discard); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	port := cmdEnv["DB_PORT"]
	for _, want := range []string{
		envFileMarker + "\n",
		"DB_HOST=host.docker.internal\n",
		"DB_PORT=" + port + "\n",
		"DB_URL=postgres://app@host.docker.internal:" + port + "/doclet\n",
		`DB_PASSWORD="pa55'w0rd \$HOME"` + "\n",
	} {
		if !strings.Contains(fileData, want) {
			t.Errorf("env file is missing %q:\n%s", want, fileData)
		}
	}
	if !strings.HasPrefix(fileData, envFileMarker) {
		t.Errorf("env file does not open with the marker:\n%s", fileData)
	}
	if runtime.GOOS != "windows" && mode != secretFileMode {
		t.Errorf("env file mode = %o, want %o", mode, secretFileMode)
	}
	if cmdEnv["DB_HOST"] != "host.docker.internal" {
		t.Errorf("command env DB_HOST = %q, want the advertised host", cmdEnv["DB_HOST"])
	}
	if roundTripErr != nil {
		t.Errorf("round trip through the loopback listener failed: %v", roundTripErr)
	}
	if _, err := os.Stat(envFile); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("env file outlived the session: %v", err)
	}
}

func TestConnectEnvFileHoldsTunnelsOpen(t *testing.T) {
	d := bindingsTestRemote(t)
	d.runCommand = func(context.Context, []string, []string) error {
		t.Error("runCommand called without a command")
		return nil
	}
	envFile := filepath.Join(t.TempDir(), "bindings.json")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var fileData []byte
	var readErr error
	progress := &watchWriter{on: func(s string) {
		if strings.Contains(s, "Tunnels open") {
			fileData, readErr = os.ReadFile(envFile)
			cancel()
		}
	}}

	p := bindingsTestParams(t)
	p.EnvFile = envFile
	p.Format = formatJSON
	if err := d.Connect(ctx, p, progress); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if readErr != nil {
		t.Fatalf("env file not there while the tunnels were open: %v", readErr)
	}

	var doc bindingsDoc
	if err := json.Unmarshal(fileData, &doc); err != nil {
		t.Fatalf("env file is not JSON: %v\n%s", err, fileData)
	}
	if doc.Generator != envFileGenerator || doc.Version != bindingsVersion || doc.Environment != "development" {
		t.Errorf("header = %q v%d %q", doc.Generator, doc.Version, doc.Environment)
	}
	// An env file holds what the subshell would get, so nothing is redacted.
	if got := doc.Env["DB_PASSWORD"]; got == nil || *got != bindingsTestSecret || len(doc.Redacted) > 0 {
		t.Errorf("DB_PASSWORD = %v, redacted = %v; want the fetched value in full", got, doc.Redacted)
	}
	if len(doc.Tunnels) != 1 {
		t.Fatalf("tunnels = %+v, want one", doc.Tunnels)
	}
	tn := doc.Tunnels[0]
	if tn.Key != "res/doclet-postgres/client" || tn.Host != loopbackHost ||
		!slices.Equal(tn.Env, []string{"DB_HOST", "DB_PORT", "DB_URL"}) {
		t.Errorf("tunnel = %+v, want res/doclet-postgres/client on %s linked to DB_HOST, DB_PORT, DB_URL", tn, loopbackHost)
	}
	if _, err := os.Stat(envFile); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("env file outlived the session: %v", err)
	}
	if !strings.Contains(progress.String(), "Wrote the bindings to "+envFile) {
		t.Errorf("progress did not report the file:\n%s", progress.String())
	}
}

func TestConnectPrintEnvJSONOwnsStdout(t *testing.T) {
	for _, showSecrets := range []bool{false, true} {
		t.Run("show-secrets="+map[bool]string{false: "off", true: "on"}[showSecrets], func(t *testing.T) {
			d := bindingsTestRemote(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			progress := &watchWriter{on: func(s string) {
				if strings.Contains(s, "Tunnels open") {
					cancel()
				}
			}}
			var stdout bytes.Buffer
			p := bindingsTestParams(t)
			p.PrintEnv = true
			p.ShowSecrets = showSecrets
			p.Format = formatJSON
			p.EnvOut = &stdout
			if err := d.Connect(ctx, p, progress); err != nil {
				t.Fatalf("Connect: %v", err)
			}

			var doc bindingsDoc
			if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
				t.Fatalf("stdout is not one JSON document: %v\n%s", err, stdout.String())
			}
			if doc.Generator != "" {
				t.Errorf("printed bindings claim to be an env file: generator = %q", doc.Generator)
			}
			got := doc.Env["DB_PASSWORD"]
			if showSecrets {
				if got == nil || *got != bindingsTestSecret {
					t.Errorf("DB_PASSWORD = %v, want the value with --show-secrets", got)
				}
			} else {
				if got != nil || !slices.Equal(doc.Redacted, []string{"DB_PASSWORD"}) {
					t.Errorf("DB_PASSWORD = %v, redacted = %v; want it null and listed", got, doc.Redacted)
				}
				if strings.Contains(stdout.String(), "pa55") {
					t.Errorf("stdout carries the secret:\n%s", stdout.String())
				}
			}
			if !strings.Contains(progress.String(), "Tunnels open") || strings.Contains(stdout.String(), "Tunnels open") {
				t.Errorf("progress went to stdout:\nstdout:\n%s\nprogress:\n%s", stdout.String(), progress.String())
			}
		})
	}
}

func TestConnectRefusesForeignEnvFile(t *testing.T) {
	envFile := filepath.Join(t.TempDir(), ".env")
	const mine = "API_KEY=mine\n"
	if err := os.WriteFile(envFile, []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}
	p := bindingsTestParams(t)
	p.EnvFile = envFile
	err := New(erroringResolver{t}).Connect(context.Background(), p, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "not written by occ remote") {
		t.Fatalf("err = %v, want a refusal to overwrite", err)
	}
	if data, _ := os.ReadFile(envFile); string(data) != mine {
		t.Errorf("foreign file changed to %q", data)
	}
}

func TestDotenvValue(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"127.0.0.1", "127.0.0.1"},
		{"postgres://app@127.0.0.1:5432/doclet", "postgres://app@127.0.0.1:5432/doclet"},
		{"postgres://h:5432/db?sslmode=disable&x=1", "'postgres://h:5432/db?sslmode=disable&x=1'"},
		{"two words", "'two words'"},
		{"$HOME", "'$HOME'"},
		{"line1\nline2", "'line1\nline2'"},
		{`C:\path`, `'C:\path'`},
		{"it's", `"it's"`},
		{`ends\`, `"ends\\"`},
		{"it's \"$x\"\n", `"it's \"\$x\"\n"`},
	}
	for _, tt := range tests {
		if got := dotenvValue(tt.in); got != tt.want {
			t.Errorf("dotenvValue(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func TestWriteDotenvCommentsOutWithheldValues(t *testing.T) {
	var b bytes.Buffer
	writeDotenv(&b, map[string]string{"DB_USER": "app", "DB_PASSWORD": "x"}, map[string]bool{"DB_PASSWORD": true})
	want := "# DB_PASSWORD is hidden; pass --show-secrets to print it\nDB_USER=app\n"
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestLinkedEnv(t *testing.T) {
	const host = "host.docker.internal"
	target := openTarget{
		key: "res/pg/client", port: 40001,
		rendered: map[string]string{"DB_HOST": host, "DB_PORT": "40001", "PG_HOST": host},
	}
	env := map[string]string{
		"DB_HOST":    host,
		"DB_PORT":    "40001",
		"DB_URL":     "postgres://app@" + host + ":40001/doclet",
		"DSN":        "host=" + host + " port=40001",
		"PG_HOST":    "cache.local", // rendered, then overwritten by another workload
		"CACHE_PORT": "40002",
		"DB_NAME":    "doclet",
	}
	want := []string{"DB_HOST", "DB_PORT", "DB_URL", "DSN"}
	if got := linkedEnv(target, host, env); !slices.Equal(got, want) {
		t.Errorf("linkedEnv = %v, want %v", got, want)
	}
}

func TestEnvFileOwnership(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")

	if err := checkOwnedFile(envFileFlag, filepath.Join(dir, "missing", ".env")); err == nil {
		t.Error("checkOwnedFile accepted a path in a missing directory")
	}
	first := []byte(envFileMarker + "\nA=1\n")
	firstID, err := writeOwnedFile(envFileFlag, path, first)
	if err != nil {
		t.Fatalf("write a new file: %v", err)
	}
	// A second session on the same path replaces the file.
	secondID, err := writeOwnedFile(envFileFlag, path, []byte(envFileMarker+"\nA=2\n"))
	if err != nil {
		t.Fatalf("rewrite occ's own file: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("directory holds %d entries, want only the env file (no temp files left)", len(entries))
	}
	removeOwnedFile(path, firstID)
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the first session removed the file the second session wrote: %v", err)
	}
	removeOwnedFile(path, secondID)
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("occ's own file was not removed: %v", err)
	}

	const foreign = "A=mine\n"
	if err := os.WriteFile(path, []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeOwnedFile(envFileFlag, path, first); err == nil {
		t.Error("overwrote a file occ did not write")
	}
	removeOwnedFile(path, secondID)
	if data, _ := os.ReadFile(path); string(data) != foreign {
		t.Errorf("foreign file changed to %q", data)
	}

	for data, want := range map[string]bool{
		`{"generator": "occ remote", "version": 1}`: true,
		`{"generator": "something else"}`:           false,
		"A=1\n" + envFileMarker + "\n":              false,
	} {
		if got := writtenByOcc([]byte(data)); got != want {
			t.Errorf("writtenByOcc(%q) = %v, want %v", data, got, want)
		}
	}
}
