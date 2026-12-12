// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package workflowtemplates

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/runtime"
	sigsyaml "sigs.k8s.io/yaml"

	"github.com/openchoreo/openchoreo/api/v1alpha1"
	workflowpipeline "github.com/openchoreo/openchoreo/internal/pipeline/workflow"
	workflowvalidation "github.com/openchoreo/openchoreo/internal/webhook/workflow"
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
				{"k3d", "http://host.k3d.internal:8080/oauth2/token", "thunder.openchoreo.localhost"},
				{"external-idp", "https://idp.example.test/realms/openchoreo/protocol/openid-connect/token", ""},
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
							Labels: map[string]string{"openchoreo.dev/project": "default", "openchoreo.dev/component": "test"},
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

func TestK3dInstaller_PlatformOAuthConfiguration(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is required by the k3d installer")
	}
	data, err := os.ReadFile("../../install/k3d/k3d-install.sh")
	require.NoError(t, err)
	_, body, ok := strings.Cut(string(data), "install_default_resources() {\n")
	require.True(t, ok)
	body, _, ok = strings.Cut(body, "\n}")
	require.True(t, ok)
	res := runScript(t, `asset() { printf '%s' "$1"; }
step() { :; }
KUBECTL=kubectl
install_default_resources() {
`+body+"\n}\ninstall_default_resources\n", map[string]string{
		"kubectl": `#!/bin/sh
case "$1" in
  get) cat "$FIXTURES/$3.json" ;;
  apply)
    if [ "$3" = "-" ]; then cat >> "$FIXTURES/applied.json"; printf '\n' >> "$FIXTURES/applied.json"; fi
    ;;
  label) ;;
  *) exit 1 ;;
esac
`,
	}, func(root string) {
		for _, tc := range ciWorkflowContracts {
			data, err := os.ReadFile(filepath.Join(ciWorkflowsDir, tc.file))
			require.NoError(t, err)
			jsonData, err := sigsyaml.YAMLToJSON(data)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(root, tc.metadataName+".json"), jsonData, 0o600))
		}
	}, func(root string) []string {
		return []string{"KUBECTL=kubectl", "export FIXTURES=" + root + "\nKUBECTL=kubectl"}
	})
	requireScriptSuccess(t, res, "the installer must configure every builder for local k3d")
	f, err := os.Open(filepath.Join(res.root, "applied.json"))
	require.NoError(t, err)
	defer f.Close()
	decoder := json.NewDecoder(f)
	for range ciWorkflowContracts {
		var configured map[string]any
		require.NoError(t, decoder.Decode(&configured))
		name := configured["metadata"].(map[string]any)["name"].(string)
		original, err := os.ReadFile(filepath.Join(res.root, name+".json"))
		require.NoError(t, err)
		// Assert the routing values, then restore them for a full structural
		// comparison to prove no unrelated settings or secret wiring changed.
		args := configured["spec"].(map[string]any)["runTemplate"].(map[string]any)["spec"].(map[string]any)["arguments"].(map[string]any)["parameters"].([]any)
		for _, arg := range args {
			p := arg.(map[string]any)
			switch p["name"] {
			case "oauth-token-url":
				require.Equal(t, "http://host.k3d.internal:8080/oauth2/token", p["value"])
				p["value"] = "https://host.k3d.internal:8080/oauth2/token"
			case "oauth-host-header":
				require.Equal(t, "thunder.openchoreo.localhost", p["value"])
				p["value"] = ""
			}
		}
		restored, err := json.Marshal(configured)
		require.NoError(t, err)
		require.JSONEq(t, string(original), string(restored))
	}
}

