// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/bindingrevision"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/handlerservices"
	projectreleasebindingsvc "github.com/openriti-platform/openriti/internal/openriti-api/services/projectreleasebinding"
	projectreleasebindingmocks "github.com/openriti-platform/openriti/internal/openriti-api/services/projectreleasebinding/mocks"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

func projectHandler(svc *projectreleasebindingmocks.MockService) *Handler {
	return &Handler{services: &handlerservices.Services{ProjectReleaseBindingService: svc}, logger: slog.Default()}
}

func TestRollbackProjectReleaseBinding_Handler(t *testing.T) {
	const ns, binding = "test-ns", "my-app-dev"

	t.Run("applies, audits the target and the replaced revision, and returns the warnings", func(t *testing.T) {
		svc := projectreleasebindingmocks.NewMockService(t)
		svc.EXPECT().RollbackProjectReleaseBinding(mock.Anything, ns, binding,
			bindingrevision.RollbackRequest{Revision: 1, Message: "drop the cache", ExpectedBindingGeneration: 4}).
			Return(&bindingrevision.RollbackResult{RevisionName: binding + "-r1", Revision: 1, TargetRevision: 1,
				RevertedFrom: ptr.To(int64(2)), BindingGeneration: 4,
				Warnings: []bindingrevision.Warning{{Code: bindingrevision.WarningResourcesRemoved, Message: "removes cache"}}}, nil)

		ctx, data := audit.NewAuditContext(context.Background(), &audit.Resource{Namespace: ns, Name: binding}, audit.RequestInfo{})
		resp, err := projectHandler(svc).RollbackProjectReleaseBinding(ctx, gen.RollbackProjectReleaseBindingRequestObject{
			NamespaceName: ns, ProjectReleaseBindingName: binding,
			Body: &gen.RollbackRequest{Revision: ptr.To(int64(1)), Message: ptr.To("drop the cache"),
				ExpectedBindingGeneration: ptr.To(int64(4))}})
		require.NoError(t, err)
		ok, isOK := resp.(gen.RollbackProjectReleaseBinding200JSONResponse)
		require.True(t, isOK, "got %T", resp)
		require.Len(t, ok.Warnings, 1)
		assert.Equal(t, gen.RollbackWarningCode("ResourcesRemoved"), ok.Warnings[0].Code)
		assert.Equal(t, map[string]any{"dryRun": false, "revision": int64(1), "message": "drop the cache",
			"expectedBindingGeneration": int64(4), "targetRevision": int64(1), "revertedFrom": int64(2)}, data.Resource.Metadata)
	})

	t.Run("an invalid revision is a bad request and is audited with its dryRun", func(t *testing.T) {
		ctx, data := audit.NewAuditContext(context.Background(), &audit.Resource{Namespace: ns, Name: binding}, audit.RequestInfo{})
		resp, err := projectHandler(projectreleasebindingmocks.NewMockService(t)).RollbackProjectReleaseBinding(ctx,
			gen.RollbackProjectReleaseBindingRequestObject{NamespaceName: ns, ProjectReleaseBindingName: binding,
				Body: &gen.RollbackRequest{Revision: ptr.To(int64(0)), DryRun: ptr.To(true)}})
		require.NoError(t, err)
		assert.IsType(t, gen.RollbackProjectReleaseBinding400JSONResponse{}, resp)
		assert.Equal(t, map[string]any{"dryRun": true}, data.Resource.Metadata)
	})

	for name, tc := range map[string]struct {
		err  error
		want any
	}{
		"forbidden":         {services.ErrForbidden, gen.RollbackProjectReleaseBinding403JSONResponse{}},
		"binding not found": {projectreleasebindingsvc.ErrProjectReleaseBindingNotFound, gen.RollbackProjectReleaseBinding404JSONResponse{}},
		"revision gone":     {fmt.Errorf("%w: r9", bindingrevision.ErrRevisionNotFound), gen.RollbackProjectReleaseBinding404JSONResponse{}},
		"release deleted":   {fmt.Errorf("%w: x", bindingrevision.ErrReleaseDeleted), gen.RollbackProjectReleaseBinding409JSONResponse{}},
		"binding changed":   {fmt.Errorf("%w: x", bindingrevision.ErrBindingChanged), gen.RollbackProjectReleaseBinding409JSONResponse{}},
		"observe mode":      {&services.ValidationError{Msg: "Observe mode"}, gen.RollbackProjectReleaseBinding400JSONResponse{}},
		"internal":          {errors.New("etcd is on fire"), gen.RollbackProjectReleaseBinding500JSONResponse{}},
	} {
		t.Run(name, func(t *testing.T) {
			svc := projectreleasebindingmocks.NewMockService(t)
			svc.EXPECT().RollbackProjectReleaseBinding(mock.Anything, ns, binding, mock.Anything).Return(nil, tc.err)
			resp, err := projectHandler(svc).RollbackProjectReleaseBinding(context.Background(),
				gen.RollbackProjectReleaseBindingRequestObject{NamespaceName: ns, ProjectReleaseBindingName: binding,
					Body: &gen.RollbackRequest{Revision: ptr.To(int64(1))}})
			require.NoError(t, err)
			assert.IsType(t, tc.want, resp)
		})
	}
}

