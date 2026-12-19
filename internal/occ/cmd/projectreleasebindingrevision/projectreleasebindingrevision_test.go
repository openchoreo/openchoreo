// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package projectreleasebindingrevision

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/openriti-platform/openriti/internal/occ/cmd/config"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
	"github.com/openriti-platform/openriti/internal/occ/resources/client/mocks"
	"github.com/openriti-platform/openriti/internal/occ/testutil"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
)

const (
	testNS      = "ns"
	testBinding = "db-dev"
)

func mockFactory(mc *mocks.MockInterface) client.NewClientFunc {
	return func() (client.Interface, error) { return mc, nil }
}

func errFactory(msg string) client.NewClientFunc {
	return func() (client.Interface, error) { return nil, fmt.Errorf("%s", msg) }
}

func expectHistory(mc *mocks.MockInterface) {
	spec := &gen.ProjectReleaseBindingSpec{Environment: "dev"}
	spec.Owner.ProjectName = "db"
	mc.EXPECT().GetProjectReleaseBinding(mock.Anything, testNS, testBinding).
		Return(&gen.ProjectReleaseBinding{Metadata: gen.ObjectMeta{Name: testBinding}, Spec: spec}, nil)

	rev := func(n int64, release, health string, active, knownGood bool) gen.ProjectReleaseBindingRevision {
		created := time.Now().Add(-time.Duration(n) * time.Hour)
		h := gen.BindingRevisionStatusHealth(health)
		r := gen.ProjectReleaseBindingRevision{
			Metadata: gen.ObjectMeta{Name: fmt.Sprintf("%s-r%d", testBinding, n), CreationTimestamp: &created},
			Spec:     gen.ProjectReleaseBindingRevisionSpec{Revision: n, Cause: "Deploy", SnapshotHash: "h"},
			Status:   &gen.BindingRevisionStatus{Health: &h, Active: &active, KnownGood: &knownGood},
		}
		r.Spec.BindingSpec.Owner.ProjectName = "db"
		r.Spec.BindingSpec.ProjectRelease = &release
		return r
	}
	mc.EXPECT().ListProjectReleaseBindingRevisions(mock.Anything, testNS, mock.MatchedBy(func(p *gen.ListProjectReleaseBindingRevisionsParams) bool {
		return p.Project == "db" && p.Environment != nil && *p.Environment == "dev"
	})).Return(&gen.ProjectReleaseBindingRevisionList{Items: []gen.ProjectReleaseBindingRevision{
		rev(2, "db-bbb", "Healthy", true, false),
		rev(1, "db-aaa", "Healthy", false, true),
	}}, nil)
}

func TestNewProjectReleaseBindingRevisionCmd(t *testing.T) {
	cmd := NewProjectReleaseBindingRevisionCmd(errFactory("unused"))
	assert.Equal(t, "projectreleasebindingrevision", cmd.Use)
	assert.ElementsMatch(t, []string{"projectreleasebindingrevisions", "prbr", "prbrs"}, cmd.Aliases)

	names := make([]string, 0, len(cmd.Commands()))
	for _, sub := range cmd.Commands() {
		names = append(names, sub.Name())
	}
	assert.ElementsMatch(t, []string{"list", "get", "delete"}, names)
}

func TestCmds_FactoryError(t *testing.T) {
	for name, run := range map[string]func() error{
		"list": func() error { c := newListCmd(errFactory("factory failed")); return c.RunE(c, nil) },
		"get":  func() error { c := newGetCmd(errFactory("factory failed")); return c.RunE(c, nil) },
	} {
		assert.EqualError(t, run(), "factory failed", name)
	}
}

func TestListCmd(t *testing.T) {
	mc := mocks.NewMockInterface(t)
	expectHistory(mc)

	cmd := newListCmd(mockFactory(mc))
	require.NoError(t, cmd.ParseFlags([]string{"-n", testNS, "--binding", testBinding}))
	out := testutil.CaptureStdout(t, func() { require.NoError(t, cmd.RunE(cmd, nil)) })

	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.Len(t, lines, 3)
	assert.Equal(t, []string{"db-r2", "Deploy", "Healthy", "true", "false", "2h"}, strings.Fields(lines[1]))
}

