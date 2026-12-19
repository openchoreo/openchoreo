// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package mcphandlers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	openritilabels "github.com/openriti-platform/openriti/internal/labels"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	componentsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/component"
	componentmocks "github.com/openriti-platform/openriti/internal/openriti-api/services/component/mocks"
	releasebindingmocks "github.com/openriti-platform/openriti/internal/openriti-api/services/releasebinding/mocks"
	releaselinesvc "github.com/openriti-platform/openriti/internal/openriti-api/services/releaseline"
	releaselinemocks "github.com/openriti-platform/openriti/internal/openriti-api/services/releaseline/mocks"
	workflowrunmocks "github.com/openriti-platform/openriti/internal/openriti-api/services/workflowrun/mocks"
	workloadmocks "github.com/openriti-platform/openriti/internal/openriti-api/services/workload/mocks"
	"github.com/openriti-platform/openriti/internal/releaseline"
	"github.com/openriti-platform/openriti/pkg/mcp/tools"
)

const testLine = "next"

func rawJSON(t *testing.T, v any) *runtime.RawExtension {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return &runtime.RawExtension{Raw: raw}
}

func makeLine(t *testing.T, workflowParams map[string]any) *openritiv1alpha1.ReleaseLine {
	t.Helper()
	line := &openritiv1alpha1.ReleaseLine{
		ObjectMeta: metav1.ObjectMeta{Name: testLine, Namespace: testNS},
		Spec: openritiv1alpha1.ReleaseLineSpec{
			Owner: openritiv1alpha1.ReleaseLineOwner{ProjectName: testProject, ComponentName: testComponent},
		},
	}
	if workflowParams != nil {
		line.Spec.Workflow = &openritiv1alpha1.ReleaseLineWorkflow{Parameters: rawJSON(t, workflowParams)}
	}
	return line
}

func TestTriggerWorkflowRun_ReleaseLine(t *testing.T) {
	ctx := context.Background()
	comp := &openritiv1alpha1.Component{
		ObjectMeta: metav1.ObjectMeta{Name: testComponent},
		Spec: openritiv1alpha1.ComponentSpec{
			Owner: openritiv1alpha1.ComponentOwner{ProjectName: testProject},
			Workflow: &openritiv1alpha1.ComponentWorkflowConfig{
				Name: "build-wf",
				Parameters: rawJSON(t, map[string]any{
					"repository": map[string]any{"url": "https://example.com/repo", "branch": "main"},
				}),
			},
		},
	}

	t.Run("merges the line's workflow parameters and labels the run", func(t *testing.T) {
		compSvc := componentmocks.NewMockService(t)
		rlSvc := releaselinemocks.NewMockService(t)
		wfrSvc := workflowrunmocks.NewMockService(t)
		compSvc.EXPECT().GetComponent(mock.Anything, testNS, testComponent).Return(comp, nil)
		rlSvc.EXPECT().GetReleaseLine(mock.Anything, testNS, testComponent, testLine).
			Return(makeLine(t, map[string]any{"repository": map[string]any{"branch": "next"}}), nil)
		wfrSvc.EXPECT().
			CreateWorkflowRun(mock.Anything, testNS, mock.MatchedBy(func(wr *openritiv1alpha1.WorkflowRun) bool {
				var params map[string]map[string]any
				_ = json.Unmarshal(wr.Spec.Workflow.Parameters.Raw, &params)
				return wr.Labels[openritilabels.LabelKeyReleaseLine] == testLine &&
					wr.Labels[openritilabels.LabelKeyComponentName] == testComponent &&
					params["repository"]["branch"] == "next" &&
					params["repository"]["url"] == "https://example.com/repo"
			})).
			Return(&openritiv1alpha1.WorkflowRun{ObjectMeta: metav1.ObjectMeta{Name: testComponent + "-workflow-abc"}}, nil)

		h := newTestHandler(withComponentService(compSvc), withReleaseLineService(rlSvc), withWorkflowRunService(wfrSvc))
		_, err := h.TriggerWorkflowRun(ctx, testNS, testProject, testComponent, "", testLine)
		require.NoError(t, err)
	})

	t.Run("unknown line propagates the service error", func(t *testing.T) {
		compSvc := componentmocks.NewMockService(t)
		rlSvc := releaselinemocks.NewMockService(t)
		compSvc.EXPECT().GetComponent(mock.Anything, testNS, testComponent).Return(comp, nil)
		rlSvc.EXPECT().GetReleaseLine(mock.Anything, testNS, testComponent, testLine).
			Return(nil, releaselinesvc.ErrReleaseLineNotFound)

		h := newTestHandler(withComponentService(compSvc), withReleaseLineService(rlSvc))
		_, err := h.TriggerWorkflowRun(ctx, testNS, testProject, testComponent, "", testLine)
		require.ErrorIs(t, err, releaselinesvc.ErrReleaseLineNotFound)
	})
}