func TestProjectReleaseBindingRevisionReadHandlers(t *testing.T) {
	const ns, project = "test-ns", "my-app"
	rev := openritiv1alpha1.ProjectReleaseBindingRevision{
		ObjectMeta: metav1.ObjectMeta{Name: "my-app-dev-r1", Namespace: ns},
		Spec: openritiv1alpha1.ProjectReleaseBindingRevisionSpec{Revision: 1, Cause: openritiv1alpha1.RevisionCauseDeploy,
			BindingSpec: openritiv1alpha1.ProjectReleaseBindingSpec{
				Owner: openritiv1alpha1.ProjectReleaseBindingOwner{ProjectName: project}, Environment: "dev",
				ProjectRelease: "my-app-aaa111"}},
		Status: openritiv1alpha1.BindingRevisionStatus{Active: true, Activations: []openritiv1alpha1.RevisionActivation{
			{BindingGeneration: 3, Message: "back", ReplacedRevision: 2}}},
	}

	t.Run("list passes the filters and converts the revisions", func(t *testing.T) {
		svc := projectreleasebindingmocks.NewMockService(t)
		svc.EXPECT().ListProjectReleaseBindingRevisions(mock.Anything, ns, project, "dev", "my-app-dev", mock.Anything).
			Return(&services.ListResult[openritiv1alpha1.ProjectReleaseBindingRevision]{
				Items: []openritiv1alpha1.ProjectReleaseBindingRevision{rev}}, nil)
		resp, err := projectHandler(svc).ListProjectReleaseBindingRevisions(context.Background(),
			gen.ListProjectReleaseBindingRevisionsRequestObject{NamespaceName: ns,
				Params: gen.ListProjectReleaseBindingRevisionsParams{Project: project, Environment: ptr.To("dev"),
					Binding: ptr.To("my-app-dev")}})
		require.NoError(t, err)
		list, ok := resp.(gen.ListProjectReleaseBindingRevisions200JSONResponse)
		require.True(t, ok, "got %T", resp)
		require.Len(t, list.Items, 1)
		assert.Equal(t, "my-app-aaa111", *list.Items[0].Spec.BindingSpec.ProjectRelease)
		require.NotNil(t, list.Items[0].Status.Activations)
		assert.Equal(t, "back", *(*list.Items[0].Status.Activations)[0].Message)
	})

	t.Run("list of an unknown project is not found", func(t *testing.T) {
		svc := projectreleasebindingmocks.NewMockService(t)
		svc.EXPECT().ListProjectReleaseBindingRevisions(mock.Anything, ns, "nope", "", "", mock.Anything).
			Return(nil, projectreleasebindingsvc.ErrProjectNotFound)
		resp, err := projectHandler(svc).ListProjectReleaseBindingRevisions(context.Background(),
			gen.ListProjectReleaseBindingRevisionsRequestObject{NamespaceName: ns,
				Params: gen.ListProjectReleaseBindingRevisionsParams{Project: "nope"}})
		require.NoError(t, err)
		assert.IsType(t, gen.ListProjectReleaseBindingRevisions404JSONResponse{}, resp)
	})

	t.Run("get returns the revision, and not found for a missing one", func(t *testing.T) {
		svc := projectreleasebindingmocks.NewMockService(t)
		svc.EXPECT().GetProjectReleaseBindingRevision(mock.Anything, ns, "my-app-dev-r1").Return(&rev, nil).Once()
		svc.EXPECT().GetProjectReleaseBindingRevision(mock.Anything, ns, "my-app-dev-r9").
			Return(nil, bindingrevision.ErrRevisionNotFound).Once()
		h := projectHandler(svc)
		resp, err := h.GetProjectReleaseBindingRevision(context.Background(),
			gen.GetProjectReleaseBindingRevisionRequestObject{NamespaceName: ns, ProjectReleaseBindingRevisionName: "my-app-dev-r1"})
		require.NoError(t, err)
		got, ok := resp.(gen.GetProjectReleaseBindingRevision200JSONResponse)
		require.True(t, ok, "got %T", resp)
		assert.Equal(t, int64(1), got.Spec.Revision)

		resp, err = h.GetProjectReleaseBindingRevision(context.Background(),
			gen.GetProjectReleaseBindingRevisionRequestObject{NamespaceName: ns, ProjectReleaseBindingRevisionName: "my-app-dev-r9"})
		require.NoError(t, err)
		assert.IsType(t, gen.GetProjectReleaseBindingRevision404JSONResponse{}, resp)
	})

	t.Run("delete returns the result and maps a protected revision to 409", func(t *testing.T) {
		svc := projectreleasebindingmocks.NewMockService(t)
		svc.EXPECT().DeleteProjectReleaseBindingRevision(mock.Anything, ns, "my-app-dev-r1",
			bindingrevision.DeleteRequest{Binding: "my-app-dev", DryRun: true}).
			Return(&bindingrevision.DeleteResult{RevisionName: "my-app-dev-r1", Revision: 1, Binding: "my-app-dev",
				Environment: "dev", DryRun: true}, nil).Once()
		svc.EXPECT().DeleteProjectReleaseBindingRevision(mock.Anything, ns, "my-app-dev-r2", bindingrevision.DeleteRequest{}).
			Return(nil, &bindingrevision.ProtectedError{Revision: 2, Reason: "it is currently active"}).Once()
		h := projectHandler(svc)
		ctx, data := audit.NewAuditContext(context.Background(), &audit.Resource{Namespace: ns}, audit.RequestInfo{})
		resp, err := h.DeleteProjectReleaseBindingRevision(ctx, gen.DeleteProjectReleaseBindingRevisionRequestObject{
			NamespaceName: ns, ProjectReleaseBindingRevisionName: "my-app-dev-r1",
			Params: gen.DeleteProjectReleaseBindingRevisionParams{Binding: ptr.To("my-app-dev"), DryRun: ptr.To(true)}})
		require.NoError(t, err)
		assert.IsType(t, gen.DeleteProjectReleaseBindingRevision200JSONResponse{}, resp)
		assert.Equal(t, map[string]any{"dryRun": true}, data.Resource.Metadata)

		resp, err = h.DeleteProjectReleaseBindingRevision(context.Background(), gen.DeleteProjectReleaseBindingRevisionRequestObject{
			NamespaceName: ns, ProjectReleaseBindingRevisionName: "my-app-dev-r2"})
		require.NoError(t, err)
		assert.Equal(t, gen.DeleteProjectReleaseBindingRevision409JSONResponse{RevisionDeleteConflictJSONResponse: gen.RevisionDeleteConflictJSONResponse{
			Code: gen.REVISIONPROTECTED, Error: "Cannot delete revision 2 because it is currently active"}}, resp)
	})
}
