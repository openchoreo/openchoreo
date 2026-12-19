// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package workflowtemplates

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/runtime"
	sigsyaml "sigs.k8s.io/yaml"

	"github.com/openriti-platform/openriti/api/v1alpha1"
	workflowpipeline "github.com/openriti-platform/openriti/internal/pipeline/workflow"
	workflowvalidation "github.com/openriti-platform/openriti/internal/webhook/workflow"
)

// Render the shipped builders with attempted developer overrides, then follow the
// Argo argument/input/env handoff. Neither unknown parameters nor build-env values
// may replace the privileged authentication destination.
func TestCIWorkflows_PlatformOAuthConfiguration(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(ciWorkflowsDir, "*.yaml"))
	require.NoError(t, err)
	require.Len(t, paths, 4)
	paths = append(paths, "../../samples/workflows/custom-steps/linter/dockerfile-builder-linter.yaml")
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			var cluster v1alpha1.ClusterWorkflow
			require.NoError(t, sigsyaml.Unmarshal(data, &cluster))
			require.Empty(t, workflowvalidation.ValidateWorkflowSpec(cluster.Spec.RunTemplate,
				cluster.Spec.Resources, cluster.Spec.ExternalRefs, cluster.Spec.Parameters))
			var contract clusterWorkflow
			require.NoError(t, yaml.Unmarshal(data, &contract))
			requireNoOAuthSchema(t, contract.Spec.Parameters.OpenAPIV3Schema)
			requireParameterValue(t, contract.Spec.RunTemplate.Spec.Arguments, "oauth-token-url",
				"https://host.k3d.internal:8080/oauth2/token", "preserve the standard sample endpoint")
			requireParameterValue(t, contract.Spec.RunTemplate.Spec.Arguments, "oauth-host-header", "",
				"standard installations must use the token URL's Host")

			for _, config := range []struct {
				name string
				url  string
				host string
			}{
				{"standard", "https://host.k3d.internal:8080/oauth2/token", ""},
				{"k3d", "http://host.k3d.internal:8080/oauth2/token", "thunder.openriti.localhost"},
				{"external-idp", "https://idp.example.test/realms/openriti/protocol/openid-connect/token", ""},
			} {
				t.Run(config.name, func(t *testing.T) {
					wf := &v1alpha1.Workflow{Spec: v1alpha1.WorkflowSpec{
						Parameters: cluster.Spec.Parameters, RunTemplate: cluster.Spec.RunTemplate.DeepCopy(),
						Resources: cluster.Spec.Resources, ExternalRefs: cluster.Spec.ExternalRefs,
					}}
					// These edits represent a platform engineer changing the ClusterWorkflow.
					var runTemplate map[string]any
					require.NoError(t, json.Unmarshal(wf.Spec.RunTemplate.Raw, &runTemplate))
					args := runTemplate["spec"].(map[string]any)["arguments"].(map[string]any)["parameters"].([]any)
					for _, arg := range args {
						p := arg.(map[string]any)
						switch p["name"] {
						case "oauth-token-url":
							p["value"] = config.url
						case "oauth-host-header":
							p["value"] = config.host
						}
					}
					wf.Spec.RunTemplate.Raw, err = json.Marshal(runTemplate)
					require.NoError(t, err)
					developerParams := &runtime.RawExtension{Raw: []byte(`{
						"repository":{"url":"https://example.test/repo.git"},
						"oauth-token-url":"https://unauthorized.example.test/token",
						"oauth-host-header":"unauthorized.example.test",
						"buildEnv":[{"name":"OAUTH_URL","value":"https://unauthorized.example.test/token"}]
					}`)}
					output, err := workflowpipeline.NewPipeline().Render(t.Context(), &workflowpipeline.RenderInput{
						Workflow: wf,
						WorkflowRun: &v1alpha1.WorkflowRun{Spec: v1alpha1.WorkflowRunSpec{
							Workflow: v1alpha1.WorkflowRunConfig{Parameters: developerParams},
						}},
						Context: workflowpipeline.WorkflowContext{
							NamespaceName: "default", WorkflowRunName: "test-run",
							Labels: map[string]string{"openriti.dev/project": "default", "openriti.dev/component": "test"},
						},
					})
					require.NoError(t, err)
					var workflowArgs arguments
					for _, arg := range output.Resource["spec"].(map[string]any)["arguments"].(map[string]any)["parameters"].([]any) {
						p := arg.(map[string]any)
						name := p["name"].(string)
						if name == "oauth-token-url" || name == "oauth-host-header" {
							workflowArgs.Parameters = append(workflowArgs.Parameters, parameter{Name: name, Value: p["value"].(string)})
						}
					}
					requireParameterValue(t, workflowArgs, "oauth-token-url", config.url, "developers cannot replace the token URL")
					requireParameterValue(t, workflowArgs, "oauth-host-header", config.host, "developers cannot replace the Host header")
					step := requireStep(t, requireBuildWorkflowSteps(t, contract), "generate-workload-cr")
					for _, templateFile := range []string{"generate-workload.yaml", "generate-workload-k3d.yaml"} {
						for _, pair := range []struct{ parameter, env string }{
							{"oauth-token-url", "OAUTH_URL"}, {"oauth-host-header", "OAUTH_HOST"},
						} {
							requireParameterValue(t, step.Arguments, pair.parameter, "{{workflow.parameters."+pair.parameter+"}}",
								"the generate-workload step must forward platform OAuth arguments")
							env := envForTemplate(t, templateFile, "generate-workload-cr")
							requireEnvContains(t, env, pair.env, "{{inputs.parameters."+pair.parameter+"}}",
								"the token request must receive the step input through its container environment")
						}
					}
				})
			}
		})
	}
}

func requireNoOAuthSchema(t *testing.T, node schemaNode) {
	t.Helper()
	for name, prop := range node.Properties {
		require.NotContains(t, strings.ToLower(name), "oauth", "OAuth destinations must not be developer parameters")
		requireNoOAuthSchema(t, prop)
	}
}

type jsonPatchOp struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value"`
}

