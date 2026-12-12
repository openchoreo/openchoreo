// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package workflowtemplates

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const occStub = `#!/bin/sh
args="$*"
echo "occ $args" >> "$CALLS"
if [ "$1" = "version" ]; then
  echo "occ-test"
  exit 0
fi
echo "occ-cwd $(pwd -P)" >> "$CALLS"
out=""
while [ "$#" -gt 0 ]; do
  if [ "$1" = "-o" ]; then
    out="$2"
    break
  fi
  shift
done
if [ -n "$out" ]; then
  cat > "$out" <<'YAML'
apiVersion: openchoreo.dev/v1alpha1
kind: Workload
metadata:
  name: component
spec:
  container:
    image: registry.example.com/app:new
YAML
fi
exit 0
`

const workloadYQStub = `#!/bin/sh
echo "yq $*" >> "$CALLS"
if [ "$1" = "-r" ]; then
  echo "component"
  exit 0
fi
cat <<'JSON'
{"metadata":{"name":"component"},"spec":{"container":{"image":"registry.example.com/app:new"}}}
JSON
exit 0
`

const workloadJQStub = `#!/bin/sh
echo "jq $*" >> "$CALLS"
case "$1" in
  -er)
    exec __REAL_JQ__ "$@"
    ;;
  -c)
    cat "$3"
    ;;
  --arg)
    cat <<'JSON'
{"metadata":{"name":"component","labels":{"preserve":"field"}},"spec":{"container":{"image":"registry.example.com/app:new"},"unchanged":"keep"}}
JSON
    ;;
  --rawfile)
    case "$*" in
      *'"true"'*)
        cat <<'JSON'
{"metadata":{"annotations":{"openchoreo.dev/workload":"payload","openchoreo.dev/workload-from-source":"true"}}}
JSON
        ;;
      *)
        cat <<'JSON'
{"metadata":{"annotations":{"openchoreo.dev/workload":"payload","openchoreo.dev/workload-from-source":"false"}}}
JSON
        ;;
    esac
    ;;
  *)
    cat
    ;;
esac
exit 0
`

func workloadJQStubScript(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("jq")
	require.NoError(t, err, "real jq is required for OAuth response parsing")
	return strings.ReplaceAll(workloadJQStub, "__REAL_JQ__", "'"+strings.ReplaceAll(path, "'", "'\\''")+"'")
}

func TestGenerateWorkload_ConfigurableOAuthRequest(t *testing.T) {
	for _, file := range []string{"generate-workload.yaml", "generate-workload-k3d.yaml"} {
		for _, tc := range []struct{ name, url, host, scope string }{
			{"k3d", "http://host.k3d.internal:8080/oauth2/token", "thunder.openchoreo.localhost", ""},
			{"external-idp", "https://idp.example.test/realms/openchoreo/protocol/openid-connect/token", "", "publish workloads"},
			{"custom-host", "https://gateway.example.test/oauth2/token", "idp.example.test", "publish workloads"},
		} {
			t.Run(file+"/"+tc.name, func(t *testing.T) {
				// Record token-request arguments separately from API requests. The
				// token endpoint is arbitrary; it need not contain Thunder's path.
				curlStub := `#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = "$TOKEN_URL" ]; then
    for value in "$@"; do printf 'oauth-arg %s\n' "$value" >> "$CALLS"; done
    printf '%s\n' '{"access_token":"synthetic-token"}'
    exit 0
  fi
done
` + strings.TrimPrefix(workloadCurlStub(201, false), "#!/bin/sh\n")
				env := envForTemplate(t, file, "generate-workload-cr")
				env = append(env, envVar{Name: "TOKEN_URL", Value: tc.url})
				res := runScriptWithEnv(t, scriptForTemplate(t, file, "generate-workload-cr"), env,
					map[string]string{"occ": occStub, "yq": workloadYQStub, "jq": workloadJQStubScript(t), "curl": curlStub},
					func(root string) {
						require.NoError(t, os.MkdirAll(filepath.Join(root, "mnt-vol", "source", "service"), 0o755))
					}, withReplacements(func(root string) []string {
						return workloadReplacements(root, "service", tc.scope)
					}, "{{inputs.parameters.oauth-token-url}}", tc.url, "{{inputs.parameters.oauth-host-header}}", tc.host))
				requireScriptSuccess(t, res, "configured IdP must allow workload publishing and annotation")
				require.Contains(t, res.calls, "oauth-arg "+tc.url)
				require.Contains(t, res.calls, "oauth-arg client_secret=client-secret")
				if tc.host == "" {
					requireNoCall(t, res, "oauth-arg Host:", "empty Host must not override curl's URL-derived Host")
				} else {
					require.Contains(t, res.calls, "oauth-arg Host: "+tc.host)
				}
				if tc.scope != "" {
					require.Contains(t, res.calls, "oauth-arg scope="+tc.scope)
				}
				for _, flag := range []string{"-k", "-sk", "-ks", "--insecure"} {
					require.NotContains(t, res.calls, "oauth-arg "+flag, "token requests must verify TLS")
				}
				require.NotContains(t, res.output, "client-secret")
				require.NotContains(t, res.output, "synthetic-token")
			})
		}
	}
}

