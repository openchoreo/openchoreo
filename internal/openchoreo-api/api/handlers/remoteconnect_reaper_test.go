// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/config"
)

// reaperNow is the fixed "current time" every reaper test evaluates the TTL against.
var reaperNow = time.Date(2026, 8, 17, 12, 0, 0, 0, time.UTC)

const reaperTTLSeconds = 1800 // 30 minutes idle

// grantTTLSeconds is how long a read Role may go unread before the reaper drops it.
const grantTTLSeconds = 600 // 10 minutes

// fakeDataPlaneClientProvider hands out a per-plane client, or an error for planes
// listed in failFor (an unreachable data plane).
type fakeDataPlaneClientProvider struct {
	clients map[string]client.Client
	failFor map[string]bool
}

func (p *fakeDataPlaneClientProvider) DataPlaneClient(dp *openchoreov1alpha1.DataPlane) (client.Client, error) {
	return p.clientFor(dp.Name)
}

func (p *fakeDataPlaneClientProvider) ClusterDataPlaneClient(cdp *openchoreov1alpha1.ClusterDataPlane) (client.Client, error) {
	return p.clientFor(cdp.Name)
}

func (p *fakeDataPlaneClientProvider) clientFor(name string) (client.Client, error) {
	if p.failFor[name] {
		return nil, errors.New("data plane unreachable")
	}
	c, ok := p.clients[name]
	if !ok {
		return nil, errors.New("no client for plane " + name)
	}
	return c, nil
}

// remoteAgentObjects builds the trio the provisioner creates for one agent namespace. A
// lastUsed of "" omits the annotation entirely.
func remoteAgentObjects(ns, lastUsed string, managed bool) []client.Object {
	labels := map[string]string{}
	if managed {
		labels["app.kubernetes.io/managed-by"] = managedByLabelValue
	}
	annotations := map[string]string{}
	if lastUsed != "" {
		annotations[lastUsedAnnotation] = lastUsed
	}
	meta := metav1.ObjectMeta{
		Name:        remoteAgentName,
		Namespace:   ns,
		Labels:      labels,
		Annotations: annotations,
	}
	return []client.Object{
		&appsv1.Deployment{ObjectMeta: meta},
		&corev1.Service{ObjectMeta: *meta.DeepCopy()},
		&corev1.Secret{ObjectMeta: *meta.DeepCopy()},
	}
}

func rfc3339(t time.Time) string { return t.Format(time.RFC3339) }

// dataPlaneScheme carries both the data-plane workload types and the OpenChoreo types,
// so one scheme serves the control-plane client and the per-plane clients.
func dataPlaneScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		corev1.AddToScheme, appsv1.AddToScheme, rbacv1.AddToScheme, openchoreov1alpha1.AddToScheme,
	} {
		if err := add(s); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func newDPClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	return fake.NewClientBuilder().WithScheme(dataPlaneScheme(t)).WithObjects(objs...).Build()
}

// gatewayDeniedLists maps each collection the cluster-gateway refuses without a namespace,
// for list and watch alike, to its resource name.
var gatewayDeniedLists = map[string]string{"SecretList": "secrets", "ServiceAccountList": "serviceaccounts"}

// gatewayFuncs refuses cluster-wide Secret and ServiceAccount lists and watches the way
// the cluster-gateway does, and records each refused kind in denied.
func gatewayFuncs(denied *[]string) interceptor.Funcs {
	refuse := func(c client.WithWatch, list client.ObjectList, opts []client.ListOption) error {
		gvk, err := apiutil.GVKForObject(list, c.Scheme())
		if err != nil {
			return err
		}
		resource, isDenied := gatewayDeniedLists[gvk.Kind]
		if gvk.Group != "" || !isDenied || (&client.ListOptions{}).ApplyOptions(opts).Namespace != "" {
			return nil
		}
		*denied = append(*denied, gvk.Kind)
		return apierrors.NewForbidden(schema.GroupResource{Resource: resource}, "",
			errors.New("cluster-wide collection refused by the cluster-gateway"))
	}
	return interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if err := refuse(c, list, opts); err != nil {
				return err
			}
			return c.List(ctx, list, opts...)
		},
		Watch: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) (watch.Interface, error) {
			if err := refuse(c, list, opts); err != nil {
				return nil, err
			}
			return c.Watch(ctx, list, opts...)
		},
	}
}

// agentObjectsIn returns, sorted, the kinds of agent object present in ns.
func agentObjectsIn(t *testing.T, c client.Client, ns string) []string {
	t.Helper()
	var present []string
	for kind, obj := range map[string]client.Object{
		"Deployment":     &appsv1.Deployment{},
		"Service":        &corev1.Service{},
		"Secret":         &corev1.Secret{},
		"ServiceAccount": &corev1.ServiceAccount{},
		"Role":           &rbacv1.Role{},
		"RoleBinding":    &rbacv1.RoleBinding{},
	} {
		err := c.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: remoteAgentName}, obj)
		if err == nil {
			present = append(present, kind)
		} else if !apierrors.IsNotFound(err) {
			t.Fatalf("get %s in %s: %v", kind, ns, err)
		}
	}
	slices.Sort(present)
	return present
}