func TestList_BindingNotFound(t *testing.T) {
	mc := mocks.NewMockInterface(t)
	mc.EXPECT().GetProjectReleaseBinding(mock.Anything, testNS, "missing").Return(nil, nil)

	err := New(mc).List(ListParams{Namespace: testNS, Binding: "missing"})
	assert.EqualError(t, err, `project release binding "missing" not found in namespace "ns"`)
}

func TestGet(t *testing.T) {
	t.Run("yaml", func(t *testing.T) {
		mc := mocks.NewMockInterface(t)
		expectHistory(mc)
		out := testutil.CaptureStdout(t, func() {
			require.NoError(t, New(mc).Get(GetParams{Namespace: testNS, Binding: testBinding, Revision: 1, Output: "yaml"}))
		})
		assert.Contains(t, out, "projectRelease: db-aaa")
	})

	t.Run("not found", func(t *testing.T) {
		mc := mocks.NewMockInterface(t)
		expectHistory(mc)
		err := New(mc).Get(GetParams{Namespace: testNS, Binding: testBinding, Revision: 7, Output: "table"})
		assert.EqualError(t, err, `revision 7 of project release binding "db-dev" not found`)
	})
}

// Without --binding, list shows every project binding's revisions, with each
// revision's project, binding and environment; --project and --environment
// narrow it.
func TestList_AllBindings(t *testing.T) {
	binding := func(name, project, environment string) gen.ProjectReleaseBinding {
		spec := &gen.ProjectReleaseBindingSpec{Environment: environment}
		spec.Owner.ProjectName = project
		return gen.ProjectReleaseBinding{Metadata: gen.ObjectMeta{Name: name}, Spec: spec}
	}
	rev := func(project, release string) gen.ProjectReleaseBindingRevision {
		created := time.Now().Add(-time.Hour)
		h := gen.BindingRevisionStatusHealth("Healthy")
		active, knownGood := true, true
		r := gen.ProjectReleaseBindingRevision{
			Metadata: gen.ObjectMeta{Name: "x-r1", CreationTimestamp: &created},
			Spec:     gen.ProjectReleaseBindingRevisionSpec{Revision: 1, Cause: "Deploy", SnapshotHash: "h"},
			Status:   &gen.BindingRevisionStatus{Health: &h, Active: &active, KnownGood: &knownGood},
		}
		r.Spec.BindingSpec.Owner.ProjectName = project
		r.Spec.BindingSpec.ProjectRelease = &release
		return r
	}
	revisionsOf := func(mc *mocks.MockInterface, project, env string) {
		mc.EXPECT().ListProjectReleaseBindingRevisions(mock.Anything, testNS, mock.MatchedBy(func(p *gen.ListProjectReleaseBindingRevisionsParams) bool {
			return p.Project == project && p.Environment != nil && *p.Environment == env
		})).Return(&gen.ProjectReleaseBindingRevisionList{Items: []gen.ProjectReleaseBindingRevision{rev(project, project+"-"+env)}}, nil)
	}

	t.Run("every binding of every project", func(t *testing.T) {
		mc := mocks.NewMockInterface(t)
		mc.EXPECT().ListProjectReleaseBindings(mock.Anything, testNS, mock.MatchedBy(func(p *gen.ListProjectReleaseBindingsParams) bool {
			return p.Project == nil
		})).Return(&gen.ProjectReleaseBindingList{Items: []gen.ProjectReleaseBinding{
			binding("shop-prod", "shop", "production"),
			binding("shop-dev", "shop", "dev"),
			binding("finance-dev", "finance", "dev"),
		}}, nil)
		revisionsOf(mc, "shop", "dev")
		revisionsOf(mc, "shop", "production")
		revisionsOf(mc, "finance", "dev")

		out := testutil.CaptureStdout(t, func() { require.NoError(t, New(mc).List(ListParams{Namespace: testNS})) })
		lines := strings.Split(strings.TrimSpace(out), "\n")
		require.Len(t, lines, 4)
		assert.Equal(t, []string{"PROJECT", "BINDING", "ENVIRONMENT", "NAME"}, strings.Fields(lines[0])[:4])
		assert.Equal(t, []string{"finance", "finance-dev", "dev", "finance-r1"}, strings.Fields(lines[1])[:4])
		assert.Equal(t, []string{"shop", "shop-dev", "dev", "shop-r1"}, strings.Fields(lines[2])[:4])
		assert.Equal(t, []string{"shop", "shop-prod", "production", "shop-r1"}, strings.Fields(lines[3])[:4])
	})

	t.Run("one project in one environment", func(t *testing.T) {
		mc := mocks.NewMockInterface(t)
		mc.EXPECT().ListProjectReleaseBindings(mock.Anything, testNS, mock.MatchedBy(func(p *gen.ListProjectReleaseBindingsParams) bool {
			return p.Project != nil && *p.Project == "shop"
		})).Return(&gen.ProjectReleaseBindingList{Items: []gen.ProjectReleaseBinding{
			binding("shop-prod", "shop", "production"),
			binding("shop-dev", "shop", "dev"),
		}}, nil)
		revisionsOf(mc, "shop", "dev")

		out := testutil.CaptureStdout(t, func() {
			require.NoError(t, New(mc).List(ListParams{Namespace: testNS, Project: "shop", Environment: "dev"}))
		})
		lines := strings.Split(strings.TrimSpace(out), "\n")
		require.Len(t, lines, 2)
		assert.Equal(t, []string{"BINDING", "ENVIRONMENT", "NAME"}, strings.Fields(lines[0])[:3],
			"the project column is left out when the list is of one project")
		assert.Equal(t, []string{"shop-dev", "dev", "shop-r1"}, strings.Fields(lines[1])[:3])
	})
}