func TestGenerateWorkload_EmptyOAuthURLFailsBeforeRequest(t *testing.T) {
	for _, file := range []string{"generate-workload.yaml", "generate-workload-k3d.yaml"} {
		t.Run(file, func(t *testing.T) {
			res := runScriptWithEnv(t, scriptForTemplate(t, file, "generate-workload-cr"),
				envForTemplate(t, file, "generate-workload-cr"),
				map[string]string{"occ": occStub, "yq": workloadYQStub, "jq": workloadJQStubScript(t), "curl": workloadCurlStub(201, false)},
				func(root string) {
					require.NoError(t, os.MkdirAll(filepath.Join(root, "mnt-vol", "source", "service"), 0o755))
				}, withReplacements(func(root string) []string {
					return workloadReplacements(root, "service", "")
				}, "{{inputs.parameters.oauth-token-url}}", ""))
			requireScriptExitCode(t, res, 1, "an empty platform token URL must fail closed")
			requireNoCall(t, res, "curl ", "an empty endpoint must not send credentials or call the API")
		})
	}
}

func workloadCurlStub(createCode int, emptyToken bool) string {
	token := `{"access_token":"token"}`
	if emptyToken {
		token = `{}`
	}
	return fmt.Sprintf(`#!/bin/sh
method="GET"
url=""
data=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -X)
      shift
      method="$1"
      ;;
    -d)
      shift
      data="$1"
      ;;
    -H)
      shift
      echo "curl-header $1" >> "$CALLS"
      ;;
    --data-urlencode)
      shift
      echo "curl-form $1" >> "$CALLS"
      ;;
    http://*|https://*)
      url="$1"
      ;;
  esac
  shift
done
echo "curl $method $url" >> "$CALLS"
if [ -n "$data" ]; then
  path="${data#@}"
  if [ -f "$path" ]; then
    echo "curl-data $(tr -d '\n' < "$path")" >> "$CALLS"
  fi
fi
case "$url" in
  *oauth2/token*)
    printf '%%s\n' '%s'
    ;;
  */api/v1/namespaces/default/workloads)
    printf '{"status":"create"}\n%d\n'
    ;;
  */api/v1/namespaces/default/workloads/component)
    if [ "$method" = "GET" ]; then
      printf '{"metadata":{"name":"component","labels":{"preserve":"field"}},"spec":{"container":{"image":"registry.example.com/app:old"},"unchanged":"keep"}}\n200\n'
    else
      printf '{"status":"updated"}\n200\n'
    fi
    ;;
  */api/v1/namespaces/default/workflowruns/run-1)
    if [ "$method" = "GET" ]; then
      printf '{"metadata":{"annotations":{}}}\n200\n'
    else
      printf '{"status":"annotated"}\n200\n'
    fi
    ;;
  *)
    printf '{"error":"unexpected url"}\n500\n'
    ;;
esac
`, token, createCode)
}

