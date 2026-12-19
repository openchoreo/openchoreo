// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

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
	releasebindingmocks "github.com/openriti-platform/openriti/internal/openriti-api/services/releasebinding/mocks"
	resourcereleasebindingmocks "github.com/openriti-platform/openriti/internal/openriti-api/services/resourcereleasebinding/mocks"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

func TestClassifyRollbackError(t *testing.T) {
	bindingNotFound := errors.New("binding not found")

	tests := []struct {
		name        string
		err         error
		wantOutcome rollbackOutcome
		wantCode    gen.ErrorResponseCode
	}{
		{name: "forbidden", err: fmt.Errorf("check: %w", services.ErrForbidden), wantOutcome: rollbackForbidden},
		{name: "binding not found", err: bindingNotFound, wantOutcome: rollbackNotFound, wantCode: gen.NOTFOUND},
		{name: "revision not found", err: fmt.Errorf("%w: revision 7", bindingrevision.ErrRevisionNotFound),
			wantOutcome: rollbackNotFound, wantCode: gen.NOTFOUND},
		{name: "release deleted", err: fmt.Errorf("%w: ComponentRelease x", bindingrevision.ErrReleaseDeleted),
			wantOutcome: rollbackConflict, wantCode: gen.RELEASEDELETED},
		{name: "concurrent modification", err: fmt.Errorf("%w: binding b", bindingrevision.ErrConcurrentModification),
			wantOutcome: rollbackConflict, wantCode: gen.CONCURRENTMODIFICATION},
		{name: "no previous revision", err: fmt.Errorf("%w: none", bindingrevision.ErrNoPreviousRevision),
			wantOutcome: rollbackConflict, wantCode: gen.NOPREVIOUSREVISION},
		{name: "auto-deploy would undo it", err: fmt.Errorf("%w: component x", bindingrevision.ErrAutoDeployEnabled),
			wantOutcome: rollbackConflict, wantCode: gen.AUTODEPLOYENABLED},
		{name: "managed by GitOps", err: fmt.Errorf("%w: release binding x", bindingrevision.ErrGitOpsManaged),
			wantOutcome: rollbackConflict, wantCode: gen.GITOPSMANAGED},
		{name: "binding changed since the preview", err: fmt.Errorf("%w: generation 13, not 12", bindingrevision.ErrBindingChanged),
			wantOutcome: rollbackConflict, wantCode: gen.BINDINGCHANGED},
		{name: "validation", err: &services.ValidationError{Msg: "revision must be at least 1"}, wantOutcome: rollbackBadRequest},
		{name: "anything else", err: errors.New("etcd is on fire"), wantOutcome: rollbackInternalError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outcome, body, msg := classifyRollbackError(tt.err, bindingNotFound)
			assert.Equal(t, tt.wantOutcome, outcome)
			assert.Equal(t, tt.wantCode, body.Code)
			if tt.wantOutcome == rollbackBadRequest {
				assert.Equal(t, "revision must be at least 1", msg)
			}
			if tt.wantOutcome == rollbackInternalError {
				assert.Empty(t, body.Error, "internal errors must not leak their message")
			}
		})
	}
}

func TestToRollbackResponse(t *testing.T) {
	resp := toRollbackResponse(&bindingrevision.RollbackResult{
		RevisionName: "api-dev-r6", Revision: 6, TargetRevision: 3, RevertedFrom: ptr.To(int64(5)), DryRun: true,
		Changes:  []bindingrevision.SpecChange{{Field: "releaseName", Current: "api-b", Target: "api-a"}},
		Warnings: []bindingrevision.Warning{{Code: bindingrevision.WarningProjectCellDrift, Message: "cell moved"}},
	})

	assert.Equal(t, "api-dev-r6", resp.RevisionName)
	assert.Equal(t, int64(6), resp.Revision)
	assert.Equal(t, int64(3), resp.TargetRevision)
	assert.Equal(t, ptr.To(int64(5)), resp.RevertedFrom)
	assert.Nil(t, resp.BindingGeneration, "unset when the result has none")
	assert.True(t, resp.DryRun)
	assert.Equal(t, []gen.RollbackSpecChange{{Field: "releaseName", Current: "api-b", Target: "api-a"}}, resp.Changes)
	assert.Equal(t, []gen.RollbackWarning{{Code: gen.ProjectCellDrift, Message: "cell moved"}}, resp.Warnings)

	empty := toRollbackResponse(&bindingrevision.RollbackResult{})
	assert.NotNil(t, empty.Changes, "changes is required in the API, so it is [] rather than null")
	assert.NotNil(t, empty.Warnings)
}