// newReaper wires a reaper over the given control-plane objects and per-plane clients,
// pinned to reaperNow.
func newReaper(t *testing.T, cpObjs []client.Object, provider *fakeDataPlaneClientProvider) *RemoteAgentReaper {
	t.Helper()
	cp := fake.NewClientBuilder().WithScheme(dataPlaneScheme(t)).WithObjects(cpObjs...).Build()
	r := NewRemoteAgentReaper(cp, provider,
		config.RemoteConnectConfig{
			ReaperIntervalSeconds: 1, ReaperTTLSeconds: reaperTTLSeconds,
			TTLSeconds: 1800, SecretTTLSeconds: grantTTLSeconds,
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.now = func() time.Time { return reaperNow }
	return r
}

func reaperDataPlane(name string) *openchoreov1alpha1.DataPlane {
	return &openchoreov1alpha1.DataPlane{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"}}
}

// assertAgentGone asserts the whole trio was deleted from ns.
func assertAgentGone(t *testing.T, c client.Client, ns string) {
	t.Helper()
	for name, obj := range map[string]client.Object{
		"deployment": &appsv1.Deployment{},
		"service":    &corev1.Service{},
		"secret":     &corev1.Secret{},
	} {
		err := c.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: remoteAgentName}, obj)
		if !apierrors.IsNotFound(err) {
			t.Errorf("%s in %s: expected NotFound after reaping, got %v", name, ns, err)
		}
	}
}

// assertAgentAlive asserts the whole trio survived in ns.
func assertAgentAlive(t *testing.T, c client.Client, ns string) {
	t.Helper()
	for name, obj := range map[string]client.Object{
		"deployment": &appsv1.Deployment{},
		"service":    &corev1.Service{},
		"secret":     &corev1.Secret{},
	} {
		if err := c.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: remoteAgentName}, obj); err != nil {
			t.Errorf("%s in %s: expected it to survive, got %v", name, ns, err)
		}
	}
}

// TestReaperDeletesIdleAgentsOnly: an agent idle past the TTL is torn down completely,
// one touched within it is left alone. Getting this wrong kills live sessions.
func TestReaperDeletesIdleAgentsOnly(t *testing.T) {
	const staleNS, freshNS = "dp-default-stale-development", "dp-default-fresh-development"
	objs := append(
		remoteAgentObjects(staleNS, rfc3339(reaperNow.Add(-45*time.Minute)), true),
		remoteAgentObjects(freshNS, rfc3339(reaperNow.Add(-5*time.Minute)), true)...,
	)
	dpClient := newDPClient(t, objs...)
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())

	assertAgentGone(t, dpClient, staleNS)
	assertAgentAlive(t, dpClient, freshNS)
}

// TestReaperTTLBoundary: an agent touched exactly at the TTL edge is stale (the check is
// "newer than cutoff survives"), one a second inside it survives.
func TestReaperTTLBoundary(t *testing.T) {
	const atEdgeNS, insideNS = "dp-default-edge-development", "dp-default-inside-development"
	ttl := time.Duration(reaperTTLSeconds) * time.Second
	objs := append(
		remoteAgentObjects(atEdgeNS, rfc3339(reaperNow.Add(-ttl)), true),
		remoteAgentObjects(insideNS, rfc3339(reaperNow.Add(-ttl+time.Second)), true)...,
	)
	dpClient := newDPClient(t, objs...)
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())

	assertAgentGone(t, dpClient, atEdgeNS)
	assertAgentAlive(t, dpClient, insideNS)
}

// TestReaperReapsUndatedAgents: a missing or unparseable last-used stamp counts as stale,
// so a half-provisioned agent cannot leak forever.
func TestReaperReapsUndatedAgents(t *testing.T) {
	tests := []struct {
		name     string
		lastUsed string
	}{
		{"missing annotation", ""},
		{"unparseable annotation", "not-a-timestamp"},
		{"empty-ish annotation", " "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const ns = "dp-default-undated-development"
			dpClient := newDPClient(t, remoteAgentObjects(ns, tt.lastUsed, true)...)
			r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
				&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

			r.reapOnce(context.Background())

			assertAgentGone(t, dpClient, ns)
		})
	}
}

// TestReaperIgnoresUnmanagedDeployments: deletion is by fixed name, so the reaper must
// only ever act on resources it owns.
func TestReaperIgnoresUnmanagedDeployments(t *testing.T) {
	const ns = "someone-elses-namespace"
	// Same name, stale stamp, but not labeled managed-by remote-connect.
	dpClient := newDPClient(t, remoteAgentObjects(ns, rfc3339(reaperNow.Add(-24*time.Hour)), false)...)
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())

	assertAgentAlive(t, dpClient, ns)
}

