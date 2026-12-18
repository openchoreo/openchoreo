// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package helm

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"gopkg.in/yaml.v3"
)

// backstageGuardOverrides clear the chart's placeholder-domain and
// required-value guards with Backstage enabled, so its Deployment renders.
var backstageGuardOverrides = []string{
	"--set", "openchoreoApi.http.hostnames[0]=api.example.com",
	"--set", "gateway.tls.hostname=example.com",
	"--set", "security.oidc.issuer=https://idp.example.com",
	"--set", "backstage.http.hostnames[0]=portal.example.com",
	"--set", "backstage.baseUrl=https://portal.example.com",
	"--set", "backstage.secretName=backstage-secrets",
}

// renderedProbe is the part of a rendered container probe these tests check.
type renderedProbe struct {
	HTTPGet struct {
		Path string `yaml:"path"`
		Port string `yaml:"port"`
	} `yaml:"httpGet"`
	InitialDelaySeconds int `yaml:"initialDelaySeconds"`
	PeriodSeconds       int `yaml:"periodSeconds"`
	TimeoutSeconds      int `yaml:"timeoutSeconds"`
	FailureThreshold    int `yaml:"failureThreshold"`
}

// renderedContainer is the part of a rendered container these tests check.
type renderedContainer struct {
	Name           string         `yaml:"name"`
	StartupProbe   *renderedProbe `yaml:"startupProbe"`
	LivenessProbe  *renderedProbe `yaml:"livenessProbe"`
	ReadinessProbe *renderedProbe `yaml:"readinessProbe"`
}