// applyJSONPatch evaluates an RFC 6902 patch containing test, replace, and add
// operations against a deep copy of doc so failed test assertions never mutate it.
func applyJSONPatch(doc any, patchJSON []byte) (any, error) {
	var ops []jsonPatchOp
	if err := json.Unmarshal(patchJSON, &ops); err != nil {
		return nil, fmt.Errorf("invalid JSON patch: %w", err)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	for i, op := range ops {
		parts, err := parseJSONPointer(op.Path)
		if err != nil {
			return nil, fmt.Errorf("op %d invalid path %q: %w", i, op.Path, err)
		}
		parent, leaf, err := resolveJSONPointerParent(root, parts)
		if err != nil {
			return nil, fmt.Errorf("op %d path %q: %w", i, op.Path, err)
		}
		switch op.Op {
		case "test":
			current, exists, err := getJSONChild(parent, leaf)
			if err != nil || !exists {
				return nil, fmt.Errorf("op %d test path %q missing", i, op.Path)
			}
			if !reflect.DeepEqual(current, op.Value) {
				return nil, fmt.Errorf("op %d test mismatch at %q: got %#v want %#v", i, op.Path, current, op.Value)
			}
		case "replace":
			_, exists, err := getJSONChild(parent, leaf)
			if err != nil || !exists {
				return nil, fmt.Errorf("op %d replace target %q does not exist", i, op.Path)
			}
			if err := setJSONChild(parent, leaf, op.Value); err != nil {
				return nil, fmt.Errorf("op %d replace %q: %w", i, op.Path, err)
			}
		case "add":
			if err := setJSONChild(parent, leaf, op.Value); err != nil {
				return nil, fmt.Errorf("op %d add %q: %w", i, op.Path, err)
			}
		default:
			return nil, fmt.Errorf("op %d unsupported op %q", i, op.Op)
		}
	}
	return root, nil
}

func parseJSONPointer(path string) ([]string, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("pointer must start with /")
	}
	segments := strings.Split(path[1:], "/")
	for i, seg := range segments {
		seg = strings.ReplaceAll(seg, "~1", "/")
		segments[i] = strings.ReplaceAll(seg, "~0", "~")
	}
	return segments, nil
}

func resolveJSONPointerParent(root any, parts []string) (any, string, error) {
	if len(parts) == 0 {
		return nil, "", fmt.Errorf("empty pointer")
	}
	cur := root
	for _, seg := range parts[:len(parts)-1] {
		next, exists, err := getJSONChild(cur, seg)
		if err != nil || !exists {
			return nil, "", fmt.Errorf("missing segment %q", seg)
		}
		cur = next
	}
	return cur, parts[len(parts)-1], nil
}

func getJSONChild(container any, key string) (any, bool, error) {
	switch c := container.(type) {
	case map[string]any:
		v, ok := c[key]
		return v, ok, nil
	case []any:
		idx, err := strconv.Atoi(key)
		if err != nil || idx < 0 || idx >= len(c) {
			return nil, false, fmt.Errorf("array index %q out of range", key)
		}
		return c[idx], true, nil
	default:
		return nil, false, fmt.Errorf("cannot traverse %T", container)
	}
}

func setJSONChild(container any, key string, val any) error {
	switch c := container.(type) {
	case map[string]any:
		c[key] = val
		return nil
	case []any:
		idx, err := strconv.Atoi(key)
		if err != nil || idx < 0 || idx >= len(c) {
			return fmt.Errorf("array index %q out of range", key)
		}
		c[idx] = val
		return nil
	default:
		return fmt.Errorf("cannot write to %T", container)
	}
}

// withServerMetadata clones a clean manifest JSON object and injects realistic
// Kubernetes server-managed metadata and a clean last-applied-configuration annotation.
func withServerMetadata(t *testing.T, manifestJSON []byte, mutate func(map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal(manifestJSON, &doc))
	meta := doc["metadata"].(map[string]any)
	annotations, _ := meta["annotations"].(map[string]any)
	if annotations == nil {
		annotations = map[string]any{}
	}
	annotations["kubectl.kubernetes.io/last-applied-configuration"] = string(manifestJSON)
	meta["annotations"] = annotations
	meta["resourceVersion"] = "12345"
	meta["uid"] = "11111111-2222-3333-4444-555555555555"
	meta["creationTimestamp"] = "2026-12-12T00:00:00Z"
	meta["generation"] = float64(2)
	meta["managedFields"] = []any{map[string]any{"manager": "kubectl-client-side-apply"}}
	doc["status"] = map[string]any{"observedGeneration": float64(2)}
	if mutate != nil {
		mutate(doc)
	}
	out, err := json.Marshal(doc)
	require.NoError(t, err)
	return out
}

func reverseArguments(doc map[string]any) {
	args := doc["spec"].(map[string]any)["runTemplate"].(map[string]any)["spec"].(map[string]any)["arguments"].(map[string]any)
	params := slices.Clone(args["parameters"].([]any))
	slices.Reverse(params)
	args["parameters"] = params
}