// Every call to a rollback route is audited, dry runs included: the audit
// middleware seeds the record from the request path before the handler runs.
// The record must therefore say whether the call was a dry run, which changes
// nothing, so a preview is not mistaken for an applied rollback.
func TestRollbackAuditRecordsDryRun(t *testing.T) {
	const ns, binding = "test-ns", "api-dev"
	failure := errors.New("etcd is on fire")

	for _, dryRun := range []bool{true, false} {
		for _, svcErr := range []error{nil, failure} {
			name := fmt.Sprintf("dryRun=%t err=%v", dryRun, svcErr)
			result := &bindingrevision.RollbackResult{RevisionName: binding + "-r1", Revision: 1, TargetRevision: 1,
				RevertedFrom: ptr.To(int64(4)), DryRun: dryRun}
			// The request's revision and dryRun are recorded whatever happens;
			// what the rollback did is added once it has run.
			want := map[string]any{"dryRun": dryRun, "revision": int64(1)}
			if svcErr != nil {
				result = nil
			} else {
				want["targetRevision"] = int64(1)
				want["revertedFrom"] = int64(4)
			}
			body := &gen.RollbackRequest{Revision: ptr.To(int64(1)), DryRun: ptr.To(dryRun)}

			t.Run("ReleaseBinding "+name, func(t *testing.T) {
				svc := releasebindingmocks.NewMockService(t)
				svc.EXPECT().RollbackReleaseBinding(mock.Anything, ns, binding,
					bindingrevision.RollbackRequest{Revision: 1, DryRun: dryRun}).Return(result, svcErr)
				h := &Handler{services: &handlerservices.Services{ReleaseBindingService: svc}, logger: slog.Default()}

				ctx, data := audit.NewAuditContext(context.Background(),
					&audit.Resource{Namespace: ns, Name: binding}, audit.RequestInfo{})
				_, err := h.RollbackReleaseBinding(ctx, gen.RollbackReleaseBindingRequestObject{
					NamespaceName: ns, ReleaseBindingName: binding, Body: body})
				require.NoError(t, err)

				require.NotNil(t, data.Resource)
				assert.Equal(t, ns, data.Resource.Namespace)
				assert.Equal(t, binding, data.Resource.Name)
				assert.Equal(t, want, data.Resource.Metadata)
			})

			t.Run("ResourceReleaseBinding "+name, func(t *testing.T) {
				svc := resourcereleasebindingmocks.NewMockService(t)
				svc.EXPECT().RollbackResourceReleaseBinding(mock.Anything, ns, binding,
					bindingrevision.RollbackRequest{Revision: 1, DryRun: dryRun}).Return(result, svcErr)
				h := &Handler{services: &handlerservices.Services{ResourceReleaseBindingService: svc}, logger: slog.Default()}

				ctx, data := audit.NewAuditContext(context.Background(),
					&audit.Resource{Namespace: ns, Name: binding}, audit.RequestInfo{})
				_, err := h.RollbackResourceReleaseBinding(ctx, gen.RollbackResourceReleaseBindingRequestObject{
					NamespaceName: ns, ResourceReleaseBindingName: binding, Body: body})
				require.NoError(t, err)

				require.NotNil(t, data.Resource)
				assert.Equal(t, binding, data.Resource.Name)
				assert.Equal(t, want, data.Resource.Metadata)
			})
		}
	}
}