func TestCreateReleaseBinding_ReleaseLine(t *testing.T) {
	ctx := context.Background()
	line := testLine
	rbSvc := releasebindingmocks.NewMockService(t)
	rbSvc.EXPECT().
		CreateReleaseBinding(mock.Anything, testNS, mock.MatchedBy(func(rb *openritiv1alpha1.ReleaseBinding) bool {
			return rb.Name == releaseline.ScopedName(testComponent, testLine, testEnvironmentName) &&
				rb.Spec.Owner.ReleaseLine == testLine &&
				rb.Spec.Owner.ComponentName == testComponent
		})).
		Return(&openritiv1alpha1.ReleaseBinding{ObjectMeta: metav1.ObjectMeta{Name: releaseline.ScopedName(testComponent, testLine, "dev")}}, nil)

	req := &gen.ReleaseBindingSpec{Environment: testEnvironmentName}
	req.Owner.ComponentName = testComponent
	req.Owner.ProjectName = testProject
	req.Owner.ReleaseLine = &line

	h := newTestHandler(withReleaseBindingService(rbSvc))
	_, err := h.CreateReleaseBinding(ctx, testNS, req)
	require.NoError(t, err)
}

func TestCreateWorkload_ReleaseLine(t *testing.T) {
	ctx := context.Background()
	compSvc := componentmocks.NewMockService(t)
	wlSvc := workloadmocks.NewMockService(t)
	compSvc.EXPECT().GetComponent(mock.Anything, testNS, testComponent).Return(&openritiv1alpha1.Component{
		ObjectMeta: metav1.ObjectMeta{Name: testComponent},
		Spec:       openritiv1alpha1.ComponentSpec{Owner: openritiv1alpha1.ComponentOwner{ProjectName: testProject}},
	}, nil)
	wlSvc.EXPECT().
		CreateWorkload(mock.Anything, testNS, mock.MatchedBy(func(w *openritiv1alpha1.Workload) bool {
			return w.Name == releaseline.ScopedName(testComponent, testLine, "workload") && w.Spec.Owner.ReleaseLine == testLine
		})).
		Return(&openritiv1alpha1.Workload{ObjectMeta: metav1.ObjectMeta{Name: releaseline.ScopedName(testComponent, testLine, "workload")}}, nil)

	h := newTestHandler(withComponentService(compSvc), withWorkloadService(wlSvc))
	_, err := h.CreateWorkload(ctx, testNS, testComponent, testLine,
		map[string]any{"container": map[string]any{"image": "nginx"}})
	require.NoError(t, err)
}

func TestCreateComponentRelease_ReleaseLine(t *testing.T) {
	ctx := context.Background()
	compSvc := componentmocks.NewMockService(t)
	compSvc.EXPECT().
		GenerateRelease(mock.Anything, testNS, testComponent, &componentsvc.GenerateReleaseRequest{ReleaseLine: testLine}).
		Return(&openritiv1alpha1.ComponentRelease{ObjectMeta: metav1.ObjectMeta{Name: testComponent + "-" + testLine + "-abc"}}, nil)

	h := newTestHandler(withComponentService(compSvc))
	result, err := h.CreateComponentRelease(ctx, testNS, testComponent, "", testLine)
	require.NoError(t, err)
	assert.Equal(t, testComponent+"-"+testLine+"-abc", result.(map[string]any)["name"])
}