func workloadReplacements(root string, appPath string, scope string) []string {
	return []string{
		"{{inputs.parameters.image}}", "registry.example.com/app:new",
		"{{inputs.parameters.run-name}}", "run-1",
		"{{inputs.parameters.source-commit}}", "abcdef1234567890abcdef1234567890abcdef12",
		"{{inputs.parameters.source-branch}}", "main",
		"{{inputs.parameters.source-repository}}", "https://github.com/org/repo.git",
		"{{inputs.parameters.source-authored-at}}", "2026-01-15T10:30:00+00:00",
		"{{workflow.parameters.project-name}}", "project",
		"{{workflow.parameters.component-name}}", "component",
		"{{workflow.parameters.namespace-name}}", "default",
		"{{workflow.parameters.app-path}}", appPath,
		"{{inputs.parameters.oauth-token-url}}", "https://auth.example.test/oauth2/token",
		"{{inputs.parameters.oauth-host-header}}", "",
		"{{inputs.parameters.api-server-host-header}}", "api.example.test",
		"{{inputs.parameters.oauth-client-id}}", "client-id",
		"{{inputs.parameters.oauth-client-secret}}", "client-secret",
		"{{inputs.parameters.oauth-scope}}", scope,
		"{{inputs.parameters.api-server-url}}", "https://api.example.test",
		"/tmp/openchoreo-workload", filepath.Join(root, "workload-tmp"),
		"/tmp/openchoreo", filepath.Join(root, "home"),
		"/mnt/vol", filepath.Join(root, "mnt-vol"),
		"/tools", filepath.Join(root, "tools"),
	}
}

func TestGenerateWorkload_CreateFromSourceBehavior(t *testing.T) {
	script := scriptForTemplate(t, "generate-workload.yaml", "generate-workload-cr")
	env := envForTemplate(t, "generate-workload.yaml", "generate-workload-cr")
	res := runScriptWithEnv(t, script, env, map[string]string{
		"occ":  occStub,
		"yq":   workloadYQStub,
		"jq":   workloadJQStubScript(t),
		"curl": workloadCurlStub(201, false),
	}, func(root string) {
		appDir := filepath.Join(root, "mnt-vol", "source", "service")
		require.NoError(t, os.MkdirAll(appDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(appDir, "workload.yaml"), []byte("kind: Workload\n"), 0o644))
		require.NoError(t, os.MkdirAll(filepath.Join(root, "tools", "bin"), 0o755))
	}, func(root string) []string {
		return workloadReplacements(root, "service", "scope-a")
	})

	requireHasCall(t, res, "curl POST https://api.example.test/api/v1/namespaces/default/workloads",
		"source-defined workload must assign RESPONSE from curl POST before reading HTTP_CODE")
	requireScriptSuccess(t, res, "source-defined workload should be created through the workload API and annotated on the WorkflowRun")
	requireCallContains(t, res, "occ workload create", "--descriptor workload.yaml",
		"source workload.yaml must be passed to occ with --descriptor")
	requireCallContains(t, res, "occ workload create", "--source-commit abcdef1234567890abcdef1234567890abcdef12",
		"source-defined workload creation must forward the resolved commit SHA to occ")
	requireCallContains(t, res, "occ workload create", "--source-branch main",
		"source-defined workload creation must forward the branch to occ")
	requireCallContains(t, res, "occ workload create", "--source-repository https://github.com/org/repo.git",
		"source-defined workload creation must forward the repository URL to occ")
	requireCallContains(t, res, "occ workload create", "--source-authored-at 2026-01-15T10:30:00+00:00",
		"source-defined workload creation must forward the commit author timestamp to occ")
	requireHasCall(t, res, "yq -o=json del(.apiVersion) | del(.kind)",
		"generated workload payload must strip apiVersion and kind before API submission")
	requireHasCall(t, res, "curl-form scope=scope-a",
		"OAuth token request must include scope when oauth-scope is configured")
	requireCallContains(t, res, "curl-data", `"openchoreo.dev/workload-from-source":"true"`,
		"WorkflowRun annotation must record that the workload came from source")
}