func TestRollback_AuditsAnInvalidRequestWithItsDryRun(t *testing.T) {
	const ns, binding = "default", "api-development"
	body := &gen.RollbackRequest{Revision: ptr.To(int64(0)), DryRun: ptr.To(true), Message: ptr.To("too short a revision")}

	t.Run("ReleaseBinding", func(t *testing.T) {
		h := &Handler{services: &handlerservices.Services{ReleaseBindingService: releasebindingmocks.NewMockService(t)},
			logger: slog.Default()}
		ctx, data := audit.NewAuditContext(context.Background(), &audit.Resource{Namespace: ns, Name: binding}, audit.RequestInfo{})
		resp, err := h.RollbackReleaseBinding(ctx, gen.RollbackReleaseBindingRequestObject{
			NamespaceName: ns, ReleaseBindingName: binding, Body: body})
		require.NoError(t, err)
		assert.IsType(t, gen.RollbackReleaseBinding400JSONResponse{}, resp)
		require.NotNil(t, data.Resource)
		assert.Equal(t, map[string]any{"dryRun": true}, data.Resource.Metadata,
			"a rejected call is marked with its dryRun; the message is not read past the invalid revision")
	})

	t.Run("ResourceReleaseBinding", func(t *testing.T) {
		h := &Handler{services: &handlerservices.Services{ResourceReleaseBindingService: resourcereleasebindingmocks.NewMockService(t)},
			logger: slog.Default()}
		ctx, data := audit.NewAuditContext(context.Background(), &audit.Resource{Namespace: ns, Name: binding}, audit.RequestInfo{})
		resp, err := h.RollbackResourceReleaseBinding(ctx, gen.RollbackResourceReleaseBindingRequestObject{
			NamespaceName: ns, ResourceReleaseBindingName: binding, Body: body})
		require.NoError(t, err)
		assert.IsType(t, gen.RollbackResourceReleaseBinding400JSONResponse{}, resp)
		require.NotNil(t, data.Resource)
		assert.Equal(t, map[string]any{"dryRun": true}, data.Resource.Metadata)
	})
}

func TestClassifyDeleteRevisionError(t *testing.T) {
	bindingNotFound := errors.New("binding not found")

	tests := []struct {
		name        string
		err         error
		wantOutcome rollbackOutcome
		wantCode    gen.ErrorResponseCode
		wantMsg     string
	}{
		{name: "forbidden", err: fmt.Errorf("check: %w", services.ErrForbidden), wantOutcome: rollbackForbidden},
		{name: "binding not found", err: bindingNotFound, wantOutcome: rollbackNotFound, wantCode: gen.NOTFOUND},
		{name: "revision not found", err: fmt.Errorf("%w: \"api-dev-r9\"", bindingrevision.ErrRevisionNotFound),
			wantOutcome: rollbackNotFound, wantCode: gen.NOTFOUND, wantMsg: `Revision not found: "api-dev-r9"`},
		{name: "protected", err: &bindingrevision.ProtectedError{Revision: 4, Reason: "it is currently active"},
			wantOutcome: rollbackConflict, wantCode: gen.REVISIONPROTECTED,
			wantMsg: "Cannot delete revision 4 because it is currently active"},
		{name: "concurrent modification", err: fmt.Errorf("%w: revision changed", bindingrevision.ErrConcurrentModification),
			wantOutcome: rollbackConflict, wantCode: gen.CONCURRENTMODIFICATION},
		{name: "anything else", err: errors.New("etcd is on fire"), wantOutcome: rollbackInternalError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outcome, body := classifyDeleteRevisionError(tt.err, bindingNotFound)
			assert.Equal(t, tt.wantOutcome, outcome)
			assert.Equal(t, tt.wantCode, body.Code)
			if tt.wantMsg != "" {
				assert.Equal(t, tt.wantMsg, body.Error)
			}
			if tt.wantOutcome == rollbackInternalError {
				assert.Empty(t, body.Error, "internal errors must not leak their message")
			}
		})
	}
}