func TestQuickStartInstaller_PlatformOAuthConfiguration(t *testing.T) {
	for _, mode := range []string{"success", "get-failure", "apply-failure", "missing-argument", "bundle-apply-failure"} {
		t.Run(mode, func(t *testing.T) {
			if _, err := exec.LookPath("jq"); err != nil {
				t.Skip("jq is required by the k3d installer")
			}
			data, err := os.ReadFile("../../install/quick-start/.helpers.sh")
			require.NoError(t, err)
			_, body, ok := strings.Cut(string(data), "install_default_resources() {\n")
			require.True(t, ok)
			body, _, ok = strings.Cut(body, "\n}")
			require.True(t, ok)
			res := runScript(t, "exec bash <<'BASH'\n"+`asset() { printf '%s' "$1"; }
step() { :; }
log_info() { :; }
log_success() { :; }
log_error() { :; }
KUBECTL=kubectl
SCRIPT_DIR="$FIXTURES/quick-start"
install_default_resources() {
`+body+"\n}\ninstall_default_resources\nBASH\n", map[string]string{
				"sleep": "#!/bin/sh\nexit 0\n",
				"kubectl": `#!/bin/sh
case "$1" in
  get) if [ "$2" = "crd" ]; then exit 0; fi; if [ "$FAIL_MODE" = "get-failure" ]; then exit 1; fi; cat "$FIXTURES/$3.json" ;;
  apply)
    if [ "$FAIL_MODE" = "bundle-apply-failure" ]; then exit 1; fi
    if [ "$3" = "-" ] && [ "$FAIL_MODE" = "apply-failure" ]; then exit 1; fi
    if [ "$3" = "-" ]; then cat >> "$FIXTURES/applied.json"; printf '\n' >> "$FIXTURES/applied.json"; fi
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
					jsonData, err := sigsyaml.YAMLToJSON(data)
					require.NoError(t, err)
					if mode == "missing-argument" {
						cmd := exec.Command("jq", `del(.spec.runTemplate.spec.arguments.parameters[] | select(.name == "oauth-host-header"))`)
						cmd.Stdin = strings.NewReader(string(jsonData))
						jsonData, err = cmd.Output()
						require.NoError(t, err)
					}
					require.NoError(t, os.WriteFile(filepath.Join(root, tc.metadataName+".json"), jsonData, 0o600))
				}
			}, func(root string) []string {
				return []string{"KUBECTL=kubectl", "export FIXTURES=" + root + "\nexport FAIL_MODE=" + mode + "\nKUBECTL=kubectl"}
			})
			if mode != "success" {
				requireScriptExitCode(t, res, 1, "configuration errors must fail installation")
				return
			}
			requireScriptSuccess(t, res, "the installer must configure every builder for local k3d")
			f, err := os.Open(filepath.Join(res.root, "applied.json"))
			require.NoError(t, err)
			defer f.Close()
			decoder := json.NewDecoder(f)
			for range ciWorkflowContracts {
				var configured map[string]any
				require.NoError(t, decoder.Decode(&configured))
				name := configured["metadata"].(map[string]any)["name"].(string)
				original, err := os.ReadFile(filepath.Join(res.root, name+".json"))
				require.NoError(t, err)
				// Assert the routing values, then restore them for a full structural
				// comparison to prove no unrelated settings or secret wiring changed.
				args := configured["spec"].(map[string]any)["runTemplate"].(map[string]any)["spec"].(map[string]any)["arguments"].(map[string]any)["parameters"].([]any)
				for _, arg := range args {
					p := arg.(map[string]any)
					switch p["name"] {
					case "oauth-token-url":
						require.Equal(t, "http://host.k3d.internal:8080/oauth2/token", p["value"])
						p["value"] = "https://host.k3d.internal:8080/oauth2/token"
					case "oauth-host-header":
						require.Equal(t, "thunder.openchoreo.localhost", p["value"])
						p["value"] = ""
					}
				}
				restored, err := json.Marshal(configured)
				require.NoError(t, err)
				require.JSONEq(t, string(original), string(restored))
			}

		})
	}
}

func TestDocumentedLocalOAuthRouting(t *testing.T) {
	jq, err := exec.LookPath("jq")
	require.NoError(t, err)
	for _, path := range []string{"../../install/k3d/build-cache/README.md", "../../samples/workflows/custom-steps/linter/README.md"} {
		t.Run(path, func(t *testing.T) {
			text, err := os.ReadFile(path)
			require.NoError(t, err)
			matches := regexp.MustCompile(`(?s)jq '\n(.*?)\n\s*'\s*\|`).FindAllSubmatch(text, -1)
			require.Len(t, matches, 1)
			files, err := filepath.Glob(filepath.Join(ciWorkflowsDir, "*.yaml"))
			require.NoError(t, err)
			if strings.Contains(path, "linter") {
				files = []string{"../../samples/workflows/custom-steps/linter/dockerfile-builder-linter.yaml"}
			}
			for _, file := range files {
				data, err := os.ReadFile(file)
				require.NoError(t, err)
				original, err := sigsyaml.YAMLToJSON(data)
				require.NoError(t, err)
				cmd := exec.Command(jq, string(matches[0][1]))
				cmd.Stdin = strings.NewReader(string(original))
				configured, err := cmd.Output()
				require.NoError(t, err)
				var wf clusterWorkflow
				require.NoError(t, yaml.Unmarshal(configured, &wf))
				requireParameterValue(t, wf.Spec.RunTemplate.Spec.Arguments, "oauth-token-url", "http://host.k3d.internal:8080/oauth2/token", "documented local URL")
				requireParameterValue(t, wf.Spec.RunTemplate.Spec.Arguments, "oauth-host-header", "thunder.openchoreo.localhost", "documented local Host")
				reverse := exec.Command(jq, `(.spec.runTemplate.spec.arguments.parameters[] | select(.name == "oauth-token-url").value) = "https://host.k3d.internal:8080/oauth2/token" | (.spec.runTemplate.spec.arguments.parameters[] | select(.name == "oauth-host-header").value) = ""`)
				reverse.Stdin = strings.NewReader(string(configured))
				restored, err := reverse.Output()
				require.NoError(t, err)
				require.JSONEq(t, string(original), string(restored), "all unrelated fields, including lint and secret configuration, must be preserved")
			}
		})
	}
}