// verifyOAuthPatchResult verifies that patchJSON safely updates only the OAuth values,
// includes RFC 6902 test assertions, preserves every unrelated field and annotation,
// and fails closed if parameter indices become stale due to concurrent edits.
func verifyOAuthPatchResult(t *testing.T, liveDocJSON, patchJSON []byte, expectedURL, expectedHost, initialURL, initialHost string, missingValue bool) []byte {
	t.Helper()
	var ops []jsonPatchOp
	require.NoError(t, json.Unmarshal(patchJSON, &ops))
	require.Len(t, ops, 4, "patch must pair each write with a name test operation")
	require.Equal(t, "test", ops[0].Op)
	require.True(t, strings.HasSuffix(ops[0].Path, "/name"))
	require.Equal(t, "oauth-token-url", ops[0].Value)
	require.Equal(t, "replace", ops[1].Op)
	require.Equal(t, strings.TrimSuffix(ops[0].Path, "/name")+"/value", ops[1].Path)
	require.Equal(t, expectedURL, ops[1].Value)
	require.Equal(t, "test", ops[2].Op)
	require.True(t, strings.HasSuffix(ops[2].Path, "/name"))
	require.Equal(t, "oauth-host-header", ops[2].Value)
	if missingValue {
		require.Equal(t, "add", ops[3].Op)
	} else {
		require.Equal(t, "replace", ops[3].Op)
	}
	require.Equal(t, strings.TrimSuffix(ops[2].Path, "/name")+"/value", ops[3].Path)
	require.Equal(t, expectedHost, ops[3].Value)

	var liveDoc map[string]any
	require.NoError(t, json.Unmarshal(liveDocJSON, &liveDoc))
	patchedAny, err := applyJSONPatch(liveDoc, patchJSON)
	require.NoError(t, err, "JSON Patch must apply cleanly to the live object")
	patched := patchedAny.(map[string]any)
	patchedJSON, err := json.Marshal(patched)
	require.NoError(t, err)

	// Verify OAuth values, then restore them in a copy for a full structural check
	// covering unrelated parameters, secret/registry config, metadata, and annotations.
	var checkDoc map[string]any
	require.NoError(t, json.Unmarshal(patchedJSON, &checkDoc))
	args := checkDoc["spec"].(map[string]any)["runTemplate"].(map[string]any)["spec"].(map[string]any)["arguments"].(map[string]any)["parameters"].([]any)
	for _, arg := range args {
		p := arg.(map[string]any)
		switch p["name"] {
		case "oauth-token-url":
			require.Equal(t, expectedURL, p["value"])
			p["value"] = initialURL
		case "oauth-host-header":
			require.Equal(t, expectedHost, p["value"])
			if missingValue {
				delete(p, "value")
			} else {
				p["value"] = initialHost
			}
		}
	}
	restored, err := json.Marshal(checkDoc)
	require.NoError(t, err)
	require.JSONEq(t, string(liveDocJSON), string(restored), "unrelated fields, metadata, and last-applied-configuration must stay intact")

	// Prove last-applied-configuration was never contaminated with resourceVersion.
	lastApplied := patched["metadata"].(map[string]any)["annotations"].(map[string]any)["kubectl.kubernetes.io/last-applied-configuration"].(string)
	var lastAppliedObj map[string]any
	require.NoError(t, json.Unmarshal([]byte(lastApplied), &lastAppliedObj))
	_, hasRV := lastAppliedObj["metadata"].(map[string]any)["resourceVersion"]
	require.False(t, hasRV, "last-applied-configuration must not contain server-managed resourceVersion")

	// Prove stale-index safety: reversing arguments concurrently causes test ops to reject.
	var staleDoc map[string]any
	require.NoError(t, json.Unmarshal(liveDocJSON, &staleDoc))
	reverseArguments(staleDoc)
	_, err = applyJSONPatch(staleDoc, patchJSON)
	require.Error(t, err, "concurrently reordered arguments must be rejected by RFC 6902 test ops")

	return patchedJSON
}

