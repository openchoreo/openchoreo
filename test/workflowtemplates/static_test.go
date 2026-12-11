// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package workflowtemplates

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

type templateContract struct {
	metadataName string
	templateName string
}

// allTemplates maps every shipped template file to its expected metadata.name
// and the Argo template that owns the embedded shell contract.
var allTemplates = map[string]templateContract{
	"checkout-source.yaml":           {"checkout-source", "checkout"},
	"containerfile-build.yaml":       {"containerfile-build", "build-image"},
	"ballerina-buildpack-build.yaml": {"ballerina-buildpack-build", "build-image"},
	"gcp-buildpacks-build.yaml":      {"gcp-buildpacks-build", "build-image"},
	"paketo-buildpacks-build.yaml":   {"paketo-buildpacks-build", "build-image"},
	"publish-image.yaml":             {"publish-image", "publish-image"},
	"publish-image-k3d.yaml":         {"publish-image", "publish-image"},
	"generate-workload.yaml":         {"generate-workload", "generate-workload-cr"},
	"generate-workload-k3d.yaml":     {"generate-workload", "generate-workload-cr"},
}

// buildTemplates are the four image-build templates that share a common
// contract (path validation, build-env plumbing, app-image.tar output).
var buildTemplates = []string{
	"containerfile-build.yaml",
	"ballerina-buildpack-build.yaml",
	"gcp-buildpacks-build.yaml",
	"paketo-buildpacks-build.yaml",
}

var buildpackTemplates = []string{
	"ballerina-buildpack-build.yaml",
	"gcp-buildpacks-build.yaml",
	"paketo-buildpacks-build.yaml",
}

// requireContains asserts every needle is present in the script (scenario 21+:
// feature-deletion guard).
func requireContains(t *testing.T, script string, needles ...string) {
	t.Helper()
	for _, n := range needles {
		if strings.Contains(script, n) {
			continue
		}
		t.Fatalf(`
contract:
  workflow-template script must contain required construct

missing:
  %q`, n)
	}
}

func requireRegexp(t *testing.T, pattern *regexp.Regexp, script string, contract string) {
	t.Helper()
	if pattern.MatchString(script) {
		return
	}
	t.Fatalf(`
contract:
  %s

missing pattern:
  %q`, contract, pattern.String())
}

func requireEqualContract[T comparable](t *testing.T, got, want T, contract string) {
	t.Helper()
	if got == want {
		return
	}
	t.Fatalf(`
contract:
  %s

expected:
  %v

actual:
  %v`, contract, want, got)
}

func requireTrueContract(t *testing.T, got bool, contract string) {
	t.Helper()
	if got {
		return
	}
	t.Fatalf(`
contract:
  %s

expected:
  true

actual:
  false`, contract)
}

func requireNotContains(t *testing.T, script string, needle string, contract string) {
	t.Helper()
	if !strings.Contains(script, needle) {
		return
	}
	t.Fatalf(`
contract:
  %s

unexpected:
  %q`, contract, needle)
}

func requireEnvContains(t *testing.T, env []envVar, name string, valueNeedle string, contract string) {
	t.Helper()
	for _, item := range env {
		if item.Name == name && strings.Contains(item.Value, valueNeedle) {
			return
		}
	}
	t.Fatalf(`
contract:
  %s

expected env:
  %s contains %q

actual env:
  %v`, contract, name, valueNeedle, env)
}

// --- Cross-cutting invariants (scenario 21, 22) ---

func TestAllTemplates_ParseAndShape(t *testing.T) {
	for file, contract := range allTemplates {
		t.Run(file, func(t *testing.T) {
			wt := loadTemplate(t, file)
			requireEqualContract(t, wt.Kind, "ClusterWorkflowTemplate",
				"workflow-template YAML must be an Argo ClusterWorkflowTemplate")
			requireEqualContract(t, wt.Metadata.Name, contract.metadataName,
				"workflow-template metadata.name must match the shipped contract")
			requireTrueContract(t, len(wt.Spec.Templates) > 0,
				"workflow-template must define at least one Argo template")

			script := scriptForTemplate(t, file, contract.templateName)
			requireTrueContract(t, strings.HasPrefix(strings.TrimSpace(script), "set -e"),
				"workflow-template script must start with set -e")
		})
	}
}

