// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package project

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/occ/resources/client/mocks"
	"github.com/openriti-platform/openriti/internal/occ/testutil"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
)

func messageIs(want string) any {
	return mock.MatchedBy(func(b gen.ProjectReleaseBinding) bool {
		if want == "" {
			return b.Metadata.Annotations == nil || (*b.Metadata.Annotations)[openritiv1alpha1.AnnotationKeyChangeMessage] == ""
		}
		return b.Metadata.Annotations != nil && (*b.Metadata.Annotations)[openritiv1alpha1.AnnotationKeyChangeMessage] == want
	})
}

func TestDeploy_Message(t *testing.T) {
	pipeline := func(mc *mocks.MockInterface) {
		mc.EXPECT().GetProjectDeploymentPipeline(mock.Anything, "acme", "shop").
			Return(makePipeline(promotionPath("dev", "staging")), nil)
	}
	existing := func(env, release string) *gen.ProjectReleaseBindingList {
		return &gen.ProjectReleaseBindingList{Items: []gen.ProjectReleaseBinding{bindingFor("shop-"+env, "shop", env, ptr(release))}}
	}

	t.Run("promote records the message on the binding it updates", func(t *testing.T) {
		mc := mocks.NewMockInterface(t)
		pipeline(mc)
		mc.EXPECT().ListProjectReleaseBindings(mock.Anything, "acme", mock.Anything).Return(existing("staging", "shop-old"), nil).Maybe()
		mc.EXPECT().UpdateProjectReleaseBinding(mock.Anything, "acme", "shop-staging", messageIs("Add the shared cache")).
			Return(&gen.ProjectReleaseBinding{Metadata: gen.ObjectMeta{Name: "shop-staging"}}, nil)
		testutil.CaptureStdout(t, func() {
			require.NoError(t, New(mc).Deploy(DeployParams{Namespace: "acme", ProjectName: "shop", To: "staging",
				Release: "shop-new", Message: "Add the shared cache"}))
		})
	})

	t.Run("a first deploy records the message on the binding it creates", func(t *testing.T) {
		mc := mocks.NewMockInterface(t)
		pipeline(mc)
		mc.EXPECT().ListProjectReleaseBindings(mock.Anything, "acme", mock.Anything).Return(&gen.ProjectReleaseBindingList{}, nil)
		mc.EXPECT().CreateProjectReleaseBinding(mock.Anything, "acme", messageIs("First cut")).
			Return(&gen.ProjectReleaseBinding{Metadata: gen.ObjectMeta{Name: "shop-dev"}}, nil)
		testutil.CaptureStdout(t, func() {
			require.NoError(t, New(mc).Deploy(DeployParams{Namespace: "acme", ProjectName: "shop", Message: "First cut"}))
		})
	})

	t.Run("a message longer than a revision keeps is refused before any call", func(t *testing.T) {
		err := New(mocks.NewMockInterface(t)).Deploy(DeployParams{Namespace: "acme", ProjectName: "shop",
			Message: strings.Repeat("x", 1025)})
		require.ErrorContains(t, err, "--message must be at most 1024 characters")
	})

	t.Run("deploy has a -m flag", func(t *testing.T) {
		f := newDeployCmd(errFactory("unused")).Flags().Lookup("message")
		require.NotNil(t, f)
		assert.Equal(t, "m", f.Shorthand)
	})
}