func runInstallerPatchCases(t *testing.T, legacyCompatible bool, scriptLoader func(t *testing.T, mode string) (string, string, func(root string))) {
	t.Helper()
	modes := []string{
		"success",
		"reordered-arguments",
		"missing-value-field",
		"repeated-patch",
		"get-failure",
		"patch-failure",
		"missing-argument",
		"duplicate-argument",
		"invalid-parameters-type",
		"non-object-parameter",
		"empty-json",
	}
	if legacyCompatible {
		modes = append(modes, "legacy-release")
	}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			if _, err := exec.LookPath("jq"); err != nil {
				t.Skip("jq is required by the installer")
			}
			wrapper, extraSetup, verifyExtra := scriptLoader(t, mode)
			_ = extraSetup
			res := runScript(t, wrapper, map[string]string{
				"sleep": "#!/bin/sh\nexit 0\n",
				"kubectl": `#!/bin/sh
case "$1" in
  get)
    if [ "$2" = "crd" ]; then exit 0; fi
    if [ "$FAIL_MODE" = "get-failure" ]; then exit 1; fi
    if [ "$FAIL_MODE" = "empty-json" ]; then exit 0; fi
    if [ -f "$FIXTURES/$3.live.json" ]; then cat "$FIXTURES/$3.live.json"; else cat "$FIXTURES/$3.json"; fi
    ;;
  patch)
    if [ "$FAIL_MODE" = "patch-failure" ]; then exit 1; fi
    if [ "$2" != "clusterworkflow" ] || [ "$4" != "--type=json" ] || [ "$5" != "-p" ]; then exit 2; fi
    printf '%s\t%s\n' "$3" "$6" >> "$FIXTURES/patches.tsv"
    if [ "$FAIL_MODE" = "repeated-patch" ]; then
      source="$FIXTURES/$3.json"
      [ ! -f "$FIXTURES/$3.live.json" ] || source="$FIXTURES/$3.live.json"
      jq --argjson patch "$6" 'reduce ($patch[] | select(.op != "test")) as $op (. ; setpath(($op.path | split("/")[1:] | map(tonumber? // .)); $op.value))' "$source" > "$FIXTURES/$3.next.json" || exit 1
      mv "$FIXTURES/$3.next.json" "$FIXTURES/$3.live.json"
    fi
    ;;
  apply)
    if [ "$FAIL_MODE" = "bundle-apply-failure" ]; then exit 1; fi
    if [ "$3" = "-" ]; then echo "unexpected full-object kubectl apply -f -" >&2; exit 99; fi
    ;;
  label) ;;
  *) exit 1 ;;
esac
`,
			}, func(root string) {
				require.NoError(t, os.MkdirAll(filepath.Join(root, "quick-start"), 0o755))
				require.NoError(t, os.MkdirAll(filepath.Join(root, "samples", "getting-started"), 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(root, "samples", "getting-started", "all.yaml"), []byte("fixture"), 0o600))
				for _, tc := range ciWorkflowContracts {
					data, err := os.ReadFile(filepath.Join(ciWorkflowsDir, tc.file))
					require.NoError(t, err)
					cleanJSON, err := sigsyaml.YAMLToJSON(data)
					require.NoError(t, err)
					liveJSON := withServerMetadata(t, cleanJSON, func(doc map[string]any) {
						args := doc["spec"].(map[string]any)["runTemplate"].(map[string]any)["spec"].(map[string]any)["arguments"].(map[string]any)
						params := args["parameters"].([]any)
						switch mode {
						case "reordered-arguments":
							reverseArguments(doc)
						case "missing-value-field":
							for _, item := range params {
								p := item.(map[string]any)
								if p["name"] == "oauth-host-header" {
									delete(p, "value")
								}
							}
						case "missing-argument", "legacy-release":
							filtered := params[:0]
							for _, item := range params {
								if item.(map[string]any)["name"] != "oauth-host-header" && (mode != "legacy-release" || item.(map[string]any)["name"] != "oauth-token-url") {
									filtered = append(filtered, item)
								}
							}
							args["parameters"] = filtered
						case "duplicate-argument":
							args["parameters"] = append(params, map[string]any{"name": "oauth-token-url", "value": "https://dup.example.test/token"})
						case "invalid-parameters-type":
							args["parameters"] = map[string]any{"oauth-token-url": "bad"}
						case "non-object-parameter":
							args["parameters"] = append(params, "not-an-object")
						}
					})
					require.NoError(t, os.WriteFile(filepath.Join(root, tc.metadataName+".json"), liveJSON, 0o600))
				}
			}, func(root string) []string {
				return []string{"KUBECTL=kubectl", "export FIXTURES='" + strings.ReplaceAll(root, "'", "'\"'\"'") + "'\nexport FAIL_MODE=" + mode + "\nKUBECTL=kubectl"}
			})

			switch mode {
			case "legacy-release":
				requireScriptSuccess(t, res, "older release workflows must remain installable")
				require.Equal(t, 4, strings.Count(res.output, "Skipping OAuth overlay"))
				_, err := os.Stat(filepath.Join(res.root, "patches.tsv"))
				require.ErrorIs(t, err, os.ErrNotExist, "legacy workflows must not be patched")
				return
			case "get-failure", "patch-failure", "missing-argument", "duplicate-argument", "invalid-parameters-type", "non-object-parameter", "empty-json":
				require.NotEqual(t, 0, res.exitCode, "installer must fail closed on invalid state or patch error")
				if mode != "patch-failure" {
					_, err := os.Stat(filepath.Join(res.root, "patches.tsv"))
					require.ErrorIs(t, err, os.ErrNotExist, "invalid JSON/argument state must fail before calling kubectl patch")
				}
				return
			}

			requireScriptSuccess(t, res, "installer must patch every builder safely")
			patchBytes, err := os.ReadFile(filepath.Join(res.root, "patches.tsv"))
			require.NoError(t, err)
			lines := strings.Split(strings.TrimSpace(string(patchBytes)), "\n")
			expectedRuns := 1
			if mode == "repeated-patch" {
				expectedRuns = 2
			}
			require.Len(t, lines, len(ciWorkflowContracts)*expectedRuns)
			for i, line := range lines {
				parts := strings.SplitN(line, "\t", 2)
				require.Len(t, parts, 2)
				name, patchJSON := parts[0], parts[1]
				liveJSON, err := os.ReadFile(filepath.Join(res.root, name+".json"))
				require.NoError(t, err)
				// On repeated-patch, simulate re-patching an already-configured live object
				// on the second pass (after the first pass updated it to local k3d routing).
				initialURL, initialHost := "https://host.k3d.internal:8080/oauth2/token", ""
				if mode == "repeated-patch" && i >= len(ciWorkflowContracts) {
					initialURL, initialHost = "http://host.k3d.internal:8080/oauth2/token", "thunder.openriti.localhost"
				}
				patched := verifyOAuthPatchResult(t, liveJSON, []byte(patchJSON),
					"http://host.k3d.internal:8080/oauth2/token", "thunder.openriti.localhost",
					initialURL, initialHost,
					mode == "missing-value-field" && i < len(ciWorkflowContracts))
				if mode == "repeated-patch" && i < len(ciWorkflowContracts) {
					require.NoError(t, os.WriteFile(filepath.Join(res.root, name+".json"), patched, 0o600))
				}
			}
			if verifyExtra != nil {
				verifyExtra(res.root)
			}
		})
	}
}

func TestK3dInstaller_PlatformOAuthConfiguration(t *testing.T) {
	runInstallerPatchCases(t, true, func(t *testing.T, mode string) (string, string, func(string)) {
		data, err := os.ReadFile("../../install/k3d/k3d-install.sh")
		require.NoError(t, err)
		_, body, ok := strings.Cut(string(data), "install_default_resources() {\n")
		require.True(t, ok)
		body, _, ok = strings.Cut(body, "\n}")
		require.True(t, ok)
		invoke := "install_default_resources\n"
		if mode == "repeated-patch" {
			invoke = "install_default_resources\ninstall_default_resources\n"
		}
		return "exec bash <<'BASH'\nset -euo pipefail\nasset() { printf '%s' \"$1\"; }\nstep() { :; }\nKUBECTL=kubectl\ninstall_default_resources() {\n" + body + "\n}\n" + invoke + "BASH\n", "", nil
	})
}