// --- checkout-source: provider + auth contract (scenarios 1-6) ---

func TestCheckoutSource_AuthAndProviderContract(t *testing.T) {
	s := scriptForTemplate(t, "checkout-source.yaml", "checkout")

	t.Run("ssh config covers all four known providers", func(t *testing.T) {
		requireContains(t, s,
			"Host github.com",
			"Host gitlab.com",
			"Host bitbucket.org",
			"Host git-codecommit.*.amazonaws.com",
			"StrictHostKeyChecking no",
		)
	})

	t.Run("auth-type detection by secret file", func(t *testing.T) {
		requireContains(t, s,
			"ssh-privatekey", // SSH auth path
			"password",       // basic-auth path
			"ssh-key-id",     // AWS CodeCommit SSH key id
		)
	})

	t.Run("ssh private key validation", func(t *testing.T) {
		requireContains(t, s, "BEGIN.*PRIVATE KEY", "ssh-keygen")
	})

	t.Run("https to ssh rewrite for non-codecommit providers", func(t *testing.T) {
		// The generic sed rewrite is what makes a *new* provider work over
		// https-rewritten-to-ssh. Keep this assertion host-agnostic.
		requireRegexp(t, regexp.MustCompile(`git@\\1:\\2\.git`), s, "https repo URL is rewritten to git@host:path.git")
	})

	t.Run("codecommit ssh key-id injection", func(t *testing.T) {
		requireContains(t, s, "git-codecommit", "${SSH_KEY_ID}@")
	})

	t.Run("basic-auth supplies credentials via askpass", func(t *testing.T) {
		requireContains(t, s,
			"export GIT_SECRET_PATH",
			"chmod 700 /tmp/git-askpass.sh",
			"export GIT_ASKPASS=/tmp/git-askpass.sh",
			"export GIT_TERMINAL_PROMPT=0",
		)
		requireNotContains(t, s, "USERNAME_ENCODED",
			"basic auth must not build a credential-bearing clone URL")
		requireNotContains(t, s, "PASSWORD_ENCODED",
			"basic auth must not build a credential-bearing clone URL")
		requireNotContains(t, s, "credential.helper",
			"basic auth must not configure a git credential helper")
	})

	t.Run("checkout by branch and by commit", func(t *testing.T) {
		requireContains(t, s,
			"git clone --no-checkout --depth 1",  // commit path
			"git clone --single-branch --branch", // branch path
			"git-revision.txt",
		)
	})

	t.Run("validation guards", func(t *testing.T) {
		requireContains(t, s,
			"Git repository URL is required",
			"Either a branch or commit must be specified",
		)
	})
}

func TestCheckoutSource_SecretWiring(t *testing.T) {
	requireEqualContract(t, mountPath(t, "checkout-source.yaml", "git-secret"), "/etc/secrets/git-secret",
		"script reads $GIT_SECRET_PATH=/etc/secrets/git-secret")
	requireEqualContract(t, mountPath(t, "checkout-source.yaml", "workspace"), "/mnt/vol",
		"checkout-source workspace volume must be mounted at /mnt/vol")

	found, optional := secretVolumeOptional(t, "checkout-source.yaml", "git-secret")
	requireTrueContract(t, found, "checkout-source must define a git-secret volume")
	requireTrueContract(t, optional, "git-secret must be optional so public repos work without it")
}

// --- build templates: shared contract (scenarios 7-11) ---

func TestBuildTemplates_SharedContract(t *testing.T) {
	for _, file := range buildTemplates {
		t.Run(file, func(t *testing.T) {
			s := scriptForTemplate(t, file, "build-image")
			env := envForTemplate(t, file, "build-image")
			// Output handoff to publish-image.
			requireContains(t, s, "/mnt/vol/app-image.tar")
			// Path validation guard.
			requireContains(t, s, "exit 1")
			requireContains(t, s, "readlink -f", "resolves outside the repository")
			// build-env JSON -> --env flags, with empty/[] skipped.
			requireContains(t, s, "BUILD_ENV_JSON", `!= "[]"`, "--env")
			requireEnvContains(t, env, "BUILD_ENV_JSON", "build-env",
				"build templates must receive build-env through container env, not raw shell interpolation")
			requireEnvContains(t, env, "IMAGE_NAME", "image-name",
				"build templates must receive image-name through container env")
			requireEnvContains(t, env, "IMAGE_TAG", "image-tag",
				"build templates must receive image-tag through container env")
			requireEnvContains(t, env, "GIT_REVISION", "git-revision",
				"build templates must receive git-revision through container env")
		})
	}
}

