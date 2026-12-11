// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The machine-readable formats of --print-env and --env-file.
const (
	formatJSON   = "json"
	formatDotenv = "dotenv"
)

// An env file occ writes opens with envFileMarker (dotenv) or carries envFileGenerator
// (JSON), so occ only ever overwrites or removes its own files.
const (
	envFileMarker    = "# Written by occ remote. Removed when the session ends."
	envFileGenerator = "occ remote"
)

// bindingsVersion is bumped when a field of bindingsDoc changes meaning.
const bindingsVersion = 1

// bindingsDoc is the JSON form of a session's bindings.
type bindingsDoc struct {
	Generator   string `json:"generator,omitempty"`
	Version     int    `json:"version"`
	Environment string `json:"environment"`
	// Env is null for a redacted value.
	Env      map[string]*string `json:"env"`
	Redacted []string           `json:"redacted,omitempty"`
	Tunnels  []tunnelDoc        `json:"tunnels"`
	Files    []fileDoc          `json:"files,omitempty"`
}

// tunnelDoc is one local listener, with the env vars that point at it: the values a
// consumer re-points when the app reaches this machine under another name.
type tunnelDoc struct {
	Key  string   `json:"key"`
	Host string   `json:"host"`
	Port int      `json:"port"`
	Env  []string `json:"env"`
}

// fileDoc is one materialized file binding.
type fileDoc struct {
	Path      string `json:"path"`
	LocalPath string `json:"localPath"`
}