func TestQuickStartInstaller_PlatformOAuthConfiguration(t *testing.T) {
	runInstallerPatchCases(t, false, func(t *testing.T, mode string) (string, string, func(string)) {
		data, err := os.ReadFile("../../install/quick-start/.helpers.sh")
		require.NoError(t, err)
		_, body, ok := strings.Cut(string(data), "install_default_resources() {\n")
		require.True(t, ok)
		body, _, ok = strings.Cut(body, "\n}")
		require.True(t, ok)
		invoke := "install_default_resources\n"
		if mode == "repeated-patch" {
			invoke = "install_default_resources\ninstall_default_resources\n"
		}
		wrapper := "exec bash <<'BASH'\n" + `asset() { printf '%s' "$1"; }
step() { :; }
log_info() { :; }
log_success() { :; }
log_error() { :; }
log_warning() { :; }
KUBECTL=kubectl
SCRIPT_DIR="$FIXTURES/quick-start"
install_default_resources() {
` + body + "\n}\n" + invoke + "BASH\n"
		return wrapper, "", nil
	})

	t.Run("bundle-apply-failure", func(t *testing.T) {
		data, err := os.ReadFile("../../install/quick-start/.helpers.sh")
		require.NoError(t, err)
		_, body, ok := strings.Cut(string(data), "install_default_resources() {\n")
		require.True(t, ok)
		body, _, ok = strings.Cut(body, "\n}")
		require.True(t, ok)
		res := runScript(t, "exec bash <<'BASH'\n"+`log_info() { echo "$*"; }
log_success() { echo "$*"; }
log_error() { echo "$*"; }
log_warning() { echo "$*"; }
KUBECTL=kubectl
SCRIPT_DIR="$FIXTURES/quick-start"
install_default_resources() {
`+body+"\n}\ninstall_default_resources\nBASH\n", map[string]string{
			"sleep": "#!/bin/sh\nexit 0\n",
			"kubectl": `#!/bin/sh
echo "kubectl $*" >> "$CALLS"
case "$1" in
  get) if [ "$2" = "crd" ]; then exit 0; fi; exit 1 ;;
  apply) exit 1 ;;
  *) exit 1 ;;
esac
`,
		}, func(root string) {
			require.NoError(t, os.MkdirAll(filepath.Join(root, "quick-start"), 0o755))
			require.NoError(t, os.MkdirAll(filepath.Join(root, "samples", "getting-started"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(root, "samples", "getting-started", "all.yaml"), []byte("fixture"), 0o600))
		}, func(root string) []string {
			return []string{"KUBECTL=kubectl", "export FIXTURES='" + strings.ReplaceAll(root, "'", "'\"'\"'") + "'\nKUBECTL=kubectl"}
		})
		requireScriptExitCode(t, res, 1, "bundle apply failures must return non-zero")
		requireCallContains(t, res, "kubectl apply", "all.yaml", "must have attempted bundle apply")
	})
}

func TestOAuthConfiguration_ServerMetadataContaminationPrevention(t *testing.T) {
	jq, err := exec.LookPath("jq")
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(ciWorkflowsDir, "dockerfile-builder.yaml"))
	require.NoError(t, err)
	cleanJSON, err := sigsyaml.YAMLToJSON(data)
	require.NoError(t, err)
	liveJSON := withServerMetadata(t, cleanJSON, nil)

	// Demonstrate the original bug: piping a retrieved live ClusterWorkflow object
	// directly through jq and storing it as last-applied-configuration embeds
	// server-managed resourceVersion, uid, creationTimestamp, and status.
	legacyCmd := exec.Command(jq, `(.spec.runTemplate.spec.arguments.parameters[] | select(.name == "oauth-token-url").value) = "http://host.k3d.internal:8080/oauth2/token"`)
	legacyCmd.Stdin = strings.NewReader(string(liveJSON))
	legacyOut, err := legacyCmd.Output()
	require.NoError(t, err)
	var contaminated map[string]any
	require.NoError(t, json.Unmarshal(legacyOut, &contaminated))
	_, hasRV := contaminated["metadata"].(map[string]any)["resourceVersion"]
	require.True(t, hasRV, "legacy full-object reapplication carries server-managed resourceVersion into client-side apply")

	// Contrast with the corrected JSON Patch: extract the jq filter from k3d-install.sh
	// and verify it modifies only the two OAuth value fields while leaving metadata
	// and kubectl.kubernetes.io/last-applied-configuration free of resourceVersion.
	installerText, err := os.ReadFile("../../install/k3d/k3d-install.sh")
	require.NoError(t, err)
	matches := regexp.MustCompile(`(?s)jq -ces[^\n]*\n(?:[^\n]*\n)*?.*?'(.*?)'\)\s*\n`).FindAllSubmatch(installerText, -1)
	require.Len(t, matches, 1)
	patchCmd := exec.Command(jq, "-ces", "--arg", "url", "http://host.k3d.internal:8080/oauth2/token", "--arg", "host", "thunder.openriti.localhost", string(matches[0][1]))
	patchCmd.Stdin = strings.NewReader(string(liveJSON))
	patchOut, err := patchCmd.Output()
	require.NoError(t, err)
	verifyOAuthPatchResult(t, liveJSON, patchOut,
		"http://host.k3d.internal:8080/oauth2/token", "thunder.openriti.localhost",
		"https://host.k3d.internal:8080/oauth2/token", "", false)
}