func TestContainerfileBuild_Specifics(t *testing.T) {
	s := scriptForTemplate(t, "containerfile-build.yaml", "build-image")
	env := envForTemplate(t, "containerfile-build.yaml", "build-image")
	requireContains(t, s,
		"podman build",
		"DOCKERFILE_PATH",
		"DOCKER_CONTEXT",
		"--build-arg", // containerfile additionally handles build-args
		"podman save -o /mnt/vol/app-image.tar",
	)
	requireEnvContains(t, env, "DOCKERFILE_PATH", "dockerfile-path",
		"containerfile build must receive dockerfile-path through container env")
	requireEnvContains(t, env, "DOCKER_CONTEXT", "docker-context",
		"containerfile build must receive docker-context through container env")
	requireEnvContains(t, env, "BUILD_ARGS_JSON", "build-args",
		"containerfile build must receive build-args through container env")
	// The guard resolves the path with readlink -f, but podman cleans its
	// arguments lexically; the same canonical value must be validated and passed.
	requireContains(t, s,
		`DOCKERFILE_ABS=$(readlink -f`,
		`CONTEXT_ABS=$(readlink -f`,
		`podman build -t "$IMAGE" -f "$DOCKERFILE_ABS"`,
		`-- "$CONTEXT_ABS"`,
	)
	requireNotContains(t, s, `-f "$WORKDIR/$DOCKERFILE_PATH" "$@"`,
		"podman must not receive the unresolved dockerfile path it would clean lexically")
	requireNotContains(t, s, `"$@" -- "$WORKDIR/$DOCKER_CONTEXT"`,
		"podman must not receive the unresolved context it would clean lexically")
}

func TestBuildpackTemplates_Specifics(t *testing.T) {
	for _, file := range buildpackTemplates {
		t.Run(file, func(t *testing.T) {
			s := scriptForTemplate(t, file, "build-image")
			env := envForTemplate(t, file, "build-image")
			requireContains(t, s,
				"pack build",
				"--builder",
				"--run-image",
				"--pull-policy always",
				"--docker-host inherit",
				// pack otherwise creates its own bridge network, whose DNS (aardvark-dns)
				// fails to start on nodes that are out of inotify instances.
				"--network host",
				"APP_PATH",
			)
			requireEnvContains(t, env, "APP_PATH", "app-path",
				"buildpack templates must receive app-path through container env")
			// Supply-chain: builder/run images pinned by digest, not a tag.
			requireContains(t, s, "@sha256:")
			// Rootless podman service is started and waited on.
			requireContains(t, s,
				"podman system service",
				"RemoteSocket.Exists",
				"podman image exists",
			)
			// The guard resolves the path with readlink -f, but pack cleans
			// --path lexically; the same canonical value must be validated and passed.
			requireContains(t, s,
				`APP_PATH_ABS=$(readlink -f`,
				`--path "$APP_PATH_ABS"`,
			)
			requireNotContains(t, s, `--path "$WORKDIR/$APP_PATH"`,
				"pack must not receive the unresolved app path it would clean lexically")
		})
	}
}

// --- publish-image: cloud vs k3d (scenarios 12-14) ---

func TestPublishImage_Cloud(t *testing.T) {
	s := scriptForTemplate(t, "publish-image.yaml", "publish-image")
	requireContains(t, s,
		`"$REGISTRY_ENDPOINT/$SRC_IMAGE"`,
		"registry-endpoint is empty", // empty-endpoint guard
		"--tls-verify=true",
		"podman load -i /mnt/vol/app-image.tar",
		"podman tag",
		"/tmp/image.txt",
		"Built image tar not found", // missing-tar guard
		"--authfile",                // auth branch
	)
	requireNotContains(t, s, "ttl.sh",
		"publish-image must read the registry from the registry-endpoint parameter, not hardcode it")

	env := envForTemplate(t, "publish-image.yaml", "publish-image")
	found := false
	for _, e := range env {
		if e.Name == "REGISTRY_ENDPOINT" {
			found = true
			requireEqualContract(t, e.Value, "{{workflow.parameters.registry-endpoint}}",
				"publish-image must read REGISTRY_ENDPOINT from the registry-endpoint workflow parameter")
		}
	}
	if !found {
		t.Fatal("publish-image must set REGISTRY_ENDPOINT from the registry-endpoint workflow parameter")
	}
}