func TestReleaseLineHandlers(t *testing.T) {
	ctx := context.Background()

	t.Run("list returns summaries with environments", func(t *testing.T) {
		line := makeLine(t, nil)
		line.Status.LatestRelease = &openritiv1alpha1.LatestRelease{Name: testComponent + "-next-abc"}
		line.Status.Environments = []openritiv1alpha1.ReleaseLineEnvironment{
			{Environment: "dev", ReleaseBinding: testComponent + "-next-dev", Release: testComponent + "-next-abc", Ready: true},
		}
		rlSvc := releaselinemocks.NewMockService(t)
		rlSvc.EXPECT().ListReleaseLines(mock.Anything, testNS, testComponent, mock.Anything).
			Return(&services.ListResult[openritiv1alpha1.ReleaseLine]{Items: []openritiv1alpha1.ReleaseLine{*line}}, nil)

		h := newTestHandler(withReleaseLineService(rlSvc))
		result, err := h.ListReleaseLines(ctx, testNS, testComponent, tools.ListOpts{})
		require.NoError(t, err)
		items := result.(map[string]any)["releaseLines"].([]map[string]any)
		require.Len(t, items, 1)
		assert.Equal(t, testLine, items[0]["name"])
		assert.Equal(t, testComponent+"-next-abc", items[0]["latestRelease"])
		envs := items[0]["environments"].([]map[string]any)
		assert.Equal(t, "dev", envs[0]["environment"])
		assert.Equal(t, true, envs[0]["ready"])
	})

	t.Run("get returns the line's overrides", func(t *testing.T) {
		line := makeLine(t, map[string]any{"branch": "next"})
		line.Spec.Parameters = rawJSON(t, map[string]any{"logLevel": "warn"})
		rlSvc := releaselinemocks.NewMockService(t)
		rlSvc.EXPECT().GetReleaseLine(mock.Anything, testNS, testComponent, testLine).Return(line, nil)

		h := newTestHandler(withReleaseLineService(rlSvc))
		result, err := h.GetReleaseLine(ctx, testNS, testComponent, testLine)
		require.NoError(t, err)
		m := result.(map[string]any)
		assert.Equal(t, map[string]any{"logLevel": "warn"}, m["parameters"])
		assert.Equal(t, map[string]any{"parameters": map[string]any{"branch": "next"}}, m["workflow"])
	})

	t.Run("create converts the API line", func(t *testing.T) {
		auto := false
		params := map[string]any{"logLevel": "warn"}
		line := &gen.ReleaseLine{
			Metadata: gen.ObjectMeta{Name: testLine},
			Spec:     &gen.ReleaseLineSpec{AutoDeploy: &auto, Parameters: &params},
		}
		rlSvc := releaselinemocks.NewMockService(t)
		rlSvc.EXPECT().
			CreateReleaseLine(mock.Anything, testNS, testComponent, mock.MatchedBy(func(rl *openritiv1alpha1.ReleaseLine) bool {
				return rl.Name == testLine && rl.Spec.AutoDeploy != nil && !*rl.Spec.AutoDeploy &&
					string(rl.Spec.Parameters.Raw) == `{"logLevel":"warn"}`
			})).
			Return(makeLine(t, nil), nil)

		h := newTestHandler(withReleaseLineService(rlSvc))
		result, err := h.CreateReleaseLine(ctx, testNS, testComponent, line)
		require.NoError(t, err)
		assert.Equal(t, "created", result.(map[string]any)["action"])
	})

	t.Run("patch changes only the given fields and resets others", func(t *testing.T) {
		existing := makeLine(t, map[string]any{"branch": "next"})
		auto := false
		existing.Spec.AutoDeploy = &auto
		existing.Spec.Parameters = rawJSON(t, map[string]any{"logLevel": "warn"})
		existing.Annotations = map[string]string{"openriti.dev/description": "keep me"}
		existing.Spec.Traits = []openritiv1alpha1.ComponentTrait{{Name: "health-probes", InstanceName: "health"}}

		rlSvc := releaselinemocks.NewMockService(t)
		rlSvc.EXPECT().GetReleaseLine(mock.Anything, testNS, testComponent, testLine).Return(existing, nil)
		rlSvc.EXPECT().
			UpdateReleaseLine(mock.Anything, testNS, testComponent, mock.MatchedBy(func(rl *openritiv1alpha1.ReleaseLine) bool {
				return rl.Name == testLine &&
					string(rl.Spec.Parameters.Raw) == `{"logLevel":"debug"}` &&
					rl.Spec.AutoDeploy != nil && !*rl.Spec.AutoDeploy &&
					rl.Annotations["openriti.dev/description"] == "keep me" &&
					rl.Spec.Workflow != nil &&
					rl.Spec.Traits == nil
			})).
			Return(existing, nil)

		params := map[string]any{"logLevel": "debug"}
		patch := &gen.ReleaseLine{Metadata: gen.ObjectMeta{Name: testLine}, Spec: &gen.ReleaseLineSpec{Parameters: &params}}
		h := newTestHandler(withReleaseLineService(rlSvc))
		result, err := h.PatchReleaseLine(ctx, testNS, testComponent, patch, []string{"traits"})
		require.NoError(t, err)
		assert.Equal(t, "updated", result.(map[string]any)["action"])
	})

	t.Run("patch with an empty traits list clears them", func(t *testing.T) {
		existing := makeLine(t, nil)
		existing.Spec.Traits = []openritiv1alpha1.ComponentTrait{{Name: "health-probes", InstanceName: "health"}}
		rlSvc := releaselinemocks.NewMockService(t)
		rlSvc.EXPECT().GetReleaseLine(mock.Anything, testNS, testComponent, testLine).Return(existing, nil)
		rlSvc.EXPECT().
			UpdateReleaseLine(mock.Anything, testNS, testComponent, mock.MatchedBy(func(rl *openritiv1alpha1.ReleaseLine) bool {
				return len(rl.Spec.Traits) == 0
			})).
			Return(existing, nil)

		traits := []gen.ComponentTrait{}
		patch := &gen.ReleaseLine{Metadata: gen.ObjectMeta{Name: testLine}, Spec: &gen.ReleaseLineSpec{Traits: &traits}}
		h := newTestHandler(withReleaseLineService(rlSvc))
		_, err := h.PatchReleaseLine(ctx, testNS, testComponent, patch, nil)
		require.NoError(t, err)
	})

	t.Run("patch of an unknown line propagates the error", func(t *testing.T) {
		rlSvc := releaselinemocks.NewMockService(t)
		rlSvc.EXPECT().GetReleaseLine(mock.Anything, testNS, testComponent, testLine).
			Return(nil, releaselinesvc.ErrReleaseLineNotFound)
		h := newTestHandler(withReleaseLineService(rlSvc))
		_, err := h.PatchReleaseLine(ctx, testNS, testComponent, &gen.ReleaseLine{Metadata: gen.ObjectMeta{Name: testLine}}, nil)
		require.ErrorIs(t, err, releaselinesvc.ErrReleaseLineNotFound)
	})

	t.Run("delete propagates errors", func(t *testing.T) {
		rlSvc := releaselinemocks.NewMockService(t)
		rlSvc.EXPECT().DeleteReleaseLine(mock.Anything, testNS, testComponent, testLine).
			Return(errors.New("boom"))

		h := newTestHandler(withReleaseLineService(rlSvc))
		_, err := h.DeleteReleaseLine(ctx, testNS, testComponent, testLine)
		require.Error(t, err)
	})
}