// TestReaperSweepsDataPlanesAndClusterDataPlanes: a sweep must cover both plane kinds.
func TestReaperSweepsDataPlanesAndClusterDataPlanes(t *testing.T) {
	const nsA, nsB = "dp-default-a-development", "dp-default-b-development"
	stale := rfc3339(reaperNow.Add(-2 * time.Hour))
	clientA := newDPClient(t, remoteAgentObjects(nsA, stale, true)...)
	clientB := newDPClient(t, remoteAgentObjects(nsB, stale, true)...)

	cpObjs := []client.Object{
		reaperDataPlane("dp-1"),
		&openchoreov1alpha1.ClusterDataPlane{ObjectMeta: metav1.ObjectMeta{Name: "cdp-1"}},
	}
	r := newReaper(t, cpObjs, &fakeDataPlaneClientProvider{clients: map[string]client.Client{
		"dp-1": clientA, "cdp-1": clientB,
	}})

	r.reapOnce(context.Background())

	assertAgentGone(t, clientA, nsA)
	assertAgentGone(t, clientB, nsB)
}

// TestReaperContinuesWhenAPlaneIsUnreachable: one broken plane must not stop the others.
func TestReaperContinuesWhenAPlaneIsUnreachable(t *testing.T) {
	const healthyNS = "dp-default-healthy-development"
	healthy := newDPClient(t, remoteAgentObjects(healthyNS, rfc3339(reaperNow.Add(-2*time.Hour)), true)...)

	cpObjs := []client.Object{reaperDataPlane("broken"), reaperDataPlane("healthy")}
	r := newReaper(t, cpObjs, &fakeDataPlaneClientProvider{
		clients: map[string]client.Client{"healthy": healthy},
		failFor: map[string]bool{"broken": true},
	})

	r.reapOnce(context.Background())

	assertAgentGone(t, healthy, healthyNS)
}

// TestReaperHandlesAlreadyDeletedResources: a partially-deleted agent still reaps cleanly.
func TestReaperHandlesAlreadyDeletedResources(t *testing.T) {
	const ns = "dp-default-partial-development"
	objs := remoteAgentObjects(ns, rfc3339(reaperNow.Add(-2*time.Hour)), true)
	dpClient := newDPClient(t, objs[0]) // Deployment only
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())

	assertAgentGone(t, dpClient, ns)
}

// TestReaperStartReapsOnTickAndStopsOnCancel covers the loop itself.
func TestReaperStartReapsOnTickAndStopsOnCancel(t *testing.T) {
	const ns = "dp-default-loop-development"
	dpClient := newDPClient(t, remoteAgentObjects(ns, rfc3339(reaperNow.Add(-2*time.Hour)), true)...)
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Start(ctx); close(done) }()

	deadline := time.Now().Add(10 * time.Second)
	reaped := false
	for time.Now().Before(deadline) {
		err := dpClient.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: remoteAgentName}, &appsv1.Deployment{})
		if apierrors.IsNotFound(err) {
			reaped = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !reaped {
		cancel()
		t.Fatal("the reap loop never deleted the idle agent")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after context cancel")
	}
}

// TestReaperSkipsAgentRefreshedAfterListing: an agent touched between the list and the
// delete is still in use.
func TestReaperSkipsAgentRefreshedAfterListing(t *testing.T) {
	const ns = "dp-default-raced-development"
	stale := rfc3339(reaperNow.Add(-2 * time.Hour))
	fresh := rfc3339(reaperNow.Add(-time.Minute))

	// Refresh the annotation on the re-read, standing in for a resolve landing between
	// the list and the delete.
	dpClient := fake.NewClientBuilder().WithScheme(dataPlaneScheme(t)).
		WithObjects(remoteAgentObjects(ns, stale, true)...).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if err := c.Get(ctx, key, obj, opts...); err != nil {
					return err
				}
				if dep, isDep := obj.(*appsv1.Deployment); isDep {
					dep.Annotations[lastUsedAnnotation] = fresh
				}
				return nil
			},
		}).Build()
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())

	assertAgentAlive(t, dpClient, ns)
}

// orphanAgentObjects is what a provision that failed before the Deployment leaves behind.
func orphanAgentObjects(ns, lastUsed string) []client.Object {
	meta := metav1.ObjectMeta{
		Name:        remoteAgentName,
		Namespace:   ns,
		Labels:      map[string]string{"app.kubernetes.io/managed-by": managedByLabelValue},
		Annotations: map[string]string{lastUsedAnnotation: lastUsed},
	}
	return []client.Object{
		&corev1.Service{ObjectMeta: meta},
		&corev1.Secret{ObjectMeta: *meta.DeepCopy()},
		&corev1.ServiceAccount{ObjectMeta: *meta.DeepCopy()},
	}
}