func TestPublishImage_K3d(t *testing.T) {
	s := scriptForTemplate(t, "publish-image-k3d.yaml", "publish-image")
	requireContains(t, s,
		"host.k3d.internal:10082",
		"--tls-verify=false",
		"--authfile",
		"podman load -i /mnt/vol/app-image.tar",
		"/tmp/image.txt",
	)
	requireNotContains(t, s, "--tls-verify=true",
		"k3d publish-image variant must not use TLS verification for the local registry")
}

func TestPublishImage_SecretWiring(t *testing.T) {
	for _, file := range []string{"publish-image.yaml", "publish-image-k3d.yaml"} {
		t.Run(file, func(t *testing.T) {
			requireEqualContract(t, mountPath(t, file, "registry-push-secret"), "/etc/secrets/registry-push-secret",
				"publish-image registry-push-secret volume must mount at /etc/secrets/registry-push-secret")
			found, optional := secretVolumeOptional(t, file, "registry-push-secret")
			requireTrueContract(t, found, "publish-image must define a registry-push-secret volume")
			requireTrueContract(t, optional, "registry-push-secret must be optional for anonymous push")
		})
	}
}

// --- generate-workload: shared + variant contract (scenarios 15-20) ---

func TestGenerateWorkload_SharedContract(t *testing.T) {
	for _, file := range []string{"generate-workload.yaml", "generate-workload-k3d.yaml"} {
		t.Run(file, func(t *testing.T) {
			s := scriptForTemplate(t, file, "generate-workload-cr")
			requireContains(t, s,
				"occ workload create",
				"WORKLOAD_FROM_SOURCE",          // source vs auto-generated branch
				"del(.apiVersion)",              // YAML->JSON strip
				"del(.kind)",                    //
				"grant_type=client_credentials", // OAuth
				"access_token",
				`RESPONSE=$(curl`,
				`-X POST "${API_URL}/api/v1/namespaces/${NAMESPACE_NAME}/workloads"`,
				`-d @"${WORKLOAD_JSON}"`,
				"-eq 409",                 // conflict handling
				".spec.container.image",   // image-only merge on auto-generated
				"openchoreo.dev/workload", // WorkflowRun annotation
				"workload-from-source",
				"readlink -f",
				"resolves outside the repository",
				`DESCRIPTOR_PATH="$(readlink -f`,
			)
		})
	}
}

// TestGenerateWorkload_SourceProvenance guards the WorkloadSource wiring: the
// occ invocation must forward the resolved commit metadata so
// commit/commitAuthoredAt land on the Workload without any manual flags.
func TestGenerateWorkload_SourceProvenance(t *testing.T) {
	for _, file := range []string{"generate-workload.yaml", "generate-workload-k3d.yaml"} {
		t.Run(file, func(t *testing.T) {
			for _, name := range []string{"source-commit", "source-branch", "source-repository", "source-authored-at"} {
				requireEqualContract(t, inputParamDefault(t, file, name), "",
					"generate-workload-cr must expose "+name+" as an optional input parameter")
			}

			env := envForTemplate(t, file, "generate-workload-cr")
			requireEnvContains(t, env, "SOURCE_COMMIT", "source-commit",
				"generate-workload-cr must receive source-commit through container env")
			requireEnvContains(t, env, "SOURCE_BRANCH", "source-branch",
				"generate-workload-cr must receive source-branch through container env")
			requireEnvContains(t, env, "SOURCE_REPOSITORY", "source-repository",
				"generate-workload-cr must receive source-repository through container env")
			requireEnvContains(t, env, "SOURCE_AUTHORED_AT", "source-authored-at",
				"generate-workload-cr must receive source-authored-at through container env")

			s := scriptForTemplate(t, file, "generate-workload-cr")
			requireContains(t, s,
				`--source-commit "${SOURCE_COMMIT}"`,
				`--source-branch "${SOURCE_BRANCH}"`,
				`--source-repository "${SOURCE_REPOSITORY}"`,
				`--source-authored-at "${SOURCE_AUTHORED_AT}"`,
			)
			// Both the source-descriptor and default-generated occ invocations must
			// forward every provenance flag, not just one invocation and not just the
			// commit: dropping any one of the four silently degrades Lead Time.
			for _, flag := range []string{
				`--source-commit "${SOURCE_COMMIT}"`,
				`--source-branch "${SOURCE_BRANCH}"`,
				`--source-repository "${SOURCE_REPOSITORY}"`,
				`--source-authored-at "${SOURCE_AUTHORED_AT}"`,
			} {
				requireEqualContract(t, strings.Count(s, flag), 2,
					"both occ workload create invocations (source-descriptor and default) must forward "+flag)
			}

			// The 409 path merges into an existing Workload; provenance must travel with
			// the image or the previous build's commit stays attached to the new one.
			requireContains(t, s,
				`NEW_SOURCE=$(jq -c '.spec.source // null' "${WORKLOAD_JSON}")`,
				`.spec.source = $src`,
			)
		})
	}
}

