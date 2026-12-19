// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package projectreleasebinding

import (
	"sort"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/controller/renderedrelease"
	projectpipeline "github.com/openchoreo/openchoreo/internal/pipeline/project"
	"github.com/openchoreo/openchoreo/internal/revision"
)

// Revision history for ProjectReleaseBindings: every spec the binding deploys
// in Manage mode is recorded as a ProjectReleaseBindingRevision, and pinning an
// earlier ProjectRelease again (a rollback) makes its revision active again.
// envtest runs no RenderedRelease controller, so the specs write the
// RenderedRelease status the data plane would report.
var _ = Describe("ProjectReleaseBinding controller — revisions", func() {
	var reconciler *Reconciler

	BeforeEach(func() {
		reconciler = &Reconciler{
			Client:               k8sClient,
			Scheme:               k8sClient.Scheme(),
			Pipeline:             projectpipeline.NewPipeline(),
			RevisionHistoryLimit: 10,
			// Known-good on the first Healthy observation, so a spec does not
			// have to wait out the default window.
			RevisionKnownGoodWindow: 0,
		}
	})

	// setup creates the Project, DataPlane, Environment and two ProjectReleases
	// (a and b) the binding can pin, each rendering the mandatory cell
	// namespace plus one ConfigMap, and returns the environment's name. Every
	// spec uses its own project, so the RenderedRelease names -- built from the
	// project and environment -- never collide.
	setup := func(project string) string {
		GinkgoHelper()
		p := &openchoreov1alpha1.Project{
			ObjectMeta: metav1.ObjectMeta{Name: project, Namespace: "default"},
			Spec: openchoreov1alpha1.ProjectSpec{
				DeploymentPipelineRef: openchoreov1alpha1.DeploymentPipelineRef{Name: "default"},
				Type:                  openchoreov1alpha1.ProjectTypeRef{Name: "default"},
			},
		}
		Expect(k8sClient.Create(ctx, p)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, p) })

		dp := &openchoreov1alpha1.DataPlane{ObjectMeta: metav1.ObjectMeta{Name: project + "-dp", Namespace: "default"}}
		Expect(k8sClient.Create(ctx, dp)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, dp) })

		env := &openchoreov1alpha1.Environment{
			ObjectMeta: metav1.ObjectMeta{Name: project + "-env", Namespace: "default"},
			Spec: openchoreov1alpha1.EnvironmentSpec{
				DataPlaneRef: &openchoreov1alpha1.DataPlaneRef{Kind: openchoreov1alpha1.DataPlaneRefKindDataPlane, Name: dp.Name},
			},
		}
		Expect(k8sClient.Create(ctx, env)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, env) })

		for _, suffix := range []string{"a", "b"} {
			release := &openchoreov1alpha1.ProjectRelease{
				ObjectMeta: metav1.ObjectMeta{Name: project + "-" + suffix, Namespace: "default"},
				Spec: openchoreov1alpha1.ProjectReleaseSpec{
					Owner: openchoreov1alpha1.ProjectReleaseOwner{ProjectName: project},
					ProjectType: openchoreov1alpha1.ProjectReleaseProjectType{
						Kind: openchoreov1alpha1.ProjectTypeRefKindProjectType,
						Name: "default",
						Spec: openchoreov1alpha1.ProjectTypeSpec{
							Resources: []openchoreov1alpha1.ResourceTemplate{
								{ID: "cell-namespace", Template: &runtime.RawExtension{
									Raw: []byte(`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"${metadata.namespace}"}}`),
								}},
								{ID: "settings", Template: &runtime.RawExtension{
									Raw: []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"settings-` + suffix +
										`","namespace":"${metadata.namespace}"}}`),
								}},
							},
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, release)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, release) })
		}
		return env.Name
	}

	makeBinding := func(project, env string, mutate func(*openchoreov1alpha1.ProjectReleaseBinding)) *openchoreov1alpha1.ProjectReleaseBinding {
		GinkgoHelper()
		b := &openchoreov1alpha1.ProjectReleaseBinding{
			ObjectMeta: metav1.ObjectMeta{
				Name:       project + "-binding",
				Namespace:  "default",
				Finalizers: []string{ProjectReleaseBindingFinalizer},
			},
			Spec: openchoreov1alpha1.ProjectReleaseBindingSpec{
				Owner:          openchoreov1alpha1.ProjectReleaseBindingOwner{ProjectName: project},
				Environment:    env,
				ProjectRelease: project + "-a",
			},
		}
		if mutate != nil {
			mutate(b)
		}
		Expect(k8sClient.Create(ctx, b)).To(Succeed())
		DeferCleanup(func() {
			_ = k8sClient.Get(ctx, client.ObjectKeyFromObject(b), b)
			b.Finalizers = nil
			_ = k8sClient.Update(ctx, b)
			_ = k8sClient.Delete(ctx, b)
		})
		return b
	}

	fetch := func(b *openchoreov1alpha1.ProjectReleaseBinding) *openchoreov1alpha1.ProjectReleaseBinding {
		GinkgoHelper()
		out := &openchoreov1alpha1.ProjectReleaseBinding{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(b), out)).To(Succeed())
		return out
	}

	reconcileBinding := func(b *openchoreov1alpha1.ProjectReleaseBinding) *openchoreov1alpha1.ProjectReleaseBinding {
		GinkgoHelper()
		_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(b)})
		Expect(err).NotTo(HaveOccurred())
		return fetch(b)
	}

	updateBinding := func(b *openchoreov1alpha1.ProjectReleaseBinding, mutate func(*openchoreov1alpha1.ProjectReleaseBinding)) {
		GinkgoHelper()
		live := fetch(b)
		mutate(live)
		Expect(k8sClient.Update(ctx, live)).To(Succeed())
	}

	listRevisions := func(b *openchoreov1alpha1.ProjectReleaseBinding) []openchoreov1alpha1.ProjectReleaseBindingRevision {
		GinkgoHelper()
		list := &openchoreov1alpha1.ProjectReleaseBindingRevisionList{}
		Expect(k8sClient.List(ctx, list, client.InNamespace("default"),
			client.MatchingLabels{revision.LabelKeyBindingUID: string(fetch(b).UID)})).To(Succeed())
		sort.Slice(list.Items, func(i, j int) bool { return list.Items[i].Spec.Revision < list.Items[j].Spec.Revision })
		return list.Items
	}

	getRevision := func(name string) *openchoreov1alpha1.ProjectReleaseBindingRevision {
		GinkgoHelper()
		rev := &openchoreov1alpha1.ProjectReleaseBindingRevision{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "default", Name: name}, rev)).To(Succeed())
		return rev
	}

	// reportHealthy writes the status the RenderedRelease controller would once
	// the data plane applied the binding's resources and found them healthy.
	reportHealthy := func(b *openchoreov1alpha1.ProjectReleaseBinding) {
		GinkgoHelper()
		live := fetch(b)
		rr := &openchoreov1alpha1.RenderedRelease{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "default", Name: makeRenderedReleaseName(live)}, rr)).To(Succeed())
		apimeta.SetStatusCondition(&rr.Status.Conditions, metav1.Condition{
			Type: renderedrelease.ConditionResourcesApplied, Status: metav1.ConditionTrue,
			Reason: "Applied", ObservedGeneration: rr.Generation,
		})
		rr.Status.Resources = []openchoreov1alpha1.RenderedManifestStatus{
			{ID: "cell-namespace", Version: "v1", Kind: "Namespace", Name: live.Status.Namespace,
				HealthStatus: openchoreov1alpha1.HealthStatusHealthy},
			{ID: "settings", Version: "v1", Kind: "ConfigMap", Name: "settings", Namespace: live.Status.Namespace,
				HealthStatus: openchoreov1alpha1.HealthStatusHealthy},
		}
		Expect(k8sClient.Status().Update(ctx, rr)).To(Succeed())
	}

	It("records a revision per deployed spec and makes an earlier one active again on rollback", func() {
		env := setup("rev-history")
		b := makeBinding("rev-history", env, nil)

		By("recording r1 with cause Deploy on the first reconcile, Progressing until the data plane reports")
		live := reconcileBinding(b)
		Expect(live.Status.CurrentRevision).To(Equal("rev-history-binding-r1"))
		Expect(live.Status.HighestRevision).To(Equal(int64(1)))
		r1 := getRevision("rev-history-binding-r1")
		Expect(r1.Spec.Cause).To(Equal(openchoreov1alpha1.RevisionCauseDeploy))
		Expect(r1.Spec.BindingSpec.ProjectRelease).To(Equal("rev-history-a"))
		Expect(r1.Status.Active).To(BeTrue())
		Expect(r1.Status.Health).To(Equal(openchoreov1alpha1.RevisionHealthProgressing))
		owner := metav1.GetControllerOf(r1)
		Expect(owner).NotTo(BeNil())
		Expect(owner.Kind).To(Equal("ProjectReleaseBinding"))
		Expect(owner.UID).To(Equal(live.UID))

		By("marking r1 Healthy and known-good once its resources are ready")
		reportHealthy(b)
		reconcileBinding(b)
		r1 = getRevision("rev-history-binding-r1")
		Expect(r1.Status.Health).To(Equal(openchoreov1alpha1.RevisionHealthHealthy))
		Expect(r1.Status.KnownGood).To(BeTrue())

		By("recording r2 when release b is pinned, deactivating r1")
		updateBinding(b, func(x *openchoreov1alpha1.ProjectReleaseBinding) { x.Spec.ProjectRelease = "rev-history-b" })
		live = reconcileBinding(b)
		Expect(live.Status.CurrentRevision).To(Equal("rev-history-binding-r2"))
		r2 := getRevision("rev-history-binding-r2")
		Expect(r2.Spec.Cause).To(Equal(openchoreov1alpha1.RevisionCauseDeploy))
		Expect(r2.Status.Active).To(BeTrue())
		Expect(r2.Status.Health).To(Equal(openchoreov1alpha1.RevisionHealthProgressing),
			"the RenderedRelease's health still describes release a")
		r1 = getRevision("rev-history-binding-r1")
		Expect(r1.Status.Active).To(BeFalse())
		Expect(r1.Status.KnownGood).To(BeTrue(), "known-good outlives being replaced")

		By("recording nothing when only the history limit changes")
		updateBinding(b, func(x *openchoreov1alpha1.ProjectReleaseBinding) { x.Spec.RevisionHistoryLimit = ptr.To[int32](5) })
		reconcileBinding(b)
		Expect(listRevisions(b)).To(HaveLen(2))

		By("making r1 active again, creating nothing, when release a is pinned again with a reason")
		updateBinding(b, func(x *openchoreov1alpha1.ProjectReleaseBinding) {
			x.Spec.ProjectRelease = "rev-history-a"
			x.Annotations = map[string]string{openchoreov1alpha1.AnnotationKeyChangeMessage: "b broke the shared cache"}
		})
		live = reconcileBinding(b)
		Expect(listRevisions(b)).To(HaveLen(2), "a rollback creates no revision")
		Expect(live.Status.CurrentRevision).To(Equal("rev-history-binding-r1"))
		Expect(live.Status.HighestRevision).To(Equal(int64(2)))
		r1 = getRevision("rev-history-binding-r1")
		Expect(r1.Status.Active).To(BeTrue())
		Expect(getRevision("rev-history-binding-r2").Status.Active).To(BeFalse())
		Expect(r1.Annotations[revision.AnnotationKeyPreviousRevision]).To(Equal("2"))
		Expect(r1.Status.Activations).NotTo(BeEmpty())
		latest := r1.Status.Activations[0]
		Expect(latest.BindingGeneration).To(Equal(live.Generation))
		Expect(latest.ReplacedRevision).To(Equal(int64(2)))
		Expect(latest.Message).To(Equal("b broke the shared cache"))
	})

	It("keeps old revisions down to the Environment's projectRevisionHistoryLimit", func() {
		env := setup("rev-limit")
		e := &openchoreov1alpha1.Environment{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "default", Name: env}, e)).To(Succeed())
		e.Spec.ProjectRevisionHistoryLimit = ptr.To[int32](0)
		// The component and resource limits apply to other binding kinds.
		e.Spec.ComponentRevisionHistoryLimit = ptr.To[int32](7)
		e.Spec.ResourceRevisionHistoryLimit = ptr.To[int32](7)
		Expect(k8sClient.Update(ctx, e)).To(Succeed())

		b := makeBinding("rev-limit", env, nil)
		reconcileBinding(b)
		updateBinding(b, func(x *openchoreov1alpha1.ProjectReleaseBinding) { x.Spec.ProjectRelease = "rev-limit-b" })
		reconcileBinding(b)

		revs := listRevisions(b)
		Expect(revs).To(HaveLen(1), "a limit of 0 keeps only the active revision")
		Expect(revs[0].Name).To(Equal("rev-limit-binding-r2"))
		Expect(revs[0].Status.Active).To(BeTrue())
	})

	It("fails the revision whose release cannot be rendered", func() {
		env := setup("rev-fail")
		broken := &openchoreov1alpha1.ProjectRelease{
			ObjectMeta: metav1.ObjectMeta{Name: "rev-fail-broken", Namespace: "default"},
			Spec: openchoreov1alpha1.ProjectReleaseSpec{
				Owner: openchoreov1alpha1.ProjectReleaseOwner{ProjectName: "rev-fail"},
				ProjectType: openchoreov1alpha1.ProjectReleaseProjectType{
					Kind: openchoreov1alpha1.ProjectTypeRefKindProjectType,
					Name: "default",
					// No cell namespace: the controller refuses to emit it.
					Spec: openchoreov1alpha1.ProjectTypeSpec{
						Resources: []openchoreov1alpha1.ResourceTemplate{{ID: "settings", Template: &runtime.RawExtension{
							Raw: []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"settings"}}`),
						}}},
					},
				},
			},
		}
		Expect(k8sClient.Create(ctx, broken)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, broken) })

		b := makeBinding("rev-fail", env, func(x *openchoreov1alpha1.ProjectReleaseBinding) {
			x.Spec.ProjectRelease = "rev-fail-broken"
		})
		live := reconcileBinding(b)
		Expect(apimeta.IsStatusConditionFalse(live.Status.Conditions, string(ConditionSynced))).To(BeTrue())
		r1 := getRevision("rev-fail-binding-r1")
		Expect(r1.Status.Health).To(Equal(openchoreov1alpha1.RevisionHealthFailed))
		Expect(r1.Status.KnownGood).To(BeFalse())
	})

	It("records no revision for an unpinned binding", func() {
		env := setup("rev-unpinned")
		b := makeBinding("rev-unpinned", env, func(x *openchoreov1alpha1.ProjectReleaseBinding) {
			x.Spec.ProjectRelease = ""
		})
		live := reconcileBinding(b)
		Expect(listRevisions(b)).To(BeEmpty())
		Expect(live.Status.CurrentRevision).To(BeEmpty())
	})

	It("records no revision in Observe mode, which applies nothing", func() {
		env := setup("rev-observe")
		b := makeBinding("rev-observe", env, func(x *openchoreov1alpha1.ProjectReleaseBinding) {
			x.Spec.Mode = openchoreov1alpha1.BindingModeObserve
			x.Spec.ProjectRelease = ""
			x.Spec.Observe = &openchoreov1alpha1.ProjectReleaseBindingObserve{Namespace: "existing-ns"}
		})
		live := reconcileBinding(b)
		Expect(listRevisions(b)).To(BeEmpty())
		Expect(live.Status.CurrentRevision).To(BeEmpty())
		Expect(live.Status.HighestRevision).To(BeZero())
	})

	It("rejects a change to a recorded revision's spec", func() {
		env := setup("rev-immutable")
		b := makeBinding("rev-immutable", env, nil)
		reconcileBinding(b)

		r1 := getRevision("rev-immutable-binding-r1")
		r1.Spec.BindingSpec.ProjectRelease = "rev-immutable-b"
		err := k8sClient.Update(ctx, r1)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("revision spec is immutable"))

		empty := &openchoreov1alpha1.ProjectReleaseBindingRevision{
			ObjectMeta: metav1.ObjectMeta{Name: "rev-immutable-manual", Namespace: "default"},
			Spec: openchoreov1alpha1.ProjectReleaseBindingRevisionSpec{
				Revision: 9, Cause: openchoreov1alpha1.RevisionCauseDeploy, SnapshotHash: "x",
				BindingSpec: openchoreov1alpha1.ProjectReleaseBindingSpec{
					Owner:       openchoreov1alpha1.ProjectReleaseBindingOwner{ProjectName: "rev-immutable"},
					Environment: env,
				},
			},
		}
		err = k8sClient.Create(ctx, empty)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("bindingSpec.projectRelease must name the ProjectRelease"))
	})
})