// Objects left without a Deployment are swept by age; one young enough to be an
// in-flight provision survives.
func TestReaperReapsObjectsLeftWithoutADeployment(t *testing.T) {
	const staleNS, inFlightNS = "dp-default-orphan-development", "dp-default-inflight-development"
	objs := append(
		orphanAgentObjects(staleNS, rfc3339(reaperNow.Add(-45*time.Minute))),
		orphanAgentObjects(inFlightNS, rfc3339(reaperNow.Add(-5*time.Second)))...,
	)
	dpClient := newDPClient(t, objs...)
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())

	for name, obj := range map[string]client.Object{
		"service":        &corev1.Service{},
		"secret":         &corev1.Secret{},
		"serviceaccount": &corev1.ServiceAccount{},
	} {
		err := dpClient.Get(context.Background(), client.ObjectKey{Namespace: staleNS, Name: remoteAgentName}, obj)
		if !apierrors.IsNotFound(err) {
			t.Errorf("orphaned %s in %s: expected NotFound after reaping, got %v", name, staleNS, err)
		}
		if err := dpClient.Get(context.Background(),
			client.ObjectKey{Namespace: inFlightNS, Name: remoteAgentName}, obj); err != nil {
			t.Errorf("in-flight %s in %s must survive: %v", name, inFlightNS, err)
		}
	}
}

// A live agent keeps its cert Secret even when the Secret's own stamp is old.
func TestReaperOrphanSweepSparesFreshAgentWithDeployment(t *testing.T) {
	const ns = "dp-default-fresh-development"
	// Only the Deployment's stamp is refreshed on reuse.
	objs := append([]client.Object{
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
			Name: remoteAgentName, Namespace: ns,
			Labels:      map[string]string{"app.kubernetes.io/managed-by": managedByLabelValue},
			Annotations: map[string]string{lastUsedAnnotation: rfc3339(reaperNow.Add(-time.Minute))},
		}},
	}, orphanAgentObjects(ns, rfc3339(reaperNow.Add(-45*time.Minute)))...)
	dpClient := newDPClient(t, objs...)
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())

	if err := dpClient.Get(context.Background(),
		client.ObjectKey{Namespace: ns, Name: remoteAgentName}, &corev1.Secret{}); err != nil {
		t.Fatalf("cert Secret of a live agent must survive: %v", err)
	}
}

// A namespace provisioned since the listing keeps its objects.
func TestReaperOrphanSweepSkipsNamespaceProvisionedSinceListing(t *testing.T) {
	const ns = "dp-default-raced-development"
	// An old Service, cert Secret and ServiceAccount, as the sweep would find them.
	dpClient := newDPClient(t, orphanAgentObjects(ns, rfc3339(reaperNow.Add(-45*time.Minute)))...)
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	// The Deployment appears after the snapshot was taken.
	if err := dpClient.Create(context.Background(), &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
		Name: remoteAgentName, Namespace: ns,
		Labels:      map[string]string{"app.kubernetes.io/managed-by": managedByLabelValue},
		Annotations: map[string]string{lastUsedAnnotation: rfc3339(reaperNow)},
	}}); err != nil {
		t.Fatal(err)
	}
	r.reapOrphans(context.Background(), dpClient, reaperNow.Add(-time.Duration(reaperTTLSeconds)*time.Second),
		map[string]bool{}) // snapshot taken before the Deployment existed

	for name, obj := range map[string]client.Object{
		"service":        &corev1.Service{},
		"secret":         &corev1.Secret{},
		"serviceaccount": &corev1.ServiceAccount{},
		"deployment":     &appsv1.Deployment{},
	} {
		if err := dpClient.Get(context.Background(),
			client.ObjectKey{Namespace: ns, Name: remoteAgentName}, obj); err != nil {
			t.Errorf("%s of the freshly provisioned agent must survive: %v", name, err)
		}
	}
}

// sweepCase is an agent that one of the reaper's sweeps would delete.
type sweepCase struct {
	name     string
	objs     []client.Object
	listKind string // the listing the sweep finds the agent in
}

// staleAgents gives each sweep an agent it would delete: the orphan sweep what a failed
// provision leaves, the idle sweep an agent whose Deployment went unused.
func staleAgents(ns string) []sweepCase {
	stale := rfc3339(reaperNow.Add(-45 * time.Minute))
	return []sweepCase{
		{name: "orphan sweep", objs: orphanAgentObjects(ns, stale), listKind: "ServiceList"},
		{name: "idle sweep", objs: remoteAgentObjects(ns, stale, true), listKind: "DeploymentList"},
	}
}

// A failed re-read of the Deployment or the Service keeps the agent in either sweep: the
// next sweep tries again, rather than deleting under an agent the reaper could not see.
func TestReaperKeepsAgentWhenAReReadFails(t *testing.T) {
	const ns = "dp-default-unreadable-development"
	for _, unreadable := range []string{"Deployment", "Service"} {
		for _, sweep := range staleAgents(ns) {
			t.Run(sweep.name+", unreadable "+unreadable, func(t *testing.T) {
				failing := false
				dpClient := fake.NewClientBuilder().WithScheme(dataPlaneScheme(t)).WithObjects(sweep.objs...).
					WithInterceptorFuncs(interceptor.Funcs{
						Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
							gvk, err := apiutil.GVKForObject(obj, c.Scheme())
							if err != nil {
								return err
							}
							if failing && gvk.Kind == unreadable {
								return errors.New("data plane unreachable")
							}
							return c.Get(ctx, key, obj, opts...)
						},
					}).Build()
				want := agentObjectsIn(t, dpClient, ns)
				r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
					&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

				failing = true
				r.reapOnce(context.Background())
				failing = false

				if got := agentObjectsIn(t, dpClient, ns); !slices.Equal(got, want) {
					t.Errorf("a failed %s re-read must keep the agent: had %v, left %v", unreadable, want, got)
				}
			})
		}
	}
}