func TestGenerateWorkload_AutoGeneratedConflictMergesImageAndSource(t *testing.T) {
	script := scriptForTemplate(t, "generate-workload.yaml", "generate-workload-cr")
	env := envForTemplate(t, "generate-workload.yaml", "generate-workload-cr")
	res := runScriptWithEnv(t, script, env, map[string]string{
		"occ":  occStub,
		"yq":   workloadYQStub,
		"jq":   workloadJQStubScript(t),
		"curl": workloadCurlStub(409, false),
	}, func(root string) {
		require.NoError(t, os.MkdirAll(filepath.Join(root, "mnt-vol", "source", "service"), 0o755))
		require.NoError(t, os.MkdirAll(filepath.Join(root, "tools", "bin"), 0o755))
	}, func(root string) []string {
		return workloadReplacements(root, "service", "")
	})

	requireHasCall(t, res, "curl POST https://api.example.test/api/v1/namespaces/default/workloads",
		"auto-generated workload must assign RESPONSE from curl POST before reading HTTP_CODE")
	requireScriptSuccess(t, res, "auto-generated workload conflict should update the container image and source, and annotate the WorkflowRun")
	requireHasCall(t, res, "occ workload create",
		"auto-generated workload must still be generated through occ")
	requireNoCallContains(t, res, "occ workload create", "--descriptor workload.yaml",
		"auto-generated workload must not pass --descriptor when workload.yaml is absent")
	requireCallContains(t, res, "occ workload create", "--source-commit abcdef1234567890abcdef1234567890abcdef12",
		"auto-generated workload creation must also forward the resolved commit SHA to occ")
	requireCallContains(t, res, "occ workload create", "--source-branch main",
		"auto-generated workload creation must forward the source branch to occ")
	requireCallContains(t, res, "occ workload create", "--source-repository https://github.com/org/repo.git",
		"auto-generated workload creation must forward the source repository to occ")
	requireCallContains(t, res, "occ workload create", "--source-authored-at 2026-01-15T10:30:00+00:00",
		"auto-generated workload creation must forward the commit author time to occ")
	requireHasCall(t, res, "curl GET https://api.example.test/api/v1/namespaces/default/workloads/component",
		"409 on auto-generated workload must fetch the existing workload before merge")
	requireHasCall(t, res, "curl PUT https://api.example.test/api/v1/namespaces/default/workloads/component",
		"409 on auto-generated workload must PUT the merged workload")
	requireCallContains(t, res, "curl-data", `"preserve":"field"`,
		"auto-generated workload merge must preserve existing non-image fields")
	requireCallContains(t, res, "curl-data", `"image":"registry.example.com/app:new"`,
		"auto-generated workload merge must update the container image")

	// The 409 merge must carry provenance too. jq is stubbed here, so assert on the
	// invocation the template makes rather than on the stub's output: reading
	// spec.source out of the freshly generated workload, and assigning it into the
	// existing one. Merging the image alone would leave the previous build's commit
	// attached to this one and report a wrong Lead Time for Changes.
	requireHasCall(t, res, "jq -c .spec.source // null",
		"409 merge must read spec.source from the newly generated workload")
	requireCallContains(t, res, "jq --arg img", "--argjson src",
		"409 merge must pass the new source into jq")
	requireCallContains(t, res, "jq --arg img", ".spec.source = $src",
		"409 merge must assign the new source onto the existing workload")
	requireCallContains(t, res, "curl-data", `"openchoreo.dev/workload-from-source":"false"`,
		"WorkflowRun annotation must record that the workload was auto-generated")
}

func TestGenerateWorkload_EmptyOAuthTokenFailsBeforeCreate(t *testing.T) {
	for _, file := range []string{"generate-workload.yaml", "generate-workload-k3d.yaml"} {
		t.Run(file, func(t *testing.T) {
			script := scriptForTemplate(t, file, "generate-workload-cr")
			env := envForTemplate(t, file, "generate-workload-cr")
			// An IdP error may contain sensitive details. Never print its body.
			curlStub := strings.ReplaceAll(workloadCurlStub(201, true),
				"'{}'", `'{"error":"sensitive-provider-response"}'`)
			res := runScriptWithEnv(t, script, env, map[string]string{
				"occ": occStub, "yq": workloadYQStub, "jq": workloadJQStubScript(t), "curl": curlStub,
			}, func(root string) {
				require.NoError(t, os.MkdirAll(filepath.Join(root, "mnt-vol", "source", "service"), 0o755))
			}, func(root string) []string {
				return workloadReplacements(root, "service", "")
			})
			requireScriptExitCode(t, res, 1, "empty OAuth access_token should fail before calling the workload API")
			requireOutputContains(t, res, "Failed to get access token",
				"empty OAuth access_token failure should explain that token acquisition failed")
			require.NotContains(t, res.output, "sensitive-provider-response")
			requireNoCallContains(t, res, "curl POST", "/api/v1/namespaces/default/workloads",
				"workload API must not be called when OAuth token acquisition fails")
		})
	}
}