// renderBindings renders the session's bindings as format, withholding the values named
// in hidden. forFile marks the output as occ's own, for an --env-file.
func (s *session) renderBindings(p ConnectParams, format string, hidden map[string]bool, forFile bool) ([]byte, error) {
	if format == formatDotenv {
		var b bytes.Buffer
		if forFile {
			b.WriteString(envFileMarker + "\n")
		}
		writeDotenv(&b, s.overrides, hidden)
		return b.Bytes(), nil
	}
	doc := s.bindingsDoc(p, hidden)
	if forFile {
		doc.Generator = envFileGenerator
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func (s *session) bindingsDoc(p ConnectParams, hidden map[string]bool) bindingsDoc {
	host := p.advertiseHost()
	doc := bindingsDoc{
		Version:     bindingsVersion,
		Environment: p.Environment,
		Env:         make(map[string]*string, len(s.overrides)),
		Tunnels:     make([]tunnelDoc, 0, len(s.targets)),
	}
	for _, k := range sortedKeys(s.overrides) {
		if hidden[k] {
			doc.Env[k] = nil
			doc.Redacted = append(doc.Redacted, k)
			continue
		}
		v := s.overrides[k]
		doc.Env[k] = &v
	}
	targets := slices.SortedFunc(slices.Values(s.targets), func(a, b openTarget) int {
		return strings.Compare(a.key, b.key)
	})
	for _, t := range targets {
		doc.Tunnels = append(doc.Tunnels, tunnelDoc{
			Key: t.key, Host: host, Port: t.port, Env: linkedEnv(t, host, s.overrides),
		})
	}
	for _, mountPath := range slices.Sorted(maps.Keys(s.files.paths)) {
		doc.Files = append(doc.Files, fileDoc{Path: mountPath, LocalPath: s.files.paths[mountPath]})
	}
	return doc
}

// linkedEnv names the env vars that point at t: those still holding the value t
// rendered, and those a rewrite re-pointed at its host and port.
func linkedEnv(t openTarget, host string, env map[string]string) []string {
	port := strconv.Itoa(t.port)
	addr := net.JoinHostPort(host, port)
	names := []string{}
	for _, k := range sortedKeys(env) {
		v := env[k]
		if r, ok := t.rendered[k]; ok && r == v {
			names = append(names, k)
			continue
		}
		if strings.Contains(v, addr) || (strings.Contains(v, host) && containsPortToken(v, port)) {
			names = append(names, k)
		}
	}
	return names
}

// writeDotenv writes env in Docker Compose env_file syntax, one sorted KEY=value per
// line. A withheld value becomes a comment, so loading the file never sets it empty.
func writeDotenv(w io.Writer, env map[string]string, hidden map[string]bool) {
	for _, k := range sortedKeys(env) {
		if hidden[k] {
			fmt.Fprintf(w, "# %s is hidden; pass --show-secrets to print it\n", k)
			continue
		}
		fmt.Fprintf(w, "%s=%s\n", k, dotenvValue(env[k]))
	}
}

// dotenvBare matches a value that needs no quoting in Compose or a shell.
var dotenvBare = regexp.MustCompile(`^[A-Za-z0-9_./:@%+,=-]*$`)

// dotenvValue quotes v so it loads back unchanged. Single quotes keep it literal in
// Compose, shells, and most dotenv loaders. They cannot hold a single quote, or a
// trailing backslash that Compose reads as escaping the closing quote, so those values
// are double-quoted with Compose's escapes.
func dotenvValue(v string) string {
	if dotenvBare.MatchString(v) {
		return v
	}
	if !strings.Contains(v, "'") && !strings.HasSuffix(v, `\`) {
		return "'" + v + "'"
	}
	return `"` + dotenvEscaper.Replace(v) + `"`
}

var dotenvEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "$", `\$`)

// The options naming a file occ writes, for its error messages.
const (
	envFileFlag    = "--env-file"
	statusFileFlag = "--status-file"
)

// checkOwnedFile fails unless path is free or holds a file occ wrote, so a session can
// never overwrite, and then remove, a file the developer owns. flag is the option that
// named path.
func checkOwnedFile(flag, path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		// The file is written next to itself and renamed into place.
		if _, derr := os.Stat(filepath.Dir(path)); derr != nil {
			return fmt.Errorf("%s %s: %w", flag, path, derr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s %s: %w", flag, path, err)
	}
	if !writtenByOcc(data) {
		return fmt.Errorf("%s %s already exists and was not written by occ remote; "+
			"remove it or name another file", flag, path)
	}
	return nil
}

func writtenByOcc(data []byte) bool {
	if bytes.HasPrefix(data, []byte(envFileMarker+"\n")) {
		return true
	}
	var probe struct {
		Generator string `json:"generator"`
	}
	return json.Unmarshal(data, &probe) == nil && probe.Generator == envFileGenerator
}

// writeOwnedFile replaces path with data through a rename, so a reader polling for the
// file never sees it half-written. It returns the written file's identity for
// removeOwnedFile.
func writeOwnedFile(flag, path string, data []byte) (os.FileInfo, error) {
	if err := checkOwnedFile(flag, path); err != nil {
		return nil, err
	}
	// CreateTemp makes the file owner-only, which is what a file holding credentials
	// needs.
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return nil, fmt.Errorf("write %s: %w", flag, err)
	}
	_, werr := tmp.Write(data)
	var written os.FileInfo
	if werr == nil {
		written, werr = tmp.Stat()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		return nil, fmt.Errorf("write %s: %w", flag, werr)
	}
	return written, nil
}

// removeOwnedFile deletes path if it is still the file written and occ's marker remains,
// so a session never removes the file another session replaced it with.
func removeOwnedFile(path string, written os.FileInfo) {
	fi, err := os.Stat(path)
	if err != nil || !os.SameFile(fi, written) {
		return
	}
	if data, err := os.ReadFile(path); err == nil && writtenByOcc(data) {
		_ = os.Remove(path)
	}
}

// hostnameRE matches a DNS hostname such as host.docker.internal.
var hostnameRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)

func validateAdvertiseHost(host string) error {
	if net.ParseIP(host) != nil || hostnameRE.MatchString(host) {
		return nil
	}
	return fmt.Errorf("--advertise-host %q is not a hostname or IP address", host)
}