// restampService stands in for a resolve applying the agent Service in ns at the given
// time, which changes its stamp and its resourceVersion.
func restampService(ctx context.Context, c client.Client, ns string, at time.Time) error {
	svc := &corev1.Service{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: remoteAgentName}, svc); err != nil {
		return err
	}
	metav1.SetMetaDataAnnotation(&svc.ObjectMeta, lastUsedAnnotation, rfc3339(at))
	return c.Update(ctx, svc)
}

// A resolve applies the Service first and refreshes the Deployment last, so one that has
// started since the listing shows in the Service re-read, and neither sweep deletes the
// agent although the listing called it idle.
func TestReaperKeepsAgentWhoseServiceWasAppliedSinceListing(t *testing.T) {
	const ns = "dp-default-reprovisioning-development"
	for _, sweep := range staleAgents(ns) {
		t.Run(sweep.name, func(t *testing.T) {
			applied := false
			dpClient := fake.NewClientBuilder().WithScheme(dataPlaneScheme(t)).WithObjects(sweep.objs...).
				WithInterceptorFuncs(interceptor.Funcs{
					List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
						if err := c.List(ctx, list, opts...); err != nil {
							return err
						}
						gvk, err := apiutil.GVKForObject(list, c.Scheme())
						if err != nil || gvk.Kind != sweep.listKind || applied {
							return err
						}
						applied = true
						return restampService(ctx, c, ns, reaperNow)
					},
				}).Build()
			want := agentObjectsIn(t, dpClient, ns)
			r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
				&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

			r.reapOnce(context.Background())

			if !applied {
				t.Fatalf("the %s listing never happened, so the race was not exercised", sweep.listKind)
			}
			if got := agentObjectsIn(t, dpClient, ns); !slices.Equal(got, want) {
				t.Errorf("an agent whose Service was applied since the listing must be kept: had %v, left %v", want, got)
			}
		})
	}
}

// A resolve that applies the Service between its re-read and its delete changes the
// resourceVersion, so in either sweep the delete conflicts and the Service stays.
func TestReaperKeepsServiceAppliedBeforeItsDelete(t *testing.T) {
	const ns = "dp-default-reprovisioning-development"
	for _, sweep := range staleAgents(ns) {
		t.Run(sweep.name, func(t *testing.T) {
			applied := false
			dpClient := fake.NewClientBuilder().WithScheme(dataPlaneScheme(t)).WithObjects(sweep.objs...).
				WithInterceptorFuncs(interceptor.Funcs{
					Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
						if _, isService := obj.(*corev1.Service); isService && !applied {
							applied = true
							if err := restampService(ctx, c, ns, reaperNow); err != nil {
								return err
							}
						}
						return c.Delete(ctx, obj, opts...)
					},
				}).Build()
			r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
				&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

			r.reapOnce(context.Background())

			if !applied {
				t.Fatal("the Service delete never happened, so the race was not exercised")
			}
			if err := dpClient.Get(context.Background(),
				client.ObjectKey{Namespace: ns, Name: remoteAgentName}, &corev1.Service{}); err != nil {
				t.Errorf("a Service applied after its re-read must survive the delete: %v", err)
			}
		})
	}
}

// The idle sweep deletes only a Service it read, so one a resolve creates after the
// re-read found none is left alone.
func TestReaperIdleSweepKeepsServiceCreatedAfterItsReRead(t *testing.T) {
	const ns = "dp-default-reprovisioning-development"
	// An idle agent without its Service, as a provision under the old order could leave it.
	objs := slices.DeleteFunc(remoteAgentObjects(ns, rfc3339(reaperNow.Add(-45*time.Minute)), true),
		func(obj client.Object) bool { _, isService := obj.(*corev1.Service); return isService })
	created := false
	dpClient := fake.NewClientBuilder().WithScheme(dataPlaneScheme(t)).WithObjects(objs...).
		WithInterceptorFuncs(interceptor.Funcs{
			Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				// The Secret is deleted after the re-read, so a Service created here is one
				// the sweep never read.
				if _, isSecret := obj.(*corev1.Secret); isSecret && !created {
					created = true
					if err := c.Create(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{
						Name: remoteAgentName, Namespace: ns,
						Labels:      map[string]string{"app.kubernetes.io/managed-by": managedByLabelValue},
						Annotations: map[string]string{lastUsedAnnotation: rfc3339(reaperNow)},
					}}); err != nil {
						return err
					}
				}
				return c.Delete(ctx, obj, opts...)
			},
		}).Build()
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())

	if !created {
		t.Fatal("the Secret delete never happened, so the race was not exercised")
	}
	if err := dpClient.Get(context.Background(),
		client.ObjectKey{Namespace: ns, Name: remoteAgentName}, &corev1.Service{}); err != nil {
		t.Errorf("a Service created after the re-read found none must survive: %v", err)
	}
}