func requireOutputContains(t *testing.T, res scriptRunResult, needle string, contract string) {
	t.Helper()
	if strings.Contains(res.output, needle) {
		return
	}
	t.Fatalf(`
contract:
  %s

expected output to contain:
  %q

script output:
%s

recorded calls:
%s`,
		contract,
		needle,
		formatScriptOutput(res),
		formatCalls(res, res.calls),
	)
}

func TestGenerateWorkload_AppPathOutsideRepositoryFailsBeforeCreate(t *testing.T) {
	for _, file := range []string{"generate-workload.yaml", "generate-workload-k3d.yaml"} {
		t.Run(file, func(t *testing.T) {
			script := scriptForTemplate(t, file, "generate-workload-cr")
			env := envForTemplate(t, file, "generate-workload-cr")
			res := runScriptWithEnv(t, script, env, map[string]string{
				"occ":  occStub,
				"yq":   workloadYQStub,
				"jq":   workloadJQStubScript(t),
				"curl": workloadCurlStub(201, false),
			}, func(root string) {
				require.NoError(t, os.MkdirAll(filepath.Join(root, "mnt-vol", "source"), 0o755))
				require.NoError(t, os.MkdirAll(filepath.Join(root, "outside"), 0o755))
				require.NoError(t, os.MkdirAll(filepath.Join(root, "tools", "bin"), 0o755))
			}, func(root string) []string {
				return workloadReplacements(root, "../../outside", "scope-a")
			})

			requireScriptExitCode(t, res, 1, "an app path that resolves outside the repository must fail before workload generation")
			requireOutputContains(t, res, "resolves outside the repository",
				"the failure must explain that the application path resolves outside the repository")
			requireNoCall(t, res, "occ workload create",
				"occ must not run when the application path resolves outside the repository")
			requireNoCall(t, res, "curl",
				"the workload API must not be called when the application path resolves outside the repository")
		})
	}
}

func TestGenerateWorkload_DescriptorSymlinkOutsideRepositoryFailsBeforeCreate(t *testing.T) {
	for _, file := range []string{"generate-workload.yaml", "generate-workload-k3d.yaml"} {
		t.Run(file, func(t *testing.T) {
			script := scriptForTemplate(t, file, "generate-workload-cr")
			env := envForTemplate(t, file, "generate-workload-cr")
			res := runScriptWithEnv(t, script, env, map[string]string{
				"occ":  occStub,
				"yq":   workloadYQStub,
				"jq":   workloadJQStubScript(t),
				"curl": workloadCurlStub(201, false),
			}, func(root string) {
				source := filepath.Join(root, "mnt-vol", "source")
				require.NoError(t, os.MkdirAll(source, 0o755))
				require.NoError(t, os.MkdirAll(filepath.Join(root, "outside"), 0o755))
				require.NoError(t, os.MkdirAll(filepath.Join(root, "tools", "bin"), 0o755))
				// A workload.yaml that is a symlink to a descriptor outside the checkout.
				require.NoError(t, os.WriteFile(filepath.Join(root, "outside", "workload.yaml"), []byte("kind: Workload\n"), 0o644))
				require.NoError(t, os.Symlink(filepath.Join(root, "outside", "workload.yaml"), filepath.Join(source, "workload.yaml")))
			}, func(root string) []string {
				return workloadReplacements(root, ".", "scope-a")
			})

			requireScriptExitCode(t, res, 1, "a workload.yaml symlink resolving outside the repository must fail before workload generation")
			requireOutputContains(t, res, "resolves outside the repository",
				"the failure must explain that the workload descriptor resolves outside the repository")
			requireNoCall(t, res, "occ workload create",
				"occ must not run when the workload descriptor resolves outside the repository")
		})
	}
}