func TestDocumentedOAuthPatchCommands(t *testing.T) {
	jq, err := exec.LookPath("jq")
	require.NoError(t, err)
	cases := []struct {
		doc      string
		targets  []string
		configs  []struct{ name, url, host string }
		mustText []string
	}{
		{
			doc:     "../../install/k3d/single-cluster/README.md",
			targets: []string{"dockerfile-builder.yaml", "ballerina-buildpack-builder.yaml", "gcp-buildpacks-builder.yaml", "paketo-buildpacks-builder.yaml"},
			configs: []struct{ name, url, host string }{{"k3d", "http://host.k3d.internal:8080/oauth2/token", "thunder.openriti.localhost"}},
		},
		{
			doc:      "../../install/k3d/multi-cluster/README.md",
			targets:  []string{"dockerfile-builder.yaml", "ballerina-buildpack-builder.yaml", "gcp-buildpacks-builder.yaml", "paketo-buildpacks-builder.yaml"},
			configs:  []struct{ name, url, host string }{{"k3d", "http://host.k3d.internal:8080/oauth2/token", "thunder.openriti.localhost"}},
			mustText: []string{"kubectl --context k3d-openriti-cp get clusterworkflow", "kubectl --context k3d-openriti-cp patch clusterworkflow"},
		},
		{
			doc:      "../../install/k3d/build-cache/README.md",
			targets:  []string{"dockerfile-builder.yaml", "ballerina-buildpack-builder.yaml", "gcp-buildpacks-builder.yaml", "paketo-buildpacks-builder.yaml"},
			configs:  []struct{ name, url, host string }{{"k3d", "http://host.k3d.internal:8080/oauth2/token", "thunder.openriti.localhost"}},
			mustText: []string{"kubectl patch clusterworkflow"},
		},
		{
			doc:     "../../samples/workflows/custom-steps/linter/README.md",
			targets: []string{"../../samples/workflows/custom-steps/linter/dockerfile-builder-linter.yaml"},
			configs: []struct{ name, url, host string }{
				{"k3d", "http://host.k3d.internal:8080/oauth2/token", "thunder.openriti.localhost"},
				{"standard-thunder", "https://thunder.cp.example.test/oauth2/token", ""},
				{"external-idp", "https://idp.example.test/realms/openriti/protocol/openid-connect/token", ""},
			},
			mustText: []string{
				"does **not** inherit",
				"https://thunder.<control-plane-base-domain>/oauth2/token",
				"http://host.k3d.internal:8080/oauth2/token",
				"https://idp.example.com/realms/openriti/protocol/openid-connect/token",
				"kubectl patch clusterworkflow dockerfile-builder-linter --type=json",
			},
		},
	}

	filterRe := regexp.MustCompile(`(?s)jq -ces[^\n]*\n(?:[^\n]*\n)*?.*?'(.*?)'\)\s*\|\|`)
	for _, tc := range cases {
		t.Run(tc.doc, func(t *testing.T) {
			text, err := os.ReadFile(tc.doc)
			require.NoError(t, err)
			content := string(text)
			require.NotContains(t, content, "get clusterworkflow \"$builder\" -o json | jq", "docs must not pipe full ClusterWorkflow objects into kubectl apply")
			require.NotContains(t, content, "get clusterworkflow dockerfile-builder-linter -o json | jq", "linter docs must not pipe full ClusterWorkflow objects into kubectl apply")
			for _, s := range tc.mustText {
				require.Contains(t, content, s)
			}
			matches := filterRe.FindAllStringSubmatch(content, -1)
			require.Len(t, matches, 1, "expected exactly one documented jq -ces patch filter")
			jqFilter := matches[0][1]

			for _, target := range tc.targets {
				path := target
				if !strings.HasPrefix(target, "../../") {
					path = filepath.Join(ciWorkflowsDir, target)
				}
				data, err := os.ReadFile(path)
				require.NoError(t, err)
				cleanJSON, err := sigsyaml.YAMLToJSON(data)
				require.NoError(t, err)
				for _, cfg := range tc.configs {
					t.Run(filepath.Base(path)+"/"+cfg.name, func(t *testing.T) {
						for _, reorder := range []bool{false, true} {
							liveJSON := withServerMetadata(t, cleanJSON, func(doc map[string]any) {
								if reorder {
									reverseArguments(doc)
								}
							})
							cmd := exec.Command(jq, "-ces", "--arg", "url", cfg.url, "--arg", "host", cfg.host, jqFilter)
							cmd.Stdin = strings.NewReader(string(liveJSON))
							patchOut, err := cmd.Output()
							require.NoError(t, err, "documented jq filter must build a valid JSON Patch")
							verifyOAuthPatchResult(t, liveJSON, patchOut, cfg.url, cfg.host,
								"https://host.k3d.internal:8080/oauth2/token", "", false)
						}
						// Missing argument must fail closed.
						missingJSON := withServerMetadata(t, cleanJSON, func(doc map[string]any) {
							args := doc["spec"].(map[string]any)["runTemplate"].(map[string]any)["spec"].(map[string]any)["arguments"].(map[string]any)
							params := args["parameters"].([]any)
							filtered := params[:0]
							for _, item := range params {
								if item.(map[string]any)["name"] != "oauth-host-header" {
									filtered = append(filtered, item)
								}
							}
							args["parameters"] = filtered
						})
						cmd := exec.Command(jq, "-ces", "--arg", "url", cfg.url, "--arg", "host", cfg.host, jqFilter)
						cmd.Stdin = strings.NewReader(string(missingJSON))
						require.Error(t, cmd.Run(), "documented jq filter must reject missing OAuth arguments")
					})
				}
			}
		})
	}
}

// Execute complete documented procedures, including their shell error handling.
// The parent shell must survive while the configuration subshell returns failure.
func TestDocumentedOAuthFailurePropagation(t *testing.T) {
	paths := []string{"../../install/k3d/single-cluster/README.md", "../../install/k3d/multi-cluster/README.md", "../../install/k3d/build-cache/README.md", "../../samples/workflows/custom-steps/linter/README.md"}
	if doc := os.Getenv("OPENRITI_OAUTH_DOC"); doc != "" {
		paths = append(paths, filepath.SplitList(doc)...)
	}
	data, err := os.ReadFile(filepath.Join(ciWorkflowsDir, "dockerfile-builder.yaml"))
	require.NoError(t, err)
	fixture, err := sigsyaml.YAMLToJSON(data)
	require.NoError(t, err)
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			text, err := os.ReadFile(path)
			require.NoError(t, err)
			var block string
			for _, match := range regexp.MustCompile("(?s)```bash\\n(.*?)```").FindAllStringSubmatch(string(text), -1) {
				if strings.Contains(match[1], "wf_json=") {
					require.Empty(t, block)
					block = match[1]
				}
			}
			require.NotEmpty(t, block)
			for _, mode := range []string{"success", "get", "jq", "patch"} {
				t.Run(mode, func(t *testing.T) {
					root := t.TempDir()
					require.NoError(t, os.WriteFile(filepath.Join(root, "fixture.json"), fixture, 0o600))
					script := `kubectl() {
 if [ "$1" = --context ]; then shift 2; fi
 echo "$1" >> "$TRACE"
 case "$1" in
 get) [ "$MODE" != get ] || return 21; cat "$FIXTURE" ;;
 patch) [ "$MODE" != patch ] || return 23 ;;
 esac
}
jq() { [ "$MODE" != jq ] || return 22; command jq "$@"; }
` + block + `
result=$?
echo "PARENT_ALIVE:$result"
exit "$result"
`
					cmd := exec.Command("bash", "-c", script)
					cmd.Env = append(os.Environ(), "MODE="+mode, "TRACE="+filepath.Join(root, "trace"), "FIXTURE="+filepath.Join(root, "fixture.json"))
					out, err := cmd.CombinedOutput()
					require.Contains(t, string(out), "PARENT_ALIVE:", "the procedure must not terminate its calling shell")
					trace, readErr := os.ReadFile(filepath.Join(root, "trace"))
					require.NoError(t, readErr)
					if mode == "success" {
						require.NoError(t, err, string(out))
						return
					}
					require.Error(t, err, string(out))
					require.Contains(t, string(out), "ERROR:")
					require.Contains(t, string(out), "PARENT_ALIVE:1")
					require.Equal(t, 1, strings.Count(string(trace), "get\n"), "failure must stop before later builders")
					require.NotContains(t, string(trace), "label\n", "subsequent installation commands must not run")
					if mode != "patch" {
						require.NotContains(t, string(trace), "patch\n")
					}
				})
			}
		})
	}
}

