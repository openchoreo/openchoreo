// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package bindingrevision

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

// TestRollbackPreconditionAgainstAPIServer checks the guard against a deploy
// landing between a rollback preview and its apply on a real apiserver, which
// the fake client cannot show: it does not keep metadata.generation, on which
// the guard rests. A deploy moves the generation and a status or annotation
// write does not, so CheckExpectedGeneration refuses only a binding whose spec
// changed, and WriteSpec turns a spec change that lands after that check into
// a conflict instead of overwriting it.
func TestRollbackPreconditionAgainstAPIServer(t *testing.T) {
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
		BinaryAssetsDirectory: filepath.Join("..", "..", "..", "..", "bin", "tools", "k8s",
			fmt.Sprintf("1.36.0-%s-%s", runtime.GOOS, runtime.GOARCH)),
	}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = env.Stop() })

	scheme := k8sruntime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, openchoreov1alpha1.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	ctx := context.Background()

	binding := &openchoreov1alpha1.ReleaseBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "web-development", Namespace: "default"},
		Spec: openchoreov1alpha1.ReleaseBindingSpec{
			Owner:       openchoreov1alpha1.ReleaseBindingOwner{ProjectName: "shop", ComponentName: "web"},
			Environment: "development",
			ReleaseName: "web-r1",
		},
	}
	require.NoError(t, c.Create(ctx, binding))
	get := func() *openchoreov1alpha1.ReleaseBinding {
		t.Helper()
		b := &openchoreov1alpha1.ReleaseBinding{}
		require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(binding), b))
		return b
	}
	deploy := func(release string) {
		t.Helper()
		b := get()
		b.Spec.ReleaseName = release
		require.NoError(t, c.Update(ctx, b))
	}
	rollbackTo := func(read *openchoreov1alpha1.ReleaseBinding, release string, dryRun bool) error {
		spec := *read.Spec.DeepCopy()
		spec.ReleaseName = release
		return WriteSpec(ctx, c, read, spec, "r2 broke checkout", dryRun)
	}

	t.Run("status and annotation writes keep the generation", func(t *testing.T) {
		before := get().Generation
		b := get()
		b.Status.HighestRevision = 3
		require.NoError(t, c.Status().Update(ctx, b))
		b = get()
		b.Annotations = map[string]string{"example.com/note": "x"}
		require.NoError(t, c.Update(ctx, b))
		require.Equal(t, before, get().Generation)
	})

	t.Run("a deploy after the preview is refused before any write", func(t *testing.T) {
		preview := get()
		deploy("web-r2")
		err := CheckExpectedGeneration(get(), "release binding", preview.Generation)
		require.ErrorIs(t, err, ErrBindingChanged)
		require.Equal(t, "web-r2", get().Spec.ReleaseName)
	})

	t.Run("a deploy after the check conflicts and is kept", func(t *testing.T) {
		checked := get()
		require.NoError(t, CheckExpectedGeneration(checked, "release binding", checked.Generation))
		deploy("web-r3")
		err := rollbackTo(checked, "web-r1", false)
		require.True(t, apierrors.IsConflict(err), "want a conflict, got %v", err)
		require.Equal(t, "web-r3", get().Spec.ReleaseName)
	})

	t.Run("a status write after the check is retried and the rollback applied", func(t *testing.T) {
		// Deployed here, so the rollback changes the spec when run alone too.
		deploy("web-r4")
		checked := get()
		b := get()
		b.Status.HighestRevision = 9
		require.NoError(t, c.Status().Update(ctx, b))
		require.NoError(t, rollbackTo(checked, "web-r1", false))
		after := get()
		require.Equal(t, "web-r1", after.Spec.ReleaseName)
		require.Equal(t, checked.Generation+1, after.Generation)

		// A client that lost the response and sends the same apply again is
		// refused: the rollback it asked for already moved the generation.
		require.ErrorIs(t, CheckExpectedGeneration(after, "release binding", checked.Generation), ErrBindingChanged)
	})

	t.Run("a GitOps tool taking the binding over after the check is refused on retry", func(t *testing.T) {
		deploy("web-r5")
		checked := get()
		b := get()
		b.Labels = map[string]string{
			labelKeyFluxKustomizationName:      "apps",
			labelKeyFluxKustomizationNamespace: "flux-system",
		}
		require.NoError(t, c.Update(ctx, b))
		require.Equal(t, checked.Generation, get().Generation)

		err := rollbackTo(checked, "web-r1", false)
		require.ErrorIs(t, err, ErrGitOpsManaged)
		require.Equal(t, "web-r5", get().Spec.ReleaseName)

		b = get()
		b.Labels = nil
		require.NoError(t, c.Update(ctx, b))
	})

	t.Run("a dry run persists nothing and keeps the generation", func(t *testing.T) {
		before := get()
		require.NoError(t, rollbackTo(before, "web-r9", true))
		after := get()
		require.Equal(t, before.Generation, after.Generation)
		require.Equal(t, before.Spec.ReleaseName, after.Spec.ReleaseName)
	})
}