func TestDeleteRevisionHandlers(t *testing.T) {
	const ns, binding, rev = "test-ns", "api-dev", "api-dev-r2"
	result := &bindingrevision.DeleteResult{RevisionName: rev, RevisionDisplayName: "api-v2-r2", Revision: 2,
		Binding: binding, Environment: "development", DryRun: true}
	want := gen.DeleteBindingRevisionResponse{RevisionName: rev, RevisionDisplayName: ptr.To("api-v2-r2"), Revision: 2,
		Binding: binding, Environment: "development", DryRun: true}
	req := bindingrevision.DeleteRequest{Binding: binding, DryRun: true}
	params := struct {
		Binding *string
		DryRun  *bool
	}{ptr.To(binding), ptr.To(true)}

	t.Run("ReleaseBinding", func(t *testing.T) {
		svc := releasebindingmocks.NewMockService(t)
		svc.EXPECT().DeleteReleaseBindingRevision(mock.Anything, ns, rev, req).Return(result, nil).Once()
		svc.EXPECT().DeleteReleaseBindingRevision(mock.Anything, ns, rev, bindingrevision.DeleteRequest{}).
			Return(nil, &bindingrevision.ProtectedError{Revision: 2, Reason: "it is currently active"}).Once()
		h := &Handler{services: &handlerservices.Services{ReleaseBindingService: svc}, logger: slog.Default()}

		ctx, data := audit.NewAuditContext(context.Background(), &audit.Resource{Namespace: ns, Name: rev}, audit.RequestInfo{})
		resp, err := h.DeleteReleaseBindingRevision(ctx, gen.DeleteReleaseBindingRevisionRequestObject{
			NamespaceName: ns, ReleaseBindingRevisionName: rev,
			Params: gen.DeleteReleaseBindingRevisionParams{Binding: params.Binding, DryRun: params.DryRun}})
		require.NoError(t, err)
		assert.Equal(t, gen.DeleteReleaseBindingRevision200JSONResponse(want), resp)
		assert.Equal(t, map[string]any{"dryRun": true}, data.Resource.Metadata, "a dry run is marked in the audit record")

		resp, err = h.DeleteReleaseBindingRevision(context.Background(), gen.DeleteReleaseBindingRevisionRequestObject{
			NamespaceName: ns, ReleaseBindingRevisionName: rev})
		require.NoError(t, err)
		assert.Equal(t, gen.DeleteReleaseBindingRevision409JSONResponse{RevisionDeleteConflictJSONResponse: gen.RevisionDeleteConflictJSONResponse{
			Code: gen.REVISIONPROTECTED, Error: "Cannot delete revision 2 because it is currently active"}}, resp)
	})

	t.Run("ResourceReleaseBinding", func(t *testing.T) {
		svc := resourcereleasebindingmocks.NewMockService(t)
		svc.EXPECT().DeleteResourceReleaseBindingRevision(mock.Anything, ns, rev, req).Return(result, nil).Once()
		svc.EXPECT().DeleteResourceReleaseBindingRevision(mock.Anything, ns, rev, bindingrevision.DeleteRequest{}).
			Return(nil, fmt.Errorf("%w: %q", bindingrevision.ErrRevisionNotFound, rev)).Once()
		h := &Handler{services: &handlerservices.Services{ResourceReleaseBindingService: svc}, logger: slog.Default()}

		resp, err := h.DeleteResourceReleaseBindingRevision(context.Background(), gen.DeleteResourceReleaseBindingRevisionRequestObject{
			NamespaceName: ns, ResourceReleaseBindingRevisionName: rev,
			Params: gen.DeleteResourceReleaseBindingRevisionParams{Binding: params.Binding, DryRun: params.DryRun}})
		require.NoError(t, err)
		assert.Equal(t, gen.DeleteResourceReleaseBindingRevision200JSONResponse(want), resp)

		resp, err = h.DeleteResourceReleaseBindingRevision(context.Background(), gen.DeleteResourceReleaseBindingRevisionRequestObject{
			NamespaceName: ns, ResourceReleaseBindingRevisionName: rev})
		require.NoError(t, err)
		assert.IsType(t, gen.DeleteResourceReleaseBindingRevision404JSONResponse{}, resp)
	})
}

