// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package resourcereleasebinding

import (
	"context"
	"fmt"
	"sort"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	resourcepipeline "github.com/openchoreo/openchoreo/internal/pipeline/resource"
	"github.com/openchoreo/openchoreo/internal/revision"
)

var _ = Describe("ResourceReleaseBinding controller — revisions", func() {
	const (
		bindingName = "rev-db-rev-env"
		releaseA    = "rev-db-release-a"
		releaseB    = "rev-db-release-b"
	)

	var (
		reconciler *Reconciler
		envName    string
	)

	// revisionRelease returns a ResourceRelease for the suite's test resource
	// whose ResourceType accepts a "size" environment config.
	revisionRelease := func(name string) *openchoreov1alpha1.ResourceRelease {
		return &openchoreov1alpha1.ResourceRelease{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
			Spec: openchoreov1alpha1.ResourceReleaseSpec{
				Owner: openchoreov1alpha1.ResourceReleaseOwner{
					ProjectName:  "test-project",
					ResourceName: "test-resource",
				},
				ResourceType: openchoreov1alpha1.ResourceReleaseResourceType{
					Kind: openchoreov1alpha1.ResourceTypeRefKindResourceType,
					Name: "mysql",
					Spec: openchoreov1alpha1.ResourceTypeSpec{
						EnvironmentConfigs: &openchoreov1alpha1.SchemaSection{
							OpenAPIV3Schema: &runtime.RawExtension{
								Raw: []byte(`{"type":"object","properties":{"size":{"type":"string","default":"small"}}}`),
							},
						},
						Resources: []openchoreov1alpha1.ResourceTypeManifest{{
							ID: "claim",
							Template: &runtime.RawExtension{
								Raw: []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"` + name + `"}}`),
							},
						}},
					},
				},
			},
		}
	}

	fetchBinding := func() *openchoreov1alpha1.ResourceReleaseBinding {
		GinkgoHelper()
		b := &openchoreov1alpha1.ResourceReleaseBinding{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "default", Name: bindingName}, b)).To(Succeed())
		return b
	}

	reconcileBinding := func() {
		GinkgoHelper()
		_, err := reconciler.Reconcile(ctx, reconcile.Request{
			NamespacedName: client.ObjectKey{Namespace: "default", Name: bindingName},
		})
		Expect(err).NotTo(HaveOccurred())
	}

	updateBinding := func(mutate func(b *openchoreov1alpha1.ResourceReleaseBinding)) {
		GinkgoHelper()
		b := fetchBinding()
		mutate(b)
		Expect(k8sClient.Update(ctx, b)).To(Succeed())
	}

	listRevisions := func(b *openchoreov1alpha1.ResourceReleaseBinding) []openchoreov1alpha1.ResourceReleaseBindingRevision {
		GinkgoHelper()
		list := &openchoreov1alpha1.ResourceReleaseBindingRevisionList{}
		Expect(k8sClient.List(ctx, list, client.InNamespace("default"),
			client.MatchingLabels{revision.LabelKeyBindingUID: string(b.UID)})).To(Succeed())
		sort.Slice(list.Items, func(i, j int) bool { return list.Items[i].Spec.Revision < list.Items[j].Spec.Revision })
		return list.Items
	}

	// expectRevisionInvariants asserts what the CRD cannot enforce: unique,
	// gap-free numbers from 1; names equal to revision.Name(binding, n); a
	// controller ownerReference to the binding on every revision (envtest has no
	// garbage collector); each spec recorded once; exactly one active revision,
	// recording the binding's current spec and named by status.currentRevision.
	expectRevisionInvariants := func() []openchoreov1alpha1.ResourceReleaseBindingRevision {
		GinkgoHelper()
		b := fetchBinding()
		revs := listRevisions(b)
		Expect(revs).NotTo(BeEmpty())

		active := 0
		for i := range revs {
			rev := &revs[i]
			Expect(rev.Spec.Revision).To(Equal(int64(i+1)), "revision numbers must be unique and gap-free")
			Expect(rev.Name).To(Equal(revision.Name(b.Name, rev.Spec.Revision)))

			owner := metav1.GetControllerOf(rev)
			Expect(owner).NotTo(BeNil(), "revision %q has no controller ownerReference", rev.Name)
			Expect(owner.Kind).To(Equal("ResourceReleaseBinding"))
			Expect(owner.Name).To(Equal(b.Name))
			Expect(owner.UID).To(Equal(b.UID))
			Expect(owner.BlockOwnerDeletion).To(HaveValue(BeTrue()))

			if rev.Status.Active {
				active++
			}
		}
		Expect(active).To(Equal(1), "exactly one revision must be active")

		hashes := map[string]string{}
		var current *openchoreov1alpha1.ResourceReleaseBindingRevision
		for i := range revs {
			Expect(hashes).NotTo(HaveKey(revs[i].Spec.SnapshotHash),
				"%s records the same spec as %s", revs[i].Name, hashes[revs[i].Spec.SnapshotHash])
			hashes[revs[i].Spec.SnapshotHash] = revs[i].Name
			if revs[i].Status.Active {
				current = &revs[i]
			}
		}
		wantHash, err := revision.ResourceReleaseBindingSpecHash(&b.Spec)
		Expect(err).NotTo(HaveOccurred())
		Expect(current.Spec.SnapshotHash).To(Equal(wantHash), "the active revision must record the current spec")
		Expect(current.Spec.BindingSpec.ResourceRelease).To(Equal(b.Spec.ResourceRelease))
		Expect(b.Status.CurrentRevision).To(Equal(current.Name), "the binding must point at its active revision")
		return revs
	}

	sizeOverride := func(size string) *runtime.RawExtension {
		return &runtime.RawExtension{Raw: []byte(`{"size":"` + size + `"}`)}
	}

	BeforeEach(func() {
		reconciler = &Reconciler{
			Client:   k8sClient,
			Scheme:   k8sClient.Scheme(),
			Pipeline: resourcepipeline.NewPipeline(),
			// High enough that these tests lose no revision; the controller's
			// own default is 10.
			RevisionHistoryLimit: 100,
		}

		for _, name := range []string{releaseA, releaseB} {
			rel := revisionRelease(name)
			Expect(k8sClient.Create(ctx, rel)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, rel) })
		}

		dp := &openchoreov1alpha1.DataPlane{ObjectMeta: metav1.ObjectMeta{Name: "rev-dp", Namespace: "default"}}
		Expect(k8sClient.Create(ctx, dp)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, dp) })

		env := &openchoreov1alpha1.Environment{
			ObjectMeta: metav1.ObjectMeta{Name: "rev-env", Namespace: "default"},
			Spec: openchoreov1alpha1.EnvironmentSpec{
				DataPlaneRef: &openchoreov1alpha1.DataPlaneRef{Kind: openchoreov1alpha1.DataPlaneRefKindDataPlane, Name: dp.Name},
			},
		}
		Expect(k8sClient.Create(ctx, env)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, env) })
		envName = env.Name

		b := &openchoreov1alpha1.ResourceReleaseBinding{
			ObjectMeta: metav1.ObjectMeta{
				Name:       bindingName,
				Namespace:  "default",
				Finalizers: []string{ResourceReleaseBindingFinalizer},
			},
			Spec: openchoreov1alpha1.ResourceReleaseBindingSpec{
				Owner:           openchoreov1alpha1.ResourceReleaseBindingOwner{ProjectName: "test-project", ResourceName: "test-resource"},
				Environment:     envName,
				ResourceRelease: releaseA,
			},
		}
		Expect(k8sClient.Create(ctx, b)).To(Succeed())
		DeferCleanup(func() {
			// envtest has no garbage collector: delete the RenderedReleases the
			// binding owns (the suite deletes its revisions), then strip its
			// finalizer and delete it.
			rrList := &openchoreov1alpha1.RenderedReleaseList{}
			_ = k8sClient.List(ctx, rrList, client.InNamespace("default"))
			for i := range rrList.Items {
				_ = k8sClient.Delete(ctx, &rrList.Items[i])
			}
			current := &openchoreov1alpha1.ResourceReleaseBinding{}
			if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(b), current); err == nil {
				current.Finalizers = nil
				_ = k8sClient.Update(ctx, current)
				_ = k8sClient.Delete(ctx, current)
			}
		})
	})

	It("records r1 with cause Deploy on the first bind, active and Progressing", func() {
		reconcileBinding()

		revs := expectRevisionInvariants()
		Expect(revs).To(HaveLen(1))
		r1 := revs[0]
		Expect(r1.Name).To(Equal(bindingName+"-r1"), "revision objects are named {binding}-r{N}")
		Expect(r1.Spec.Cause).To(Equal(openchoreov1alpha1.RevisionCauseDeploy))
		Expect(r1.Spec.BindingSpec.ResourceRelease).To(Equal(releaseA))
		Expect(r1.Status.Health).To(Equal(openchoreov1alpha1.RevisionHealthProgressing))

		By("labeling the revision for kubectl selectors")
		Expect(r1.Labels).To(HaveKeyWithValue(revision.LabelKeyResourceReleaseBinding, bindingName))
		Expect(r1.Labels).To(HaveKeyWithValue("openchoreo.dev/resource", "test-resource"))
		Expect(r1.Labels).To(HaveKeyWithValue("openchoreo.dev/project", "test-project"))
		Expect(r1.Labels).To(HaveKeyWithValue("openchoreo.dev/environment", envName))
	})

	It("records r2 with cause Override when an environment config is overridden, deactivating r1 without touching its spec", func() {
		reconcileBinding()
		r1Before := listRevisions(fetchBinding())[0]

		updateBinding(func(b *openchoreov1alpha1.ResourceReleaseBinding) {
			b.Spec.ResourceTypeEnvironmentConfigs = sizeOverride("large")
		})
		reconcileBinding()

		revs := expectRevisionInvariants()
		Expect(revs).To(HaveLen(2))
		Expect(revs[1].Spec.Cause).To(Equal(openchoreov1alpha1.RevisionCauseOverride))
		Expect(revs[0].Status.Active).To(BeFalse())
		Expect(revs[0].Spec).To(Equal(r1Before.Spec), "r1's spec must not change")
	})

	It("records nothing when an identical spec is re-applied", func() {
		reconcileBinding()
		before := fetchBinding()

		updateBinding(func(b *openchoreov1alpha1.ResourceReleaseBinding) { b.Spec = *before.Spec.DeepCopy() })
		reconcileBinding()

		Expect(fetchBinding().Generation).To(Equal(before.Generation))
		Expect(expectRevisionInvariants()).To(HaveLen(1))
	})

	It("records nothing when only annotations or labels change", func() {
		reconcileBinding()

		updateBinding(func(b *openchoreov1alpha1.ResourceReleaseBinding) {
			b.Annotations = map[string]string{"example.com/note": "touched"}
			b.Labels = map[string]string{"example.com/team": "data"}
		})
		reconcileBinding()

		Expect(expectRevisionInvariants()).To(HaveLen(1))
	})

	It("makes r1 active again, creating nothing, when the spec returns to release A", func() {
		reconcileBinding()
		updateBinding(func(b *openchoreov1alpha1.ResourceReleaseBinding) { b.Spec.ResourceRelease = releaseB })
		reconcileBinding()
		updateBinding(func(b *openchoreov1alpha1.ResourceReleaseBinding) { b.Spec.ResourceRelease = releaseA })
		reconcileBinding()

		revs := expectRevisionInvariants()
		Expect(revs).To(HaveLen(2), "returning to release A reuses r1")
		Expect(revs[0].Status.Active).To(BeTrue())
		Expect(revs[1].Status.Active).To(BeFalse())
		Expect(fetchBinding().Status.CurrentRevision).To(Equal(bindingName + "-r1"))
	})

	It("keeps the status invariants through deploys, overrides and a rollback", func() {
		type step struct {
			name   string
			mutate func(b *openchoreov1alpha1.ResourceReleaseBinding)
			// wantActive is the revision active afterwards; wantCount the revisions
			// that exist. A new revision is revision wantCount, with cause wantCause.
			wantActive int64
			wantCount  int
			wantCause  openchoreov1alpha1.RevisionCause
		}
		steps := []step{
			{"override size", func(b *openchoreov1alpha1.ResourceReleaseBinding) {
				b.Spec.ResourceTypeEnvironmentConfigs = sizeOverride("medium")
			}, 2, 2, openchoreov1alpha1.RevisionCauseOverride},
			{"deploy release B", func(b *openchoreov1alpha1.ResourceReleaseBinding) {
				b.Spec.ResourceRelease = releaseB
			}, 3, 3, openchoreov1alpha1.RevisionCauseDeploy},
			{"change retain policy", func(b *openchoreov1alpha1.ResourceReleaseBinding) {
				b.Spec.RetainPolicy = openchoreov1alpha1.ResourceRetainPolicyRetain
			}, 4, 4, openchoreov1alpha1.RevisionCauseOverride},
			{"roll back to r2's spec, pinned", func(b *openchoreov1alpha1.ResourceReleaseBinding) {
				b.Spec.ResourceRelease = releaseA
				b.Spec.RetainPolicy = ""
			}, 2, 4, ""},
		}

		reconcileBinding()
		expectRevisionInvariants()

		for _, s := range steps {
			By(s.name)
			updateBinding(s.mutate)
			reconcileBinding()

			revs := expectRevisionInvariants()
			Expect(revs).To(HaveLen(s.wantCount))
			Expect(revs[s.wantActive-1].Status.Active).To(BeTrue(), "revision %d must be active", s.wantActive)
			if s.wantCause != "" {
				Expect(revs[s.wantCount-1].Spec.Cause).To(Equal(s.wantCause))
			}
		}
		Expect(fetchBinding().Status.CurrentRevision).To(Equal(bindingName + "-r2"))
	})

	// The history limit is resolved from the binding's spec.revisionHistoryLimit,
	// then its Environment's, then the controller's, and counts old revisions.
	Describe("history limit", func() {
		revisionNumbers := func() []int64 {
			GinkgoHelper()
			revs := listRevisions(fetchBinding())
			numbers := make([]int64, 0, len(revs))
			for _, rev := range revs {
				numbers = append(numbers, rev.Spec.Revision)
			}
			return numbers
		}
		setEnvironmentLimit := func(limit *int32) {
			GinkgoHelper()
			env := &openchoreov1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "default", Name: envName}, env)).To(Succeed())
			env.Spec.ResourceRevisionHistoryLimit = limit
			Expect(k8sClient.Update(ctx, env)).To(Succeed())
		}
		setEnvironmentComponentLimit := func(limit *int32) {
			GinkgoHelper()
			env := &openchoreov1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "default", Name: envName}, env)).To(Succeed())
			env.Spec.ComponentRevisionHistoryLimit = limit
			Expect(k8sClient.Update(ctx, env)).To(Succeed())
		}
		setBindingLimit := func(limit *int32) {
			GinkgoHelper()
			updateBinding(func(b *openchoreov1alpha1.ResourceReleaseBinding) { b.Spec.RevisionHistoryLimit = limit })
		}
		// threeRevisions records r1, r2 and r3.
		threeRevisions := func() {
			GinkgoHelper()
			reconcileBinding()
			for _, size := range []string{"medium", "large"} {
				updateBinding(func(b *openchoreov1alpha1.ResourceReleaseBinding) {
					b.Spec.ResourceTypeEnvironmentConfigs = sizeOverride(size)
				})
				reconcileBinding()
			}
		}

		It("keeps only the active revision under a controller limit of 0", func() {
			reconciler.RevisionHistoryLimit = 0
			threeRevisions()

			Expect(revisionNumbers()).To(Equal([]int64{3}))
			Expect(fetchBinding().Status.CurrentRevision).To(Equal(bindingName + "-r3"))
		})

		It("ignores the Environment's component limit, which applies to ReleaseBindings only", func() {
			reconciler.RevisionHistoryLimit = 10
			setEnvironmentComponentLimit(ptr.To(int32(0)))
			threeRevisions()
			Expect(revisionNumbers()).To(Equal([]int64{1, 2, 3}))
		})

		It("uses the Environment's limit when the binding sets none, and trims when it is lowered", func() {
			reconciler.RevisionHistoryLimit = 0
			setEnvironmentLimit(ptr.To(int32(10)))
			threeRevisions()
			Expect(revisionNumbers()).To(Equal([]int64{1, 2, 3}))

			setEnvironmentLimit(ptr.To(int32(0)))
			reconcileBinding()
			Expect(revisionNumbers()).To(Equal([]int64{3}))
		})

		It("lets the binding's limit override the Environment's, recording no revision for it", func() {
			reconciler.RevisionHistoryLimit = 0
			setEnvironmentLimit(ptr.To(int32(0)))
			setBindingLimit(ptr.To(int32(10)))
			threeRevisions()
			Expect(revisionNumbers()).To(Equal([]int64{1, 2, 3}))

			setBindingLimit(ptr.To(int32(5)))
			reconcileBinding()
			revs := listRevisions(fetchBinding())
			Expect(revs).To(HaveLen(3), "changing the limit is not a change to what is deployed")
			for i := range revs {
				Expect(revs[i].Spec.BindingSpec.RevisionHistoryLimit).To(BeNil())
			}

			setBindingLimit(nil)
			reconcileBinding()
			Expect(revisionNumbers()).To(Equal([]int64{3}), "unset falls back to the Environment's 0")
		})

		It("enqueues an Environment's bindings, and no others, when the Environment changes", func() {
			other := &openchoreov1alpha1.ResourceReleaseBinding{
				ObjectMeta: metav1.ObjectMeta{Name: "rev-db-other-env", Namespace: "default"},
				Spec: openchoreov1alpha1.ResourceReleaseBindingSpec{
					Owner:       openchoreov1alpha1.ResourceReleaseBindingOwner{ProjectName: "test-project", ResourceName: "test-resource"},
					Environment: "other-env",
				},
			}
			Expect(k8sClient.Create(ctx, other)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, other) })

			env := &openchoreov1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "default", Name: envName}, env)).To(Succeed())
			Expect(reconciler.listResourceReleaseBindingsForEnvironment(ctx, env)).To(ConsistOf(
				reconcile.Request{NamespacedName: client.ObjectKey{Namespace: "default", Name: bindingName}}))
		})
	})

	// healthyR1 records r1 and marks it Healthy, as an earlier reconcile that
	// evaluated its resources would have, and returns its status.
	healthyR1 := func() openchoreov1alpha1.BindingRevisionStatus {
		GinkgoHelper()
		reconcileBinding()
		r1 := listRevisions(fetchBinding())[0]
		since := metav1.NewTime(time.Now().Add(-time.Minute).Truncate(time.Second))
		r1.Status.Health = openchoreov1alpha1.RevisionHealthHealthy
		r1.Status.ObservedAt = &since
		r1.Status.HealthySince = &since
		Expect(k8sClient.Status().Update(ctx, &r1)).To(Succeed())
		return listRevisions(fetchBinding())[0].Status
	}

	// driftRenderedRelease changes the stored RenderedRelease, so the next
	// reconcile updates it.
	driftRenderedRelease := func(mutate func(rr *openchoreov1alpha1.RenderedRelease)) {
		GinkgoHelper()
		rr := &openchoreov1alpha1.RenderedRelease{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: "default", Name: makeRenderedReleaseName(fetchBinding())}, rr)).To(Succeed())
		mutate(rr)
		Expect(k8sClient.Update(ctx, rr)).To(Succeed())
	}

	It("keeps a revision's health when the RenderedRelease write hits a conflict", func() {
		before := healthyR1()
		driftRenderedRelease(func(rr *openchoreov1alpha1.RenderedRelease) { rr.Spec.Resources = nil })

		reconciler.Client = &conflictingClient{Client: k8sClient}
		_, err := reconciler.Reconcile(ctx, reconcile.Request{
			NamespacedName: client.ObjectKey{Namespace: "default", Name: bindingName},
		})
		Expect(apierrors.IsConflict(err)).To(BeTrue(), "the conflict is returned so the request is retried: %v", err)

		Expect(listRevisions(fetchBinding())[0].Status).To(Equal(before),
			"a conflict says nothing about the spec: r1 stays Healthy and its known-good window keeps running")
	})

	It("fails a revision whose RenderedRelease is owned by something else", func() {
		healthyR1()
		driftRenderedRelease(func(rr *openchoreov1alpha1.RenderedRelease) { rr.OwnerReferences = nil })

		reconcileBinding()

		r1 := listRevisions(fetchBinding())[0]
		Expect(r1.Status.Health).To(Equal(openchoreov1alpha1.RevisionHealthFailed))
		Expect(r1.Status.HealthySince).To(BeNil())
	})
})

// conflictingClient fails every update of a RenderedRelease with a conflict,
// as a write racing another writer would.
type conflictingClient struct {
	client.Client
}

func (c *conflictingClient) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	if _, ok := obj.(*openchoreov1alpha1.RenderedRelease); ok {
		return apierrors.NewConflict(schema.GroupResource{Group: "openchoreo.dev", Resource: "renderedreleases"},
			obj.GetName(), fmt.Errorf("the object has been modified"))
	}
	return c.Client.Update(ctx, obj, opts...)
}
