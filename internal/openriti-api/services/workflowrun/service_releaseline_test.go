// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package workflowrun

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	openritilabels "github.com/openriti-platform/openriti/internal/labels"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/testutil"
)

func TestTriggerWorkflow_ReleaseLine(t *testing.T) {
	ctx := context.Background()

	rawJSON := func(v any) *runtime.RawExtension {
		b, err := json.Marshal(v)
		require.NoError(t, err)
		return &runtime.RawExtension{Raw: b}
	}

	newComponent := func(name string) *openritiv1alpha1.Component {
		comp := testutil.NewComponent(testNamespace, "proj", name)
		comp.Spec.Workflow = &openritiv1alpha1.ComponentWorkflowConfig{
			Kind: openritiv1alpha1.WorkflowRefKindWorkflow,
			Name: testWorkflowName,
			Parameters: rawJSON(map[string]any{
				"repository": map[string]any{
					"url":      "https://github.com/example/repo",
					"revision": map[string]any{"branch": "main"},
				},
			}),
		}
		return comp
	}
	newLine := func(name, component string, branch string) *openritiv1alpha1.ReleaseLine {
		line := &openritiv1alpha1.ReleaseLine{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace},
			Spec: openritiv1alpha1.ReleaseLineSpec{
				Owner: openritiv1alpha1.ReleaseLineOwner{ProjectName: "proj", ComponentName: component},
			},
		}
		if branch != "" {
			line.Spec.Workflow = &openritiv1alpha1.ReleaseLineWorkflow{
				Parameters: rawJSON(map[string]any{"repository": map[string]any{"revision": map[string]any{"branch": branch}}}),
			}
		}
		return line
	}

	objects := []client.Object{
		testutil.NewWorkflow(testNamespace, testWorkflowName),
		newComponent("lines"),
		newComponent("plain"),
		newLine("lines-next", "lines", "next"),
		newLine("lines-main", "lines", ""),
		newLine("other-next", "other", "next"),
	}
	k8sClient := testutil.NewFakeClient(objects...)
	svc := NewService(k8sClient, nil, nil, testutil.TestLogger())

	fetchRun := func(t *testing.T, name string) *openritiv1alpha1.WorkflowRun {
		t.Helper()
		run := &openritiv1alpha1.WorkflowRun{}
		require.NoError(t, k8sClient.Get(ctx, client.ObjectKey{Name: name, Namespace: testNamespace}, run))
		return run
	}

	t.Run("applies the line's workflow parameters and labels the run", func(t *testing.T) {
		result, err := svc.TriggerWorkflow(ctx, testNamespace, "", "lines", "", "lines-next")
		require.NoError(t, err)

		run := fetchRun(t, result.Name)
		assert.Equal(t, "lines-next", run.Labels[openritilabels.LabelKeyReleaseLine])
		var params map[string]any
		require.NoError(t, json.Unmarshal(run.Spec.Workflow.Parameters.Raw, &params))
		assert.Equal(t, map[string]any{
			"url":      "https://github.com/example/repo",
			"revision": map[string]any{"branch": "next"},
		}, params["repository"])
	})

	t.Run("a line without overrides builds the component's parameters", func(t *testing.T) {
		result, err := svc.TriggerWorkflow(ctx, testNamespace, "", "lines", "", "lines-main")
		require.NoError(t, err)

		run := fetchRun(t, result.Name)
		assert.Equal(t, "lines-main", run.Labels[openritilabels.LabelKeyReleaseLine])
		assert.JSONEq(t, `{"repository":{"url":"https://github.com/example/repo","revision":{"branch":"main"}}}`,
			string(run.Spec.Workflow.Parameters.Raw))
	})

	for _, line := range []string{"", "main"} {
		t.Run("the main line builds the component's parameters: "+line, func(t *testing.T) {
			result, err := svc.TriggerWorkflow(ctx, testNamespace, "", "lines", "", line)
			require.NoError(t, err)

			run := fetchRun(t, result.Name)
			assert.NotContains(t, run.Labels, openritilabels.LabelKeyReleaseLine)
			assert.JSONEq(t, `{"repository":{"url":"https://github.com/example/repo","revision":{"branch":"main"}}}`,
				string(run.Spec.Workflow.Parameters.Raw))
		})
	}

	t.Run("rejects a line the component does not have", func(t *testing.T) {
		_, err := svc.TriggerWorkflow(ctx, testNamespace, "", "plain", "", "lines-next")
		require.ErrorIs(t, err, ErrReleaseLineNotFound)

		_, err = svc.TriggerWorkflow(ctx, testNamespace, "", "lines", "", "absent")
		require.ErrorIs(t, err, ErrReleaseLineNotFound)

		_, err = svc.TriggerWorkflow(ctx, testNamespace, "", "lines", "", "other-next")
		require.ErrorIs(t, err, ErrReleaseLineNotFound, "a line of another component is not this component's line")
	})
}