func TestToRollbackRequest(t *testing.T) {
	req, invalid := toRollbackRequest(&gen.RollbackRequest{})
	assert.Empty(t, invalid)
	assert.Equal(t, bindingrevision.RollbackRequest{}, req, "no revision: the previously active revision (0)")

	req, invalid = toRollbackRequest(&gen.RollbackRequest{Revision: ptr.To(int64(3)), DryRun: ptr.To(true)})
	assert.Empty(t, invalid)
	assert.Equal(t, bindingrevision.RollbackRequest{Revision: 3, DryRun: true}, req)

	for _, n := range []int64{0, -2} {
		_, invalid = toRollbackRequest(&gen.RollbackRequest{Revision: ptr.To(n)})
		assert.Contains(t, invalid, "revision must be at least 1", "an explicit revision %d is not a request for the previous one", n)
	}

	_, invalid = toRollbackRequest(nil)
	assert.Equal(t, "Request body is required", invalid)

	req, invalid = toRollbackRequest(&gen.RollbackRequest{Message: ptr.To("  Payments failing  ")})
	assert.Empty(t, invalid)
	assert.Equal(t, "Payments failing", req.Message, "surrounding whitespace is dropped")

	_, invalid = toRollbackRequest(&gen.RollbackRequest{Message: ptr.To(strings.Repeat("é", 1025))})
	assert.Equal(t, "message must be at most 1024 characters", invalid, "counted in characters, not bytes")

	_, invalid = toRollbackRequest(&gen.RollbackRequest{Message: ptr.To(strings.Repeat("é", 1024))})
	assert.Empty(t, invalid)

	req, invalid = toRollbackRequest(&gen.RollbackRequest{Revision: ptr.To(int64(3)), ExpectedBindingGeneration: ptr.To(int64(12))})
	assert.Empty(t, invalid)
	assert.Equal(t, bindingrevision.RollbackRequest{Revision: 3, ExpectedBindingGeneration: 12}, req)
	for _, g := range []int64{0, -1} {
		_, invalid = toRollbackRequest(&gen.RollbackRequest{ExpectedBindingGeneration: ptr.To(g)})
		assert.Equal(t, "expectedBindingGeneration must be at least 1, or omitted", invalid)
	}
}

func TestRollbackAuditRecordsTheMessage(t *testing.T) {
	const ns, binding = "test-ns", "api-dev"
	svc := releasebindingmocks.NewMockService(t)
	svc.EXPECT().RollbackReleaseBinding(mock.Anything, ns, binding,
		bindingrevision.RollbackRequest{Revision: 1, Message: "Payments failing"}).
		Return(&bindingrevision.RollbackResult{RevisionName: binding + "-r1", Revision: 1, TargetRevision: 1}, nil)
	h := &Handler{services: &handlerservices.Services{ReleaseBindingService: svc}, logger: slog.Default()}

	ctx, data := audit.NewAuditContext(context.Background(),
		&audit.Resource{Namespace: ns, Name: binding}, audit.RequestInfo{})
	_, err := h.RollbackReleaseBinding(ctx, gen.RollbackReleaseBindingRequestObject{
		NamespaceName: ns, ReleaseBindingName: binding,
		Body: &gen.RollbackRequest{Revision: ptr.To(int64(1)), Message: ptr.To("Payments failing")}})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"dryRun": false, "revision": int64(1), "message": "Payments failing",
		"targetRevision": int64(1)}, data.Resource.Metadata)
}

// A rollback without a revision is audited with the revision the server chose
// and the one it replaced, and one limited to a previewed binding generation
// with that generation.
func TestRollbackAuditRecordsTheTargetAndTheReplacedRevision(t *testing.T) {
	const ns, binding = "test-ns", "api-dev"
	svc := resourcereleasebindingmocks.NewMockService(t)
	svc.EXPECT().RollbackResourceReleaseBinding(mock.Anything, ns, binding,
		bindingrevision.RollbackRequest{ExpectedBindingGeneration: 12}).
		Return(&bindingrevision.RollbackResult{RevisionName: binding + "-r2", Revision: 2, TargetRevision: 2,
			RevertedFrom: ptr.To(int64(5)), BindingGeneration: 12}, nil)
	h := &Handler{services: &handlerservices.Services{ResourceReleaseBindingService: svc}, logger: slog.Default()}

	ctx, data := audit.NewAuditContext(context.Background(),
		&audit.Resource{Namespace: ns, Name: binding}, audit.RequestInfo{})
	resp, err := h.RollbackResourceReleaseBinding(ctx, gen.RollbackResourceReleaseBindingRequestObject{
		NamespaceName: ns, ResourceReleaseBindingName: binding,
		Body: &gen.RollbackRequest{ExpectedBindingGeneration: ptr.To(int64(12))}})
	require.NoError(t, err)
	ok, isOK := resp.(gen.RollbackResourceReleaseBinding200JSONResponse)
	require.True(t, isOK, "got %T", resp)
	assert.Equal(t, ptr.To(int64(12)), ok.BindingGeneration)
	assert.Equal(t, map[string]any{"dryRun": false, "expectedBindingGeneration": int64(12),
		"targetRevision": int64(2), "revertedFrom": int64(5)}, data.Resource.Metadata)
}