func TestK3dInstaller_MaintenanceGuard(t *testing.T) {
	data, err := os.ReadFile("../../install/k3d/k3d-install.sh")
	require.NoError(t, err)
	_, body, ok := strings.Cut(string(data), "require_drained_cluster() {\n")
	require.True(t, ok)
	body, _, ok = strings.Cut(body, "\n}")
	require.True(t, ok)
	for _, tc := range []struct {
		name, window, runs string
		want               int
	}{
		{"no-acknowledgement", "false", `{"items":[]}`, 1},
		{"empty", "true", `{"items":[]}`, 0},
		{"completed", "true", `{"items":[{"status":{"conditions":[{"type":"WorkflowCompleted","status":"True"}]}}]}`, 0},
		{"queued", "true", `{"items":[{}]}`, 1},
		{"render-retrying", "true", `{"items":[{"status":{"conditions":[{"type":"WorkflowCompleted","status":"False","reason":"WorkflowRenderingFailed"}]}}]}`, 1},
		{"malformed", "true", `{`, 1},
		{"missing-items", "true", `{}`, 1},
		{"list-failure", "true", `{"items":[]}`, 1},
		{"crd-failure", "true", `{"items":[]}`, 1},
		{"no-crd", "true", `{"items":[]}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrapper := "exec bash <<'BASH'\nset -euo pipefail\nfail() { echo \"$*\" >&2; exit 1; }\nKUBECTL=kubectl\nrequire_drained_cluster() {\n" + body + "\n}\nrequire_drained_cluster\nBASH\n"
			res := runScriptWithEnv(t, wrapper, []envVar{{Name: "OPENRITI_MAINTENANCE_WINDOW", Value: tc.window}, {Name: "RUNS", Value: tc.runs}, {Name: "MODE", Value: tc.name}}, map[string]string{"kubectl": `#!/bin/sh
if [ "$2" = crd ]; then
 [ "$MODE" != crd-failure ] || exit 1
 [ "$MODE" != no-crd ] || exit 0
 echo crd/workflowruns.openriti.dev
else
 [ "$MODE" != list-failure ] || exit 1
 printf '%s' "$RUNS"
fi
`}, nil, nil)
			requireScriptExitCode(t, res, tc.want, "existing-cluster maintenance guard")
		})
	}
}

func TestQuickStartInstaller_MaintenanceGuard(t *testing.T) {
	data, err := os.ReadFile("../../install/quick-start/.helpers.sh")
	require.NoError(t, err)
	_, body, ok := strings.Cut(string(data), "require_drained_quick_start_cluster() {\n")
	require.True(t, ok)
	body, _, ok = strings.Cut(body, "\n}")
	require.True(t, ok)
	for _, tc := range []struct {
		name, window, runs string
		want               int
	}{
		{"no-acknowledgement", "false", `{"items":[]}`, 1},
		{"empty", "true", `{"items":[]}`, 0},
		{"completed", "true", `{"items":[{"status":{"conditions":[{"type":"WorkflowCompleted","status":"True"}]}}]}`, 0},
		{"queued", "true", `{"items":[{}]}`, 1},
		{"render-retrying", "true", `{"items":[{"status":{"conditions":[{"type":"WorkflowCompleted","status":"False","reason":"WorkflowRenderingFailed"}]}}]}`, 1},
		{"malformed", "true", `{`, 1},
		{"missing-items", "true", `{}`, 1},
		{"list-failure", "true", `{"items":[]}`, 1},
		{"crd-failure", "true", `{"items":[]}`, 1},
		{"no-crd", "true", `{"items":[]}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrapper := "exec bash <<'BASH'\nset -euo pipefail\nlog_error() { echo \"$*\" >&2; }\nKUBECTL=kubectl\nrequire_drained_quick_start_cluster() {\n" + body + "\n}\nrequire_drained_quick_start_cluster\nBASH\n"
			res := runScriptWithEnv(t, wrapper, []envVar{{Name: "OPENRITI_MAINTENANCE_WINDOW", Value: tc.window}, {Name: "RUNS", Value: tc.runs}, {Name: "MODE", Value: tc.name}}, map[string]string{"kubectl": `#!/bin/sh
if [ "$2" = crd ]; then
 [ "$MODE" != crd-failure ] || exit 1
 [ "$MODE" != no-crd ] || exit 0
 echo crd/workflowruns.openriti.dev
else
 [ "$MODE" != list-failure ] || exit 1
 printf '%s' "$RUNS"
fi
`}, nil, nil)
			requireScriptExitCode(t, res, tc.want, "existing-cluster maintenance guard")
		})
	}
}

