// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package projectreleasebinding

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/bindingrevision"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/projectreleasebinding/mocks"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/testutil"
)

// The delete acts only on the revision the check was made against: the
// wrapper passes its UID on.
func TestDeleteProjectReleaseBindingRevision_PinsTheAuthorizedRevision(t *testing.T) {
	rev := &openritiv1alpha1.ProjectReleaseBindingRevision{
		ObjectMeta: metav1.ObjectMeta{Name: "my-prb-r1", Namespace: testNamespace, UID: "uid-r1"},
		Spec: openritiv1alpha1.ProjectReleaseBindingRevisionSpec{
			Revision: 1,
			BindingSpec: openritiv1alpha1.ProjectReleaseBindingSpec{
				Owner:       openritiv1alpha1.ProjectReleaseBindingOwner{ProjectName: testProjectName},
				Environment: "dev",
			},
		},
	}
	mockSvc := mocks.NewMockService(t)
	mockSvc.On("GetProjectReleaseBindingRevision", mock.Anything, testNamespace, rev.Name).Return(rev, nil)
	want := &bindingrevision.DeleteResult{RevisionName: rev.Name, Revision: 1}
	mockSvc.On("DeleteProjectReleaseBindingRevision", mock.Anything, testNamespace, rev.Name,
		bindingrevision.DeleteRequest{DryRun: true, RevisionUID: "uid-r1"}).Return(want, nil)

	got, err := newAuthzSvc(testutil.AllowPDP(), mockSvc).DeleteProjectReleaseBindingRevision(testutil.AuthzContext(),
		testNamespace, rev.Name, bindingrevision.DeleteRequest{DryRun: true})
	require.NoError(t, err)
	require.Equal(t, want, got)
}

// A malformed cursor is the caller's error (400), not a server failure.
func TestListProjectReleaseBindingRevisions_MalformedCursorIsAValidationError(t *testing.T) {
	mockSvc := mocks.NewMockService(t)

	_, err := newAuthzSvc(testutil.AllowPDP(), mockSvc).ListProjectReleaseBindingRevisions(testutil.AuthzContext(),
		testNamespace, testProjectName, "", "", services.ListOptions{Limit: 2, Cursor: "invalid!"})

	_, ok := errors.AsType[*services.ValidationError](err)
	require.True(t, ok, "want a validation error, got %v", err)
}