// renderBackstageContainer renders the Backstage Deployment and returns its
// backstage container. extraArgs are appended to the helm invocation. The test
// is skipped when helm is not installed.
func renderBackstageContainer(t *testing.T, extraArgs ...string) renderedContainer {
	t.Helper()

	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed; skipping the rendered Backstage Deployment check")
	}

	args := append([]string{
		"template", "openchoreo", controlPlaneChart,
		"--namespace", "openchoreo-control-plane",
		"--show-only", "templates/backstage/deployment.yaml",
	}, backstageGuardOverrides...)
	args = append(args, extraArgs...)

	var stderr bytes.Buffer
	cmd := exec.CommandContext(t.Context(), helm, args...)
	cmd.Stderr = &stderr
	rendered, err := cmd.Output()
	if err != nil {
		t.Fatalf("failed to render %s: %v\n%s", controlPlaneChart, err, stderr.String())
	}

	var deployment struct {
		Spec struct {
			Template struct {
				Spec struct {
					Containers []renderedContainer `yaml:"containers"`
				} `yaml:"spec"`
			} `yaml:"template"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(rendered, &deployment); err != nil {
		t.Fatalf("failed to parse the rendered Deployment: %v\n%s", err, rendered)
	}
	for _, c := range deployment.Spec.Template.Spec.Containers {
		if c.Name == "backstage" {
			return c
		}
	}
	t.Fatalf("the rendered Deployment has no backstage container:\n%s", rendered)
	return renderedContainer{}
}

// TestBackstageDeployment_StartupProbeByDefault pins the startup probe that
// keeps the liveness probe from restarting Backstage while it is still
// loading its plugins on a slow machine (#5126).
func TestBackstageDeployment_StartupProbeByDefault(t *testing.T) {
	c := renderBackstageContainer(t)

	if c.StartupProbe == nil {
		t.Fatal("the Backstage container must have a startup probe by default")
	}
	want := renderedProbe{PeriodSeconds: 10, TimeoutSeconds: 10, FailureThreshold: 30}
	want.HTTPGet.Path = backstageReadinessPath
	want.HTTPGet.Port = "http"
	if diff := cmp.Diff(want, *c.StartupProbe); diff != "" {
		t.Errorf("unexpected default startup probe (-want +got):\n%s", diff)
	}
	if c.LivenessProbe == nil || c.ReadinessProbe == nil {
		t.Error("the liveness and readiness probes must still be rendered")
	}
}

// TestBackstageDeployment_StartupProbeOverrides checks that every startup
// probe value reaches the Deployment.
func TestBackstageDeployment_StartupProbeOverrides(t *testing.T) {
	c := renderBackstageContainer(t,
		"--set", "backstage.startupProbe.periodSeconds=5",
		"--set", "backstage.startupProbe.timeoutSeconds=3",
		"--set", "backstage.startupProbe.failureThreshold=60",
	)

	if c.StartupProbe == nil {
		t.Fatal("the Backstage container must have a startup probe")
	}
	got := []int{c.StartupProbe.PeriodSeconds, c.StartupProbe.TimeoutSeconds, c.StartupProbe.FailureThreshold}
	if diff := cmp.Diff([]int{5, 3, 60}, got); diff != "" {
		t.Errorf("startup probe period, timeout and failure threshold (-want +got):\n%s", diff)
	}
}

// TestBackstageDeployment_StartupProbeDisabled checks that the startup probe
// can be turned off, leaving the liveness and readiness probes in place.
func TestBackstageDeployment_StartupProbeDisabled(t *testing.T) {
	c := renderBackstageContainer(t, "--set", "backstage.startupProbe.enabled=false")

	if c.StartupProbe != nil {
		t.Errorf("backstage.startupProbe.enabled=false must not render a startup probe, got %+v", *c.StartupProbe)
	}
	if c.LivenessProbe == nil || c.ReadinessProbe == nil {
		t.Error("the liveness and readiness probes must still be rendered")
	}
}

// TestBackstageDeployment_StartupProbeNull checks that clearing the whole
// startupProbe object with null renders the Deployment without the probe
// instead of failing on a nil value.
func TestBackstageDeployment_StartupProbeNull(t *testing.T) {
	c := renderBackstageContainer(t, "--set", "backstage.startupProbe=null")

	if c.StartupProbe != nil {
		t.Errorf("backstage.startupProbe=null must not render a startup probe, got %+v", *c.StartupProbe)
	}
	if c.LivenessProbe == nil || c.ReadinessProbe == nil {
		t.Error("the liveness and readiness probes must still be rendered")
	}
}

// TestControlPlaneChart_AuthRedirectUrlsAndAuthServerBaseUrlAreRendered pins
// that backstage.auth.redirectUrls and security.authServerBaseUrl cannot be
// set and silently dropped (#5736). Either outcome below is acceptable: the
// chart wires the value into some rendered manifest, or the schema rejects
// the now-removed key outright by name. What it must not do is accept the
// setting and render as if nothing had been set — that is the bug. The two
// tests that follow pin the chosen fix (removal) precisely; this one is kept
// because it is the test that first reproduced the bug.
func TestControlPlaneChart_AuthRedirectUrlsAndAuthServerBaseUrlAreRendered(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed; skipping the rendered auth settings check")
	}

	const redirectMarker = "http://redirect-marker.example"
	const authServerMarker = "http://authserver-marker.example"

	args := append([]string{
		"template", "openchoreo", controlPlaneChart,
		"--namespace", "openchoreo-control-plane",
		"--set", "backstage.auth.redirectUrls[0]=" + redirectMarker,
		"--set", "security.authServerBaseUrl=" + authServerMarker,
	}, backstageGuardOverrides...)

	cmd := exec.CommandContext(t.Context(), helm, args...)
	rendered, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(rendered), "redirectUrls") || strings.Contains(string(rendered), "authServerBaseUrl") {
			// The schema now rejects the removed key by name instead of
			// silently accepting and dropping it, which is the fix for #5736.
			return
		}
		t.Fatalf("failed to render %s: %v\n%s", controlPlaneChart, err, rendered)
	}

	if !bytes.Contains(rendered, []byte(redirectMarker)) {
		t.Errorf("backstage.auth.redirectUrls=[%s] must reach some rendered manifest, "+
			"but %s does not appear anywhere in the rendered output", redirectMarker, redirectMarker)
	}
	if !bytes.Contains(rendered, []byte(authServerMarker)) {
		t.Errorf("security.authServerBaseUrl=%s must reach some rendered manifest, "+
			"but %s does not appear anywhere in the rendered output", authServerMarker, authServerMarker)
	}
}

// TestBackstageValues_NoAuthRedirectUrlsKey pins the removal of a value no
// template ever read. The docs told operators to set
// backstage.auth.redirectUrls when wiring up an identity provider, but
// nothing under install/helm/openchoreo-control-plane/templates consumed it
// (#5736); the redirect URI Backstage actually sends is derived from
// backstage.baseUrl instead. Re-adding the key without a consumer would again
// accept it and silently drop it.
func TestBackstageValues_NoAuthRedirectUrlsKey(t *testing.T) {
	raw, err := os.ReadFile(helmValuesPath)
	if err != nil {
		t.Fatalf("failed to read %s: %v", helmValuesPath, err)
	}

	var values struct {
		Backstage struct {
			Auth map[string]any `yaml:"auth"`
		} `yaml:"backstage"`
	}
	if err := yaml.Unmarshal(raw, &values); err != nil {
		t.Fatalf("failed to parse %s: %v", helmValuesPath, err)
	}

	if _, found := values.Backstage.Auth["redirectUrls"]; found {
		t.Errorf("%s must not carry backstage.auth.redirectUrls; no template reads it", helmValuesPath)
	}
}

// TestBackstageSchema_RejectsAuthRedirectUrls pins the schema side of the
// same removal: with the values-side key gone, backstage.auth's
// additionalProperties: false must reject an operator who still sets it,
// rather than accepting and silently dropping it as before.
func TestBackstageSchema_RejectsAuthRedirectUrls(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed; skipping the schema check")
	}

	args := append([]string{
		"template", "openchoreo", controlPlaneChart,
		"--namespace", "openchoreo-control-plane",
		"--set", "backstage.auth.redirectUrls[0]=http://redirect-marker.example",
	}, backstageGuardOverrides...)

	out, err := exec.CommandContext(t.Context(), helm, args...).CombinedOutput()
	if err == nil {
		t.Fatalf("backstage.auth.redirectUrls must be rejected by the schema, got a successful render:\n%s", out)
	}
	if !strings.Contains(string(out), "redirectUrls") {
		t.Errorf("the rejection must name redirectUrls, got:\n%s", out)
	}
}

// TestBackstageSchema_StartupProbeFitsInt32 checks that the schema rejects
// startup probe values Kubernetes cannot store (probe fields are int32), so
// they fail at render time instead of when the Deployment is applied.
func TestBackstageSchema_StartupProbeFitsInt32(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed; skipping the startup probe schema check")
	}

	for _, field := range []string{"periodSeconds", "timeoutSeconds", "failureThreshold"} {
		t.Run(field, func(t *testing.T) {
			args := append([]string{
				"template", "openchoreo", controlPlaneChart,
				"--namespace", "openchoreo-control-plane",
				"--show-only", "templates/backstage/deployment.yaml",
			}, backstageGuardOverrides...)

			ok := exec.CommandContext(t.Context(), helm,
				append(args, "--set", "backstage.startupProbe."+field+"=2147483647")...)
			if out, err := ok.CombinedOutput(); err != nil {
				t.Fatalf("%s=2147483647 must be accepted: %v\n%s", field, err, out)
			}

			tooBig := exec.CommandContext(t.Context(), helm,
				append(args, "--set", "backstage.startupProbe."+field+"=2147483648")...)
			out, err := tooBig.CombinedOutput()
			if err == nil {
				t.Fatalf("%s=2147483648 must be rejected by the schema, got:\n%s", field, out)
			}
			if !bytes.Contains(out, []byte("maximum")) {
				t.Errorf("%s=2147483648 must fail on the schema maximum, got:\n%s", field, out)
			}
		})
	}
}

// Backstage backend health endpoints, served by @backstage/backend-defaults.
const (
	backstageLivenessPath  = "/.backstage/health/v1/liveness"
	backstageReadinessPath = "/.backstage/health/v1/readiness"
)

// healthProbe returns a probe on the given Backstage health endpoint.
func healthProbe(path string, initialDelay, period, timeout, failureThreshold int) renderedProbe {
	p := renderedProbe{
		InitialDelaySeconds: initialDelay,
		PeriodSeconds:       period,
		TimeoutSeconds:      timeout,
		FailureThreshold:    failureThreshold,
	}
	p.HTTPGet.Path = path
	p.HTTPGet.Port = "http"
	return p
}

// TestBackstageDeployment_LivenessReadinessProbesByDefault pins the default
// liveness and readiness probes to the values the chart rendered before they
// were configurable (timeoutSeconds and failureThreshold were the Kubernetes
// defaults), so existing installs keep the same Deployment.
func TestBackstageDeployment_LivenessReadinessProbesByDefault(t *testing.T) {
	c := renderBackstageContainer(t)

	if c.LivenessProbe == nil || c.ReadinessProbe == nil {
		t.Fatal("the Backstage container must have liveness and readiness probes by default")
	}
	if diff := cmp.Diff(healthProbe(backstageLivenessPath, 30, 10, 1, 3), *c.LivenessProbe); diff != "" {
		t.Errorf("unexpected default liveness probe (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(healthProbe(backstageReadinessPath, 10, 5, 1, 3), *c.ReadinessProbe); diff != "" {
		t.Errorf("unexpected default readiness probe (-want +got):\n%s", diff)
	}
}

// TestBackstageDeployment_LivenessReadinessProbeOverrides checks that every
// liveness and readiness probe value reaches the Deployment.
func TestBackstageDeployment_LivenessReadinessProbeOverrides(t *testing.T) {
	c := renderBackstageContainer(t,
		"--set", "backstage.livenessProbe.initialDelaySeconds=0",
		"--set", "backstage.livenessProbe.periodSeconds=20",
		"--set", "backstage.livenessProbe.timeoutSeconds=5",
		"--set", "backstage.livenessProbe.failureThreshold=6",
		"--set", "backstage.readinessProbe.initialDelaySeconds=15",
		"--set", "backstage.readinessProbe.periodSeconds=10",
		"--set", "backstage.readinessProbe.timeoutSeconds=5",
		"--set", "backstage.readinessProbe.failureThreshold=10",
	)

	if c.LivenessProbe == nil || c.ReadinessProbe == nil {
		t.Fatal("the Backstage container must have liveness and readiness probes")
	}
	if diff := cmp.Diff(healthProbe(backstageLivenessPath, 0, 20, 5, 6), *c.LivenessProbe); diff != "" {
		t.Errorf("unexpected liveness probe (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(healthProbe(backstageReadinessPath, 15, 10, 5, 10), *c.ReadinessProbe); diff != "" {
		t.Errorf("unexpected readiness probe (-want +got):\n%s", diff)
	}
}

// TestBackstageDeployment_LivenessReadinessProbeNull checks that clearing the
// whole livenessProbe or readinessProbe object with null renders the
// Deployment without that probe instead of failing on a nil value, and leaves
// the other probes in place.
func TestBackstageDeployment_LivenessReadinessProbeNull(t *testing.T) {
	t.Run("livenessProbe", func(t *testing.T) {
		c := renderBackstageContainer(t, "--set", "backstage.livenessProbe=null")

		if c.LivenessProbe != nil {
			t.Errorf("backstage.livenessProbe=null must not render a liveness probe, got %+v", *c.LivenessProbe)
		}
		if c.StartupProbe == nil || c.ReadinessProbe == nil {
			t.Error("the startup and readiness probes must still be rendered")
		}
	})

	t.Run("readinessProbe", func(t *testing.T) {
		c := renderBackstageContainer(t, "--set", "backstage.readinessProbe=null")

		if c.ReadinessProbe != nil {
			t.Errorf("backstage.readinessProbe=null must not render a readiness probe, got %+v", *c.ReadinessProbe)
		}
		if c.StartupProbe == nil || c.LivenessProbe == nil {
			t.Error("the startup and liveness probes must still be rendered")
		}
	})
}

// TestBackstageSchema_LivenessReadinessProbesFitInt32 checks that the schema
// rejects liveness and readiness probe values Kubernetes cannot store (probe
// fields are int32), so they fail at render time instead of when the
// Deployment is applied.
func TestBackstageSchema_LivenessReadinessProbesFitInt32(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed; skipping the liveness and readiness probe schema check")
	}

	for _, probe := range []string{"livenessProbe", "readinessProbe"} {
		for _, field := range []string{"initialDelaySeconds", "periodSeconds", "timeoutSeconds", "failureThreshold"} {
			t.Run(probe+"."+field, func(t *testing.T) {
				args := append([]string{
					"template", "openchoreo", controlPlaneChart,
					"--namespace", "openchoreo-control-plane",
					"--show-only", "templates/backstage/deployment.yaml",
				}, backstageGuardOverrides...)
				key := "backstage." + probe + "." + field

				ok := exec.CommandContext(t.Context(), helm,
					append(args, "--set", key+"=2147483647")...)
				if out, err := ok.CombinedOutput(); err != nil {
					t.Fatalf("%s=2147483647 must be accepted: %v\n%s", key, err, out)
				}

				tooBig := exec.CommandContext(t.Context(), helm,
					append(args, "--set", key+"=2147483648")...)
				out, err := tooBig.CombinedOutput()
				if err == nil {
					t.Fatalf("%s=2147483648 must be rejected by the schema, got:\n%s", key, out)
				}
				if !bytes.Contains(out, []byte("maximum")) {
					t.Errorf("%s=2147483648 must fail on the schema maximum, got:\n%s", key, out)
				}
			})
		}
	}
}