func TestBuildCacheRestore_SchemaCleanup(t *testing.T) {
	data, err := os.ReadFile("../../install/k3d/build-cache/README.md")
	require.NoError(t, err)
	var block string
	for _, match := range regexp.MustCompile("(?s)```bash\\n(.*?)```").FindAllStringSubmatch(string(data), -1) {
		if strings.Contains(match[1], "builder_json=") {
			block = match[1]
		}
	}
	require.NotEmpty(t, block)
	for _, mode := range []string{"present", "absent", "get-failure", "invalid-json", "patch-failure"} {
		t.Run(mode, func(t *testing.T) {
			res := runScriptWithEnv(t, block, []envVar{{Name: "MODE", Value: mode}}, map[string]string{"kubectl": `#!/bin/sh
case "$1" in
 get)
  [ "$MODE" != get-failure ] || exit 1
  if [ "$MODE" = invalid-json ]; then echo '{'; exit 0; fi
  if [ "$MODE" = absent ]; then echo '{"spec":{"parameters":{"openAPIV3Schema":{"properties":{"other":{"type":"string"}}}}}}'
  else echo '{"spec":{"parameters":{"openAPIV3Schema":{"properties":{"cache":{"type":"object"},"other":{"type":"string"}}}}}}'; fi
  ;;
 patch)
  [ "$MODE" != patch-failure ] || exit 1
  printf '%s\n' "$6" >> "$CALLS"
  ;;
 *) exit 2 ;;
esac
`}, nil, nil)
			if mode == "present" || mode == "absent" {
				requireScriptSuccess(t, res, "cache schema cleanup")
			} else {
				requireScriptExitCode(t, res, 1, "cleanup must stop on failure")
				return
			}
			if mode == "present" {
				calls, err := os.ReadFile(filepath.Join(res.root, "calls.log"))
				require.NoError(t, err)
				lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
				require.Len(t, lines, 4)
				for _, line := range lines {
					var patch []map[string]any
					require.NoError(t, json.Unmarshal([]byte(line), &patch))
					require.Equal(t, []map[string]any{{"op": "remove", "path": "/spec/parameters/openAPIV3Schema/properties/cache"}}, patch)
				}
			} else {
				_, err := os.Stat(filepath.Join(res.root, "calls.log"))
				require.ErrorIs(t, err, os.ErrNotExist)
			}
		})
	}
}

func TestQuickStartInstaller_ClusterSelection(t *testing.T) {
	data, err := os.ReadFile("../../install/quick-start/.helpers.sh")
	require.NoError(t, err)
	var functions strings.Builder
	for _, name := range []string{"require_drained_quick_start_cluster", "select_quick_start_context", "create_k3d_cluster"} {
		_, body, ok := strings.Cut(string(data), name+"() {\n")
		require.True(t, ok)
		body, _, ok = strings.Cut(body, "\n}")
		require.True(t, ok)
		functions.WriteString(name + "() {\n" + body + "\n}\n")
	}
	for _, mode := range []string{"existing", "missing-ack", "discovery-error", "invalid-json", "wrong-context", "context-error", "kubeconfig-error"} {
		t.Run(mode, func(t *testing.T) {
			wrapper := "exec bash <<'BASH'\nset -euo pipefail\nCLUSTER_NAME=target\nlog_error() { echo \"$*\" >&2; }\nlog_warning() { :; }\n" + functions.String() + "\ncreate_k3d_cluster\necho mutation >> \"$CALLS\"\nBASH\n"
			ack := "true"
			if mode == "missing-ack" {
				ack = ""
			}
			res := runScriptWithEnv(t, wrapper, []envVar{{Name: "MODE", Value: mode}, {Name: "OPENRITI_MAINTENANCE_WINDOW", Value: ack}}, map[string]string{
				"k3d": `#!/bin/sh
case "$1 $2" in
 "cluster list")
  [ "$MODE" != discovery-error ] || exit 1
  if [ "$MODE" = invalid-json ]; then echo '{'; else echo '[{"name":"target"}]'; fi ;;
 "kubeconfig get") [ "$MODE" != kubeconfig-error ] || exit 1; echo private ;;
 *) exit 2 ;;
esac
`,
				"kubectl": `#!/bin/sh
[ -f "$KUBECONFIG" ] || exit 2
case "$1 $2" in
 "config current-context")
  [ "$MODE" != context-error ] || exit 1
  if [ "$MODE" = wrong-context ]; then echo unrelated; else echo k3d-target; fi ;;
 "get crd") echo crd/workflowruns.openriti.dev ;;
 "get workflowruns") echo '{"items":[]}' ;;
 *) exit 2 ;;
esac
`}, nil, nil)
			if mode == "existing" {
				requireScriptSuccess(t, res, "named cluster reuse")
			} else {
				requireScriptExitCode(t, res, 1, "must reject unsafe reuse")
				_, err := os.Stat(filepath.Join(res.root, "calls.log"))
				require.ErrorIs(t, err, os.ErrNotExist)
			}
		})
	}
}

func TestQuickStartInstaller_InheritedCleanupState(t *testing.T) {
	installer, err := os.ReadFile("../../install/quick-start/install.sh")
	require.NoError(t, err)
	helpers, err := os.ReadFile("../../install/quick-start/.helpers.sh")
	require.NoError(t, err)
	config, err := os.ReadFile("../../install/quick-start/.config.sh")
	require.NoError(t, err)
	dir := t.TempDir()
	for name, data := range map[string][]byte{"install.sh": installer, ".helpers.sh": helpers, ".config.sh": config} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), data, 0600))
	}
	for _, args := range [][]string{{"--help"}, {"--invalid-option"}} {
		t.Run(args[0], func(t *testing.T) {
			callerFile := filepath.Join(t.TempDir(), "caller-kubeconfig")
			require.NoError(t, os.WriteFile(callerFile, []byte("caller-owned"), 0600))
			cmd := exec.Command("bash", append([]string{filepath.Join(dir, "install.sh")}, args...)...)
			cmd.Env = append(os.Environ(), "QUICK_START_KUBECONFIG="+callerFile)
			output, err := cmd.CombinedOutput()
			if args[0] == "--help" {
				require.NoError(t, err, string(output))
			} else {
				require.Error(t, err)
			}
			preserved, err := os.ReadFile(callerFile)
			require.NoError(t, err)
			require.Equal(t, "caller-owned", string(preserved))
		})
	}
}