// A failed Service listing skips only the orphan sweep: nothing is deleted on a guess,
// and the rest of the sweep still runs.
func TestReaperSweepContinuesWhenTheServiceListFails(t *testing.T) {
	const orphanNS, busyNS = "dp-default-orphan-development", "dp-default-busy-development"
	// An orphan the sweep cannot see, and a busy agent whose read grants went unread.
	objs := append(orphanAgentObjects(orphanNS, rfc3339(reaperNow.Add(-45*time.Minute))),
		remoteAgentObjects(busyNS, rfc3339(reaperNow.Add(-time.Minute)), true)...)
	objs = append(objs, readGrantObjects(busyNS, rfc3339(reaperNow.Add(-time.Hour)))...)
	dpClient := fake.NewClientBuilder().WithScheme(dataPlaneScheme(t)).WithObjects(objs...).
		WithInterceptorFuncs(interceptor.Funcs{
			List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
				if _, isServices := list.(*corev1.ServiceList); isServices {
					return errors.New("data plane unreachable")
				}
				return c.List(ctx, list, opts...)
			},
		}).Build()
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())

	if got := agentObjectsIn(t, dpClient, orphanNS); !slices.Equal(got, []string{"Secret", "Service", "ServiceAccount"}) {
		t.Errorf("an orphan the sweep could not list must wait for the next sweep; left %v", got)
	}
	if got := agentObjectsIn(t, dpClient, busyNS); !slices.Equal(got, []string{"Deployment", "Secret", "Service"}) {
		t.Errorf("the busy agent should keep running with its unread grants dropped; left %v", got)
	}
}

// However far a provision gets before failing, it leaves its Service behind, so the
// sweep finds it once idle and leaves it alone while it may still be in flight.
func TestReaperFindsEveryPartialProvision(t *testing.T) {
	const staleNS, inFlightNS = "dp-default-stale-development", "dp-default-inflight-development"
	for _, failAt := range []string{"Service", "Secret", "ServiceAccount", "Role", "RoleBinding", "Deployment"} {
		t.Run("failed at "+failAt, func(t *testing.T) {
			var denied []string
			funcs := gatewayFuncs(&denied)
			injected := func(c client.WithWatch, obj client.Object) error {
				gvk, err := apiutil.GVKForObject(obj, c.Scheme())
				if err != nil {
					return err
				}
				if gvk.Kind == failAt {
					return errors.New("injected " + failAt + " write failure")
				}
				return nil
			}
			funcs.Create = func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				if err := injected(c, obj); err != nil {
					return err
				}
				return c.Create(ctx, obj, opts...)
			}
			funcs.Patch = func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
				if err := injected(c, obj); err != nil {
					return err
				}
				return c.Patch(ctx, obj, patch, opts...)
			}
			dpClient := fake.NewClientBuilder().WithScheme(dataPlaneScheme(t)).WithInterceptorFuncs(funcs).Build()

			reads := &agentReadSet{secrets: []string{"db-creds"}}
			for ns, at := range map[string]time.Time{
				staleNS:    reaperNow.Add(-45 * time.Minute),
				inFlightNS: reaperNow.Add(-5 * time.Second),
			} {
				if _, err := certTestProvisioner(at).ensureAgent(context.Background(), dpClient, ns, reads); err == nil {
					t.Fatalf("provision in %s was meant to fail at the %s", ns, failAt)
				}
			}
			left := agentObjectsIn(t, dpClient, inFlightNS)
			if failAt != "Service" && !slices.Contains(left, "Service") {
				t.Fatalf("a provision that failed at the %s left %v without its Service", failAt, left)
			}

			r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
				&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})
			r.reapOnce(context.Background())

			if len(denied) > 0 {
				t.Fatalf("the sweep asked for %v across all namespaces, which the cluster-gateway refuses", denied)
			}
			if got := agentObjectsIn(t, dpClient, staleNS); len(got) > 0 {
				t.Errorf("idle partial provision was not reaped; left %v", got)
			}
			if got := agentObjectsIn(t, dpClient, inFlightNS); !slices.Equal(got, left) {
				t.Errorf("in-flight provision lost objects: had %v, now %v", left, got)
			}
		})
	}
}

