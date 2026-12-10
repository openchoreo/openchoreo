// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package helm

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"gopkg.in/yaml.v3"
)

// renderBackstagePortalConfig renders the Backstage ci-config ConfigMap and the
// backstage container's env, for the openchoreo-token provider checks.
func renderBackstagePortalConfig(t *testing.T, extraArgs ...string) (map[string]any, map[string]string) {
	t.Helper()

	args := append([]string{
		"--show-only", "templates/backstage/configmap-ci.yaml",
		"--show-only", "templates/backstage/deployment.yaml",
	}, backstageGuardOverrides...)
	rendered := renderControlPlane(t, append(args, extraArgs...)...)

	var appConfig map[string]any
	env := map[string]string{}
	dec := yaml.NewDecoder(strings.NewReader(rendered))
	for {
		var doc struct {
			Kind string            `yaml:"kind"`
			Data map[string]string `yaml:"data"`
			Spec struct {
				Template struct {
					Spec struct {
						Containers []struct {
							Name string `yaml:"name"`
							Env  []struct {
								Name  string `yaml:"name"`
								Value string `yaml:"value"`
							} `yaml:"env"`
						} `yaml:"containers"`
					} `yaml:"spec"`
				} `yaml:"template"`
			} `yaml:"spec"`
		}
		if err := dec.Decode(&doc); err != nil {
			break
		}
		switch doc.Kind {
		case "ConfigMap":
			if err := yaml.Unmarshal([]byte(doc.Data["app-config.ci.yaml"]), &appConfig); err != nil {
				t.Fatalf("failed to parse app-config.ci.yaml: %v", err)
			}
		case "Deployment":
			for _, c := range doc.Spec.Template.Spec.Containers {
				if c.Name != "backstage" {
					continue
				}
				for _, e := range c.Env {
					env[e.Name] = e.Value
				}
			}
		}
	}
	if appConfig == nil {
		t.Fatalf("the render has no app-config.ci.yaml:\n%s", rendered)
	}
	return appConfig, env
}

// authProviders returns auth.providers from a parsed app-config, or nil.
func authProviders(appConfig map[string]any) map[string]any {
	auth, _ := appConfig["auth"].(map[string]any)
	providers, _ := auth["providers"].(map[string]any)
	return providers
}

// TestBackstage_MCPIdPLoginByDefault pins that a secured install configures the
// openchoreo-token provider from security.oidc, so MCP clients can call the
// portal MCP actions with the IdP token.
func TestBackstage_MCPIdPLoginByDefault(t *testing.T) {
	appConfig, env := renderBackstagePortalConfig(t,
		"--set", "security.oidc.jwksUrl=https://idp.example.com/oauth2/jwks",
		"--set", "security.oidc.userinfoUrl=https://idp.example.com/oauth2/userinfo",
	)

	want := map[string]any{
		"issuer":      "${OPENCHOREO_TOKEN_ISSUER}",
		"jwksUrl":     "${OPENCHOREO_TOKEN_JWKS_URL}",
		"userinfoUrl": "${OPENCHOREO_TOKEN_USERINFO_URL}",
	}
	if diff := cmp.Diff(want, authProviders(appConfig)["openchoreo-token"]); diff != "" {
		t.Errorf("openchoreo-token provider mismatch (-want +got):\n%s", diff)
	}

	wantEnv := map[string]string{
		"OPENCHOREO_TOKEN_ISSUER":       "https://idp.example.com",
		"OPENCHOREO_TOKEN_JWKS_URL":     "https://idp.example.com/oauth2/jwks",
		"OPENCHOREO_TOKEN_USERINFO_URL": "https://idp.example.com/oauth2/userinfo",
	}
	for name, value := range wantEnv {
		if env[name] != value {
			t.Errorf("env %s = %q, want %q", name, env[name], value)
		}
	}
}

// TestBackstage_MCPIdPLoginOff pins that the provider and its env vars are left
// out when the flag or security is off.
func TestBackstage_MCPIdPLoginOff(t *testing.T) {
	cases := map[string][]string{
		"flag off":     {"--set", "backstage.auth.mcpIdpLogin.enabled=false"},
		"security off": {"--set", "security.enabled=false"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			appConfig, env := renderBackstagePortalConfig(t, args...)
			if _, ok := authProviders(appConfig)["openchoreo-token"]; ok {
				t.Errorf("openchoreo-token provider rendered: %v", appConfig["auth"])
			}
			for _, n := range []string{"OPENCHOREO_TOKEN_ISSUER", "OPENCHOREO_TOKEN_JWKS_URL", "OPENCHOREO_TOKEN_USERINFO_URL"} {
				if _, ok := env[n]; ok {
					t.Errorf("env %s rendered", n)
				}
			}
		})
	}
}

// TestBackstage_MCPIdPLoginWithGitHubOAuth pins that the provider and the
// GitHub OAuth provider share one auth.providers map, and that audiences are
// passed through.
func TestBackstage_MCPIdPLoginWithGitHubOAuth(t *testing.T) {
	appConfig, _ := renderBackstagePortalConfig(t,
		"--set", "backstage.externalCI.githubActions.oauth.clientId=github-client",
		"--set", "backstage.auth.mcpIdpLogin.audiences={portal-mcp}",
	)

	providers := authProviders(appConfig)
	if _, ok := providers["github"]; !ok {
		t.Errorf("github provider missing: %v", providers)
	}
	token, _ := providers["openchoreo-token"].(map[string]any)
	if diff := cmp.Diff([]any{"portal-mcp"}, token["audiences"]); diff != "" {
		t.Errorf("audiences mismatch (-want +got):\n%s", diff)
	}
}