func TestGenerateWorkload_SymlinkDotDotDoesNotEscapeViaCd(t *testing.T) {
	// APP_PATH="jump/../.." with jump a symlink: readlink -f resolves to the
	// repo root (the guard accepts), but a raw `cd` on the un-canonicalized path
	// lands in /mnt/vol, one level above the checkout. Canonicalizing
	// DESCRIPTOR_PATH first keeps cd inside the repo. The in-checkout descriptor
	// read by both the guarded and vulnerable code is at source/workload.yaml;
	// the only observable difference is the directory occ runs from, so the test
	// asserts occ's physical working directory is the repository source.
	for _, file := range []string{"generate-workload.yaml", "generate-workload-k3d.yaml"} {
		t.Run(file, func(t *testing.T) {
			script := scriptForTemplate(t, file, "generate-workload-cr")
			env := envForTemplate(t, file, "generate-workload-cr")
			res := runScriptWithEnv(t, script, env, map[string]string{
				"occ":  occStub,
				"yq":   workloadYQStub,
				"jq":   workloadJQStubScript(t),
				"curl": workloadCurlStub(201, false),
			}, func(root string) {
				source := filepath.Join(root, "mnt-vol", "source")
				require.NoError(t, os.MkdirAll(filepath.Join(source, "deep", "a"), 0o755))
				require.NoError(t, os.Symlink("deep/a", filepath.Join(source, "jump")))
				// in-checkout descriptor: the guarded path must read this one
				require.NoError(t, os.WriteFile(filepath.Join(source, "workload.yaml"), []byte("kind: Workload\n"), 0o644))
				// an out-of-checkout descriptor the escaping `cd` would expose
				require.NoError(t, os.WriteFile(filepath.Join(root, "mnt-vol", "workload.yaml"), []byte("kind: Workload\n"), 0o644))
				require.NoError(t, os.MkdirAll(filepath.Join(root, "tools", "bin"), 0o755))
			}, func(root string) []string {
				return workloadReplacements(root, "jump/../..", "scope-a")
			})

			sourceDir, err := filepath.EvalSymlinks(filepath.Join(res.root, "mnt-vol", "source"))
			require.NoError(t, err)
			requireScriptSuccess(t, res,
				"a symlinked app path with .. that canonicalizes inside the repository must still produce a workload")
			requireCallContains(t, res, "occ-cwd", sourceDir,
				"occ must run from the repository source directory, not an escaped directory reached by a raw cd")
		})
	}
}

func TestGenerateWorkload_JSONTokenResponses(t *testing.T) {
	for _, file := range []string{"generate-workload.yaml", "generate-workload-k3d.yaml"} {
		for _, tc := range []struct {
			name, response string
			valid          bool
		}{
			{"compact", `{"access_token":"synthetic-token"}`, true},
			{"spaces", `{"access_token": "synthetic-token"}`, true},
			{"multiline", "{\n  \"access_token\": \"synthetic-token\"\n}", true},
			{"escaped", `{"access_token":"synthetic\u002dtoken"}`, true},
			{"missing", `{}`, false}, {"empty", `{"access_token":""}`, false},
			{"null", `{"access_token":null}`, false}, {"number", `{"access_token":42}`, false},
			{"boolean", `{"access_token":true}`, false}, {"object", `{"access_token":{}}`, false},
			{"array", `{"access_token":[]}`, false}, {"malformed", `{broken`, false},
			{"sensitive-error", `{"error":"sensitive-provider-response"}`, false},
		} {
			t.Run(file+"/"+tc.name, func(t *testing.T) {
				curl := strings.Replace(workloadCurlStub(201, false), `'{"access_token":"token"}'`, "'"+tc.response+"'", 1)
				jq := workloadJQStubScript(t)
				res := runScriptWithEnv(t, scriptForTemplate(t, file, "generate-workload-cr"), envForTemplate(t, file, "generate-workload-cr"), map[string]string{"curl": curl, "jq": jq, "occ": occStub, "yq": workloadYQStub}, func(root string) {
					require.NoError(t, os.MkdirAll(filepath.Join(root, "mnt-vol", "source", "service"), 0o755))
				}, func(root string) []string { return workloadReplacements(root, "service", "") })
				if tc.valid {
					requireScriptSuccess(t, res, "valid JSON token must publish workload")
					requireCallContains(t, res, "curl-header", "Authorization: Bearer synthetic-token", "JSON escaping must be decoded before authentication")
				} else {
					requireScriptExitCode(t, res, 1, "invalid token response must fail closed")
					requireNoCallContains(t, res, "curl POST", "/api/v1/", "invalid token must not call workload API")
					requireOutputContains(t, res, "Failed to get access token", "safe error required")
				}
				require.NotContains(t, res.output, "synthetic-token")
				require.NotContains(t, res.output, "sensitive-provider-response")
			})
		}
	}
}