// The cluster-gateway refuses cluster-wide Secret and ServiceAccount collections, so a
// sweep must reap everything without asking for either.
func TestReaperSweepsWithoutClusterWideSecretOrServiceAccountLists(t *testing.T) {
	const idleNS, orphanNS = "dp-default-idle-development", "dp-default-orphan-development"
	stale := rfc3339(reaperNow.Add(-2 * time.Hour))
	objs := append(remoteAgentObjects(idleNS, stale, true), readGrantObjects(idleNS, stale)...)
	objs = append(objs, orphanAgentObjects(orphanNS, stale)...)

	var denied []string
	dpClient := fake.NewClientBuilder().WithScheme(dataPlaneScheme(t)).WithObjects(objs...).
		WithInterceptorFuncs(gatewayFuncs(&denied)).Build()
	// The stand-in must refuse what the gateway refuses, or this test proves nothing.
	for _, list := range []client.ObjectList{&corev1.SecretList{}, &corev1.ServiceAccountList{}} {
		if err := dpClient.List(context.Background(), list); !apierrors.IsForbidden(err) {
			t.Fatalf("stand-in allowed a cluster-wide %T: %v", list, err)
		}
	}
	denied = nil

	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})
	r.reapOnce(context.Background())

	if len(denied) > 0 {
		t.Fatalf("the sweep asked for %v across all namespaces, which the cluster-gateway refuses", denied)
	}
	for _, ns := range []string{idleNS, orphanNS} {
		if got := agentObjectsIn(t, dpClient, ns); len(got) > 0 {
			t.Errorf("%s: expected every agent object reaped, left %v", ns, got)
		}
	}
}

// A delete that fails part-way keeps the Service, so the next sweep finds the namespace
// through it and finishes the job.
func TestReaperKeepsServiceUntilTheRestIsDeleted(t *testing.T) {
	const ns = "dp-default-halfdeleted-development"
	failSecretDelete := true
	dpClient := fake.NewClientBuilder().WithScheme(dataPlaneScheme(t)).
		WithObjects(remoteAgentObjects(ns, rfc3339(reaperNow.Add(-2*time.Hour)), true)...).
		WithInterceptorFuncs(interceptor.Funcs{
			Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				if _, isSecret := obj.(*corev1.Secret); isSecret && failSecretDelete {
					return errors.New("transient delete failure")
				}
				return c.Delete(ctx, obj, opts...)
			},
		}).Build()
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())
	if got := agentObjectsIn(t, dpClient, ns); !slices.Equal(got, []string{"Secret", "Service"}) {
		t.Fatalf("after a failed Secret delete, want the Secret and the Service kept, got %v", got)
	}

	failSecretDelete = false
	r.reapOnce(context.Background())
	if got := agentObjectsIn(t, dpClient, ns); len(got) > 0 {
		t.Fatalf("the next sweep should finish the delete; left %v", got)
	}
}

// readGrantObjects is the RBAC an authorized read leaves on an agent.
func readGrantObjects(ns, lastUsed string) []client.Object {
	meta := grantMeta(ns, lastUsed)
	return []client.Object{
		&rbacv1.Role{ObjectMeta: meta, Rules: []rbacv1.PolicyRule{{
			APIGroups: []string{""}, Resources: []string{"secrets"},
			Verbs: []string{"get"}, ResourceNames: []string{"db-creds"},
		}}},
		&rbacv1.RoleBinding{ObjectMeta: *meta.DeepCopy()},
	}
}

// Read permissions are dropped once unread for GrantTTL, even while the agent is busy.
func TestReaperDropsUnusedReadGrantsButKeepsTheAgent(t *testing.T) {
	const ns = "dp-default-tunneling-development"
	// Agent touched a moment ago by tunnel traffic; its read Role untouched for an hour.
	objs := append(
		remoteAgentObjects(ns, rfc3339(reaperNow.Add(-time.Minute)), true),
		readGrantObjects(ns, rfc3339(reaperNow.Add(-time.Hour)))...,
	)
	objs = append(objs, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
		Name: remoteAgentName, Namespace: ns,
		Labels: map[string]string{"app.kubernetes.io/managed-by": managedByLabelValue},
	}})
	dpClient := newDPClient(t, objs...)
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())

	key := client.ObjectKey{Namespace: ns, Name: remoteAgentName}
	for name, obj := range map[string]client.Object{
		"role":        &rbacv1.Role{},
		"rolebinding": &rbacv1.RoleBinding{},
	} {
		if err := dpClient.Get(context.Background(), key, obj); !apierrors.IsNotFound(err) {
			t.Errorf("%s should be reaped, got err=%v", name, err)
		}
	}
	// The agent and the ServiceAccount its pod names survive.
	for name, obj := range map[string]client.Object{
		"deployment":     &appsv1.Deployment{},
		"secret":         &corev1.Secret{},
		"serviceaccount": &corev1.ServiceAccount{},
	} {
		if err := dpClient.Get(context.Background(), key, obj); err != nil {
			t.Errorf("%s must survive: %v", name, err)
		}
	}
}

// A read Role refreshed within GrantTTL stays.
func TestReaperKeepsRecentlyUsedReadGrants(t *testing.T) {
	const ns = "dp-default-reading-development"
	objs := append(
		remoteAgentObjects(ns, rfc3339(reaperNow.Add(-time.Minute)), true),
		readGrantObjects(ns, rfc3339(reaperNow.Add(-time.Minute)))...,
	)
	dpClient := newDPClient(t, objs...)
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())

	if err := dpClient.Get(context.Background(),
		client.ObjectKey{Namespace: ns, Name: remoteAgentName}, &rbacv1.Role{}); err != nil {
		t.Fatalf("a read Role in use must survive: %v", err)
	}
}