func TestGenerateWorkload_Cloud(t *testing.T) {
	// The oauth URL lives in the parameter defaults, not the script body.
	requireEqualContract(t, inputParamDefault(t, "generate-workload.yaml", "oauth-token-url"),
		"https://host.k3d.internal:8080/oauth2/token",
		"cloud variant talks to oauth over https")

	s := scriptForTemplate(t, "generate-workload.yaml", "generate-workload-cr")
	requireContains(t, s, "curl -sk")
	requireNotContains(t, s, `-H "Host: ${OAUTH_HOST}"`,
		"cloud variant does not use host-header routing")
}

func TestGenerateWorkload_K3d(t *testing.T) {
	requireEqualContract(t, inputParamDefault(t, "generate-workload-k3d.yaml", "oauth-token-url"),
		"http://host.k3d.internal:8080/oauth2/token",
		"k3d variant talks to oauth over http (TLS terminates at ingress)")

	s := scriptForTemplate(t, "generate-workload-k3d.yaml", "generate-workload-cr")
	requireContains(t, s,
		`-H "Host: ${OAUTH_HOST}"`,
		`-H "Host: ${API_HOST}"`,
		"curl -s ", // TLS-valid ingress, no -k
	)
	requireNotContains(t, s, "curl -sk", "k3d variant must not use -k")
}

// The e2e copies of generate-workload must forward a build's release line to occ, so a line's build
// publishes the line's Workload rather than the main line's.
func TestE2EGenerateWorkload_ForwardsReleaseLine(t *testing.T) {
	for _, path := range []string{
		"../e2e/k3d/workflow-templates/generate-workload-e2e.yaml",
		"../e2e/k3d/multi-cluster/workflow-templates/generate-workload-e2e-mc.yaml",
	} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("reading %s: %v", path, err)
			}
			text := string(data)
			for _, want := range []string{
				"- name: release-line",
				"value: '{{inputs.parameters.release-line}}'",
			} {
				if !strings.Contains(text, want) {
					t.Errorf("%s: missing %q", path, want)
				}
			}
			if got := strings.Count(text, `${RELEASE_LINE:+--release-line "${RELEASE_LINE}"}`); got != 2 {
				t.Errorf("%s: both occ workload create calls must pass --release-line, found %d", path, got)
			}
		})
	}
}

// TestE2EGenerateWorkload_PathContainment guards the e2e generate-workload
// copies: they carry metadata.name "generate-workload" (shadowing the shipped
// template in e2e clusters) and bind-mount the descriptor directory read-write
// into the occ container, so they must keep the same containment checks.
func TestE2EGenerateWorkload_PathContainment(t *testing.T) {
	for _, tc := range []struct{ dir, file string }{
		{"../../test/e2e/k3d/workflow-templates", "generate-workload-e2e.yaml"},
		{"../../test/e2e/k3d/multi-cluster/workflow-templates", "generate-workload-e2e-mc.yaml"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			s := scriptForTemplateFromDir(t, tc.dir, tc.file, "generate-workload-cr")
			requireContains(t, s,
				"readlink -f",
				"resolves outside the repository",
				`DESCRIPTOR_PATH="$(readlink -f`,
			)
		})
	}
}
