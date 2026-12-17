// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package helm

import (
	"bytes"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// renderControllerManagerArgs renders the controller-manager Deployment and
// returns the args of its manager container. extraArgs are appended to the helm
// invocation. The test is skipped when helm is not installed.
func renderControllerManagerArgs(t *testing.T, extraArgs ...string) []string {
	t.Helper()

	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed; skipping the rendered controller-manager Deployment check")
	}

	args := append([]string{
		"template", "openchoreo", controlPlaneChart,
		"--namespace", "openchoreo-control-plane",
		"--show-only", "templates/controller-manager/deployment.yaml",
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
					Containers []struct {
						Name string   `yaml:"name"`
						Args []string `yaml:"args"`
					} `yaml:"containers"`
				} `yaml:"spec"`
			} `yaml:"template"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(rendered, &deployment); err != nil {
		t.Fatalf("failed to parse the rendered Deployment: %v\n%s", err, rendered)
	}
	for _, c := range deployment.Spec.Template.Spec.Containers {
		if c.Name == "manager" {
			return c.Args
		}
	}
	t.Fatalf("the rendered Deployment has no manager container:\n%s", rendered)
	return nil
}

// revisionHistoryLimits are the chart values for the two revision history
// limits and the controller flags they are passed as.
var revisionHistoryLimits = []struct{ value, flag string }{
	{value: "componentRevisionHistoryLimit", flag: "--component-revision-history-limit"},
	{value: "resourceRevisionHistoryLimit", flag: "--resource-revision-history-limit"},
}

// TestControllerManager_RevisionHistoryLimits pins the flag each
// controllerManager.manager.*RevisionHistoryLimit value is passed as,
// including an explicit 0, and that the old --revision-history-limit flag is
// no longer rendered.
func TestControllerManager_RevisionHistoryLimits(t *testing.T) {
	for _, limit := range revisionHistoryLimits {
		tests := []struct {
			name      string
			extraArgs []string
			want      string
		}{
			{name: "the chart default", want: limit.flag + "=10"},
			{
				name:      "an explicit 0",
				extraArgs: []string{"--set", "controllerManager.manager." + limit.value + "=0"},
				want:      limit.flag + "=0",
			},
		}
		for _, tt := range tests {
			t.Run(limit.value+"/"+tt.name, func(t *testing.T) {
				args := renderControllerManagerArgs(t, tt.extraArgs...)
				// The controller uses the last occurrence of a flag, so exactly one
				// must render, with the expected value.
				var limits []string
				for _, arg := range args {
					if strings.HasPrefix(arg, limit.flag+"=") {
						limits = append(limits, arg)
					}
				}
				if !slices.Equal(limits, []string{tt.want}) {
					t.Errorf("want exactly %q among the manager args, got %v: %v", tt.want, limits, args)
				}
				for _, arg := range args {
					if strings.HasPrefix(arg, "--revision-history-limit") {
						t.Errorf("manager args still pass the old flag: %q", arg)
					}
				}
			})
		}
	}
}

// The chart schema bounds each history limit to what an Environment or binding
// can set, so a larger value fails chart validation instead of rendering.
func TestControllerManager_RevisionHistoryLimitsAreBounded(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed; skipping the chart schema check")
	}
	for _, limit := range revisionHistoryLimits {
		t.Run(limit.value, func(t *testing.T) {
			args := append([]string{
				"template", "openchoreo", controlPlaneChart,
				"--namespace", "openchoreo-control-plane",
				"--show-only", "templates/controller-manager/deployment.yaml",
			}, backstageGuardOverrides...)
			args = append(args, "--set", "controllerManager.manager."+limit.value+"=2147483648")

			var stderr bytes.Buffer
			cmd := exec.CommandContext(t.Context(), helm, args...)
			cmd.Stderr = &stderr
			if _, err := cmd.Output(); err == nil {
				t.Fatal("a history limit above 2147483647 rendered; want a chart validation error")
			}
			if !strings.Contains(stderr.String(), limit.value) {
				t.Errorf("the validation error does not name %s: %s", limit.value, stderr.String())
			}
		})
	}
}