// A read Role refreshed between the listing and the delete stays: the session that
// refreshed it holds a capability whose grant must outlive this sweep.
func TestReaperKeepsReadGrantRefreshedAfterListing(t *testing.T) {
	const ns = "dp-default-racing-development"
	objs := append(
		remoteAgentObjects(ns, rfc3339(reaperNow.Add(-time.Minute)), true),
		readGrantObjects(ns, rfc3339(reaperNow.Add(-time.Hour)))...,
	)

	var refreshed bool
	dpClient := newDPClient(t, objs...)
	racing := fake.NewClientBuilder().WithScheme(dpClient.Scheme()).
		WithObjects(objs...).
		WithInterceptorFuncs(interceptor.Funcs{
			List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
				if err := c.List(ctx, list, opts...); err != nil {
					return err
				}
				if _, isRoles := list.(*rbacv1.RoleList); !isRoles || refreshed {
					return nil
				}
				// A resolve reads and re-stamps the Role after the snapshot is taken.
				refreshed = true
				live := &rbacv1.Role{}
				if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: remoteAgentName}, live); err != nil {
					return err
				}
				live.Annotations[lastUsedAnnotation] = rfc3339(reaperNow)
				return c.Update(ctx, live)
			},
		}).Build()

	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": racing}})

	r.reapOnce(context.Background())

	if !refreshed {
		t.Fatal("the Role listing never happened, so the race was not exercised")
	}
	key := client.ObjectKey{Namespace: ns, Name: remoteAgentName}
	for name, obj := range map[string]client.Object{
		"role":        &rbacv1.Role{},
		"rolebinding": &rbacv1.RoleBinding{},
	} {
		if err := racing.Get(context.Background(), key, obj); err != nil {
			t.Errorf("%s refreshed since the listing must survive: %v", name, err)
		}
	}
}

// grantMeta is the metadata an authorized read leaves on one RBAC object.
func grantMeta(ns, lastUsed string) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name:        remoteAgentName,
		Namespace:   ns,
		Labels:      map[string]string{"app.kubernetes.io/managed-by": managedByLabelValue},
		Annotations: map[string]string{lastUsedAnnotation: lastUsed},
	}
}

// A RoleBinding whose Role delete landed while its own failed. It grants nothing, and
// the next sweep collects it rather than waiting for the agent to go.
func TestReaperReapsRoleBindingLeftWithoutARole(t *testing.T) {
	const ns = "dp-default-halfreaped-development"
	objs := append(
		remoteAgentObjects(ns, rfc3339(reaperNow.Add(-time.Minute)), true),
		&rbacv1.RoleBinding{ObjectMeta: grantMeta(ns, rfc3339(reaperNow.Add(-time.Hour)))},
	)
	dpClient := newDPClient(t, objs...)
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())

	key := client.ObjectKey{Namespace: ns, Name: remoteAgentName}
	if err := dpClient.Get(context.Background(), key, &rbacv1.RoleBinding{}); !apierrors.IsNotFound(err) {
		t.Errorf("a binding with no Role should be reaped, got err=%v", err)
	}
	if err := dpClient.Get(context.Background(), key, &appsv1.Deployment{}); err != nil {
		t.Errorf("the agent must survive: %v", err)
	}
}

// A live session refreshes its Role on every read, while the RoleBinding's stamp moves
// only when a resolve re-applies it. A stale-looking binding whose Role is still there
// must be left alone -- sweeping it would revoke a grant in use.
func TestReaperKeepsRoleBindingWhoseRoleIsLive(t *testing.T) {
	const ns = "dp-default-longsession-development"
	objs := append(
		remoteAgentObjects(ns, rfc3339(reaperNow.Add(-time.Minute)), true),
		// Role read a moment ago; binding applied at resolve, an hour back.
		&rbacv1.Role{ObjectMeta: grantMeta(ns, rfc3339(reaperNow.Add(-time.Minute))), Rules: []rbacv1.PolicyRule{{
			APIGroups: []string{""}, Resources: []string{"secrets"},
			Verbs: []string{"get"}, ResourceNames: []string{"db-creds"},
		}}},
		&rbacv1.RoleBinding{ObjectMeta: grantMeta(ns, rfc3339(reaperNow.Add(-time.Hour)))},
	)
	dpClient := newDPClient(t, objs...)
	r := newReaper(t, []client.Object{reaperDataPlane("dp-1")},
		&fakeDataPlaneClientProvider{clients: map[string]client.Client{"dp-1": dpClient}})

	r.reapOnce(context.Background())

	key := client.ObjectKey{Namespace: ns, Name: remoteAgentName}
	for name, obj := range map[string]client.Object{
		"role":        &rbacv1.Role{},
		"rolebinding": &rbacv1.RoleBinding{},
	} {
		if err := dpClient.Get(context.Background(), key, obj); err != nil {
			t.Errorf("%s of a live session must survive: %v", name, err)
		}
	}
}
