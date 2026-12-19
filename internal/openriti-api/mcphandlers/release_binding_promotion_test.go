// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package mcphandlers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	releasebindingsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/releasebinding"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/testutil"
)

func TestMCPReleaseBindingPromotion(t *testing.T) {
	for _, operation := range []string{"create", "update"} {
		t.Run(operation, func(t *testing.T) {
			ctx := context.Background()
			pipeline := &openritiv1alpha1.DeploymentPipeline{
				ObjectMeta: metav1.ObjectMeta{Name: "default", Namespace: testNS},
				Spec: openritiv1alpha1.DeploymentPipelineSpec{PromotionPaths: []openritiv1alpha1.PromotionPath{
					{SourceEnvironmentRef: openritiv1alpha1.EnvironmentRef{Name: "staging"},
						TargetEnvironmentRefs: []openritiv1alpha1.TargetEnvironmentRef{{Name: "production"}}},
				}},
			}
			objects := []client.Object{
				pipeline, testutil.NewProject(testNS, testProject), testutil.NewComponent(testNS, testProject, testComponent),
			}
			bindingName := testComponent + "-production"
			if operation == "update" {
				existing := testutil.NewReleaseBinding(testNS, testProject, testComponent, "production", bindingName)
				existing.Spec.ReleaseName = "old-release"
				objects = append(objects, existing)
			}
			svc := releasebindingsvc.NewService(testutil.NewFakeClient(objects...), testutil.TestLogger())
			h := newTestHandler(withReleaseBindingService(svc))
			req := &gen.ReleaseBindingSpec{Environment: "production", ReleaseName: ptr.To("release-a")}
			req.Owner.ProjectName = testProject
			req.Owner.ComponentName = testComponent
			var result any
			var err error
			if operation == "create" {
				result, err = h.CreateReleaseBinding(ctx, testNS, req)
			} else {
				result, err = h.UpdateReleaseBinding(ctx, testNS, bindingName, req)
			}
			require.Nil(t, result)
			var validationErr *services.ValidationError
			require.ErrorAs(t, err, &validationErr)
			assert.Contains(t, validationErr.Msg, "must be referenced by a ReleaseBinding in staging")
		})
	}
}