func TestListCmd_HasNoResourceFilter(t *testing.T) {
	cmd := newListCmd(errFactory("unused"))
	assert.NotNil(t, cmd.Flags().Lookup("project"))
	assert.NotNil(t, cmd.Flags().Lookup("environment"))
	assert.Nil(t, cmd.Flags().Lookup("resource"))
	assert.Nil(t, cmd.Flags().Lookup("component"))
}

func TestCmd_Aliases(t *testing.T) {
	cmd := NewProjectReleaseBindingRevisionCmd(errFactory("unused"))
	assert.Equal(t, "projectreleasebindingrevision", cmd.Name())
	assert.ElementsMatch(t, []string{"projectreleasebindingrevisions", "prbr", "prbrs"}, cmd.Aliases)
}

func TestListCmd_SkipsContextDefaults(t *testing.T) {
	cmd := newListCmd(errFactory("unused"))
	_, skip := cmd.Annotations[config.SkipContextDefaultsAnnotation]
	assert.True(t, skip)
}

func TestDelete_WithYes(t *testing.T) {
	mc := mocks.NewMockInterface(t)
	expectHistory(mc)
	params := func(dryRun bool) any {
		return mock.MatchedBy(func(p *gen.DeleteProjectReleaseBindingRevisionParams) bool {
			return p.Binding != nil && *p.Binding == testBinding && p.DryRun != nil && *p.DryRun == dryRun
		})
	}
	mc.EXPECT().DeleteProjectReleaseBindingRevision(mock.Anything, testNS, "db-dev-r1", params(true)).
		Return(&gen.DeleteBindingRevisionResponse{RevisionName: "db-dev-r1", Revision: 1, DryRun: true}, nil).Once()
	mc.EXPECT().DeleteProjectReleaseBindingRevision(mock.Anything, testNS, "db-dev-r1", params(false)).
		Return(&gen.DeleteBindingRevisionResponse{RevisionName: "db-dev-r1", Revision: 1}, nil).Once()

	r := New(mc)
	r.confirm = func(io.Writer, string) (bool, error) { t.Fatal("--yes must not ask"); return false, nil }
	out := testutil.CaptureStdout(t, func() {
		require.NoError(t, r.Delete(DeleteParams{Namespace: testNS, Binding: testBinding, Revision: 1, Yes: true}))
	})
	assert.Contains(t, out, "Successfully deleted revision 1: db-r1")
}

func TestDelete_NotFound(t *testing.T) {
	mc := mocks.NewMockInterface(t)
	expectHistory(mc)
	err := New(mc).Delete(DeleteParams{Namespace: testNS, Binding: testBinding, Revision: 5})
	require.ErrorContains(t, err, "not found; it may have been deleted")
}