func TestRollbackWithoutRevision(t *testing.T) {
	const ns, binding = "test-ns", "api-dev"
	noPrevious := fmt.Errorf("%w: the previously active revision has been deleted", bindingrevision.ErrNoPreviousRevision)

	t.Run("ReleaseBinding: the service resolves the previous revision", func(t *testing.T) {
		svc := releasebindingmocks.NewMockService(t)
		svc.EXPECT().RollbackReleaseBinding(mock.Anything, ns, binding, bindingrevision.RollbackRequest{DryRun: true}).
			Return(&bindingrevision.RollbackResult{RevisionName: binding + "-r1", Revision: 1, TargetRevision: 1, DryRun: true}, nil).Once()
		svc.EXPECT().RollbackReleaseBinding(mock.Anything, ns, binding, bindingrevision.RollbackRequest{}).
			Return(nil, noPrevious).Once()
		h := &Handler{services: &handlerservices.Services{ReleaseBindingService: svc}, logger: slog.Default()}

		resp, err := h.RollbackReleaseBinding(context.Background(), gen.RollbackReleaseBindingRequestObject{
			NamespaceName: ns, ReleaseBindingName: binding, Body: &gen.RollbackRequest{DryRun: ptr.To(true)}})
		require.NoError(t, err)
		assert.Equal(t, int64(1), resp.(gen.RollbackReleaseBinding200JSONResponse).TargetRevision)

		resp, err = h.RollbackReleaseBinding(context.Background(), gen.RollbackReleaseBindingRequestObject{
			NamespaceName: ns, ReleaseBindingName: binding, Body: &gen.RollbackRequest{}})
		require.NoError(t, err)
		conflict := resp.(gen.RollbackReleaseBinding409JSONResponse)
		assert.Equal(t, gen.NOPREVIOUSREVISION, conflict.Code)
		assert.Equal(t, "No previous revision to roll back to: the previously active revision has been deleted", conflict.Error)
	})

	t.Run("ResourceReleaseBinding: an explicit revision 0 is a 400", func(t *testing.T) {
		svc := resourcereleasebindingmocks.NewMockService(t)
		h := &Handler{services: &handlerservices.Services{ResourceReleaseBindingService: svc}, logger: slog.Default()}

		resp, err := h.RollbackResourceReleaseBinding(context.Background(), gen.RollbackResourceReleaseBindingRequestObject{
			NamespaceName: ns, ResourceReleaseBindingName: binding, Body: &gen.RollbackRequest{Revision: ptr.To(int64(0))}})
		require.NoError(t, err)
		assert.IsType(t, gen.RollbackResourceReleaseBinding400JSONResponse{}, resp)
	})
}

// A revision's activations reach the API as the controller recorded them.
func TestConvertRevisionKeepsActivations(t *testing.T) {
	at := metav1.NewTime(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	rev := openritiv1alpha1.ReleaseBindingRevision{
		Spec: openritiv1alpha1.ReleaseBindingRevisionSpec{Revision: 2},
		Status: openritiv1alpha1.BindingRevisionStatus{Activations: []openritiv1alpha1.RevisionActivation{
			{ActivatedAt: at, BindingGeneration: 7, ReplacedRevision: 4, Message: "payments failing"},
			{ActivatedAt: at, BindingGeneration: 2},
		}},
	}
	got, err := convert[openritiv1alpha1.ReleaseBindingRevision, gen.ReleaseBindingRevision](rev)
	require.NoError(t, err)
	require.NotNil(t, got.Status)
	require.NotNil(t, got.Status.Activations)
	acts := *got.Status.Activations
	require.Len(t, acts, 2)
	assert.Equal(t, int64(7), acts[0].BindingGeneration)
	assert.Equal(t, ptr.To(int64(4)), acts[0].ReplacedRevision)
	assert.Equal(t, ptr.To("payments failing"), acts[0].Message)
	assert.True(t, acts[0].ActivatedAt.Equal(at.Time))
	assert.Nil(t, acts[1].ReplacedRevision, "none replaced: omitted")
}
