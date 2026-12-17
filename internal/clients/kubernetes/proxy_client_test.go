// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	k8sscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// ───────────────────────── Test helpers ─────────────────────────

func newTestProxyClient(t *testing.T, handler http.HandlerFunc) *ProxyClient {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	return &ProxyClient{
		gatewayURL:  server.URL,
		planeType:   "dataplane",
		planeID:     "test-plane",
		crNamespace: "test-ns",
		crName:      "test-cr",
		httpClient:  server.Client(),
		scheme:      k8sscheme.Scheme,
	}
}

func fakeResponse(statusCode int, body string) *http.Response {
	return &http.Response{
		StatusCode: statusCode,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func boolPtr(b bool) *bool { return &b }

type unknownRuntimeObject struct {
	metav1.TypeMeta
}

func (o *unknownRuntimeObject) DeepCopyObject() runtime.Object {
	if o == nil {
		return nil
	}
	copy := *o
	return &copy
}

const (
	testPodName      = "nginx"
	testPodNamespace = "default"

	testPodJSON     = `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"nginx","namespace":"default"}}`
	testPodListJSON = `{"apiVersion":"v1","kind":"PodList","metadata":{},"items":[{"metadata":{"name":"nginx","namespace":"default"}}]}`
)

// ───────────────────────── Pure-logic helper tests ─────────────────────────

func TestNewProxyClientValidation(t *testing.T) {
	tests := []struct {
		name            string
		gatewayURL      string
		planeIdentifier string
		crNamespace     string
		crName          string
		tlsConfig       *ProxyTLSConfig
		wantErr         string
	}{
		{
			name:            "empty gateway URL",
			gatewayURL:      "",
			planeIdentifier: "dataplane/test-plane",
			crNamespace:     "test-ns",
			crName:          "test-cr",
			wantErr:         "gatewayURL is required",
		},
		{
			name:            "empty plane identifier",
			gatewayURL:      "https://gateway.example.com",
			planeIdentifier: "",
			crNamespace:     "test-ns",
			crName:          "test-cr",
			wantErr:         "planeIdentifier is required",
		},
		{
			name:            "empty CR name",
			gatewayURL:      "https://gateway.example.com",
			planeIdentifier: "dataplane/test-plane",
			crNamespace:     "test-ns",
			crName:          "",
			wantErr:         "crName is required",
		},
		{
			name:            "invalid plane identifier format",
			gatewayURL:      "https://gateway.example.com",
			planeIdentifier: "dataplane-only",
			crNamespace:     "test-ns",
			crName:          "test-cr",
			wantErr:         "invalid planeIdentifier format",
		},
		{
			name:            "tls config build failure",
			gatewayURL:      "https://gateway.example.com",
			planeIdentifier: "dataplane/test-plane",
			crNamespace:     "test-ns",
			crName:          "test-cr",
			tlsConfig: &ProxyTLSConfig{
				CACertPath: "/path/does/not/exist/ca.crt",
			},
			wantErr: "failed to build TLS config",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewProxyClient(tt.gatewayURL, tt.planeIdentifier, tt.crNamespace, tt.crName, tt.tlsConfig)
			require.Error(t, err)
			assert.Nil(t, got)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestPluralizeKind(t *testing.T) {
	tests := []struct {
		kind string
		want string
	}{
		// Special-cased values
		{"Endpoints", "endpoints"},
		{"Ingress", "ingresses"},
		{"NetworkPolicy", "networkpolicies"},
		// Ends with 's' → add 'es'
		{"Class", "classes"},
		// Ends with 'x' → add 'es'
		{"Prefix", "prefixes"},
		// Ends with 'sh' → add 'es'
		{"Mesh", "meshes"},
		// Ends with 'ch' → add 'es'
		{"Patch", "patches"},
		// Ends with consonant-y → change to 'ies'
		{"StoragePolicy", "storagepolicies"},
		{"Canary", "canaries"},
		// Vowel-y → just add 's'
		{"Key", "keys"},
		// Default: just add 's'
		{"Pod", "pods"},
		{"Service", "services"},
		{"Deployment", "deployments"},
		{"ConfigMap", "configmaps"},
		{"Namespace", "namespaces"},
		{"Node", "nodes"},
	}

	for _, tt := range tests {
		t.Run(tt.kind, func(t *testing.T) {
			assert.Equal(t, tt.want, pluralizeKind(tt.kind))
		})
	}
}

func TestIsNamespaced(t *testing.T) {
	tests := []struct {
		kind string
		want bool
	}{
		// Cluster-scoped resources
		{"Namespace", false},
		{"Node", false},
		{"PersistentVolume", false},
		{"ClusterRole", false},
		{"ClusterRoleBinding", false},
		{"StorageClass", false},
		{"CustomResourceDefinition", false},
		{"APIService", false},
		{"ValidatingWebhookConfiguration", false},
		{"MutatingWebhookConfiguration", false},
		{"PriorityClass", false},
		// Namespaced resources (not in cluster-scoped map)
		{"Pod", true},
		{"Service", true},
		{"Deployment", true},
		{"ConfigMap", true},
		{"Secret", true},
		{"ServiceAccount", true},
	}

	for _, tt := range tests {
		t.Run(tt.kind, func(t *testing.T) {
			gvk := schema.GroupVersionKind{Kind: tt.kind}
			assert.Equal(t, tt.want, isNamespaced(gvk))
		})
	}
}

func TestGetGVK(t *testing.T) {
	// Pod is in the core group (empty string)
	pod := &corev1.Pod{}
	gvk, err := getGVK(pod, k8sscheme.Scheme)
	require.NoError(t, err)
	assert.Equal(t, "", gvk.Group)
	assert.Equal(t, "v1", gvk.Version)
	assert.Equal(t, "Pod", gvk.Kind)

	// ConfigMap is also core
	cm := &corev1.ConfigMap{}
	gvk, err = getGVK(cm, k8sscheme.Scheme)
	require.NoError(t, err)
	assert.Equal(t, "ConfigMap", gvk.Kind)
	assert.Equal(t, "v1", gvk.Version)

	// Unknown type should fail scheme lookup
	_, err = getGVK(&unknownRuntimeObject{}, k8sscheme.Scheme)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get GVK")
}

func TestBuildProxyTLSConfig(t *testing.T) {
	t.Run("nil config uses default verification", func(t *testing.T) {
		cfg, err := buildProxyTLSConfig(nil)
		require.NoError(t, err)
		assert.False(t, cfg.InsecureSkipVerify)
		assert.Equal(t, uint16(tls.VersionTLS12), cfg.MinVersion)
	})

	t.Run("empty config without CA uses default verification", func(t *testing.T) {
		cfg, err := buildProxyTLSConfig(&ProxyTLSConfig{})
		require.NoError(t, err)
		assert.False(t, cfg.InsecureSkipVerify)
		assert.Nil(t, cfg.RootCAs)
	})

	t.Run("Insecure=true opts into skipping verification", func(t *testing.T) {
		cfg, err := buildProxyTLSConfig(&ProxyTLSConfig{Insecure: true})
		require.NoError(t, err)
		assert.True(t, cfg.InsecureSkipVerify)
	})

	t.Run("Insecure=true short-circuits before reading CA", func(t *testing.T) {
		// Confirms that a misconfigured CA path is ignored when the caller has
		// explicitly opted into insecure mode — no surprise read errors.
		cfg, err := buildProxyTLSConfig(&ProxyTLSConfig{
			Insecure:   true,
			CACertPath: "/path/does/not/exist/ca.crt",
		})
		require.NoError(t, err)
		assert.True(t, cfg.InsecureSkipVerify)
		assert.Nil(t, cfg.RootCAs)
	})

	t.Run("Insecure=true still loads client cert for mTLS", func(t *testing.T) {
		certPEM, keyPEM := mustCreateSelfSignedCertAndKeyPEM(t)
		dir := t.TempDir()
		certFile := dir + "/client.crt"
		keyFile := dir + "/client.key"
		require.NoError(t, os.WriteFile(certFile, certPEM, 0o600))
		require.NoError(t, os.WriteFile(keyFile, keyPEM, 0o600))

		cfg, err := buildProxyTLSConfig(&ProxyTLSConfig{
			Insecure:       true,
			ClientCertPath: certFile,
			ClientKeyPath:  keyFile,
		})
		require.NoError(t, err)
		assert.True(t, cfg.InsecureSkipVerify)
		assert.Len(t, cfg.Certificates, 1)
	})

	t.Run("only ClientCertPath set returns asymmetric-config error", func(t *testing.T) {
		_, err := buildProxyTLSConfig(&ProxyTLSConfig{ClientCertPath: "/tmp/client.crt"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "both ClientCertPath and ClientKeyPath must be set")
	})

	t.Run("only ClientKeyPath set returns asymmetric-config error", func(t *testing.T) {
		_, err := buildProxyTLSConfig(&ProxyTLSConfig{ClientKeyPath: "/tmp/client.key"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "both ClientCertPath and ClientKeyPath must be set")
	})

	t.Run("invalid CA path returns error", func(t *testing.T) {
		_, err := buildProxyTLSConfig(&ProxyTLSConfig{CACertPath: "/path/does/not/exist/ca.crt"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to read CA certificate")
	})

	t.Run("invalid CA pem returns parse error", func(t *testing.T) {
		badCAFile := t.TempDir() + "/bad-ca.crt"
		err := os.WriteFile(badCAFile, []byte("not-a-cert"), 0o600)
		require.NoError(t, err)

		_, err = buildProxyTLSConfig(&ProxyTLSConfig{CACertPath: badCAFile})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to parse CA certificate")
	})

	t.Run("valid CA and invalid mTLS pair returns keypair error", func(t *testing.T) {
		caCertPEM := mustCreateSelfSignedCertPEM(t)
		caFile := t.TempDir() + "/ca.crt"
		err := os.WriteFile(caFile, caCertPEM, 0o600)
		require.NoError(t, err)

		_, err = buildProxyTLSConfig(&ProxyTLSConfig{
			CACertPath:     caFile,
			ClientCertPath: "/missing/client.crt",
			ClientKeyPath:  "/missing/client.key",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to load client certificate and key")
	})
}

func mustCreateSelfSignedCertPEM(t *testing.T) []byte {
	certPEM, _ := mustCreateSelfSignedCertAndKeyPEM(t)
	return certPEM
}

func mustCreateSelfSignedCertAndKeyPEM(t *testing.T) ([]byte, []byte) {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		IsCA:                  true,
		BasicConstraintsValid: true,
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return certPEM, keyPEM
}

func TestGetGVKForList(t *testing.T) {
	// PodList → Pod
	podList := &corev1.PodList{}
	gvk, err := getGVKForList(podList, k8sscheme.Scheme)
	require.NoError(t, err)
	assert.Equal(t, "Pod", gvk.Kind)
	assert.Equal(t, "v1", gvk.Version)
	assert.Equal(t, "", gvk.Group)

	// ConfigMapList → ConfigMap
	cmList := &corev1.ConfigMapList{}
	gvk, err = getGVKForList(cmList, k8sscheme.Scheme)
	require.NoError(t, err)
	assert.Equal(t, "ConfigMap", gvk.Kind)
}

func TestBuildGetPath(t *testing.T) {
	pc := &ProxyClient{}

	tests := []struct {
		name      string
		gvk       schema.GroupVersionKind
		namespace string
		resName   string
		want      string
	}{
		{
			name:      "core namespaced",
			gvk:       schema.GroupVersionKind{Group: "", Version: "v1", Kind: "Pod"},
			namespace: testPodNamespace,
			resName:   testPodName,
			want:      "/api/v1/namespaces/default/pods/nginx",
		},
		{
			name:      "core cluster-scoped",
			gvk:       schema.GroupVersionKind{Group: "", Version: "v1", Kind: "Namespace"},
			namespace: "",
			resName:   "kube-system",
			want:      "/api/v1/namespaces/kube-system",
		},
		{
			name:      "core cluster-scoped with namespace arg ignored",
			gvk:       schema.GroupVersionKind{Group: "", Version: "v1", Kind: "Node"},
			namespace: testPodNamespace, // should be ignored since Node is cluster-scoped
			resName:   "node-1",
			want:      "/api/v1/nodes/node-1",
		},
		{
			name:      "non-core namespaced",
			gvk:       schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
			namespace: testPodNamespace,
			resName:   "web",
			want:      "/apis/apps/v1/namespaces/default/deployments/web",
		},
		{
			name:      "non-core cluster-scoped",
			gvk:       schema.GroupVersionKind{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRole"},
			namespace: "",
			resName:   "admin",
			want:      "/apis/rbac.authorization.k8s.io/v1/clusterroles/admin",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := pc.buildGetPath(tt.gvk, tt.namespace, tt.resName)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestBuildListPath(t *testing.T) {
	pc := &ProxyClient{}

	tests := []struct {
		name      string
		gvk       schema.GroupVersionKind
		namespace string
		want      string
	}{
		{
			name:      "core namespaced",
			gvk:       schema.GroupVersionKind{Group: "", Version: "v1", Kind: "Pod"},
			namespace: testPodNamespace,
			want:      "/api/v1/namespaces/default/pods",
		},
		{
			name:      "core cluster-scoped",
			gvk:       schema.GroupVersionKind{Group: "", Version: "v1", Kind: "Namespace"},
			namespace: "",
			want:      "/api/v1/namespaces",
		},
		{
			name:      "non-core namespaced",
			gvk:       schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
			namespace: "ns1",
			want:      "/apis/apps/v1/namespaces/ns1/deployments",
		},
		{
			name:      "non-core cluster-scoped",
			gvk:       schema.GroupVersionKind{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRole"},
			namespace: "",
			want:      "/apis/rbac.authorization.k8s.io/v1/clusterroles",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := pc.buildListPath(tt.gvk, tt.namespace)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestBuildStatusPath(t *testing.T) {
	pc := &ProxyClient{}
	gvk := schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}

	got, err := pc.buildStatusPath(gvk, testPodNamespace, "web")
	require.NoError(t, err)
	assert.Equal(t, "/apis/apps/v1/namespaces/default/deployments/web/status", got)
}

// TestBuildPathDelegates verifies that buildCreatePath delegates to buildListPath,
// and that buildUpdatePath and buildDeletePath both delegate to buildGetPath.
func TestBuildPathDelegates(t *testing.T) {
	pc := &ProxyClient{}
	gvk := schema.GroupVersionKind{Group: "", Version: "v1", Kind: "Pod"}

	path := func(p string, err error) string {
		require.NoError(t, err)
		return p
	}
	assert.Equal(t, path(pc.buildListPath(gvk, testPodNamespace)), path(pc.buildCreatePath(gvk, testPodNamespace)), "buildCreatePath should delegate to buildListPath")
	assert.Equal(t, path(pc.buildGetPath(gvk, testPodNamespace, testPodName)), path(pc.buildUpdatePath(gvk, testPodNamespace, testPodName)), "buildUpdatePath should delegate to buildGetPath")
	assert.Equal(t, path(pc.buildGetPath(gvk, testPodNamespace, testPodName)), path(pc.buildDeletePath(gvk, testPodNamespace, testPodName)), "buildDeletePath should delegate to buildGetPath")
}

func TestBuildPathRejectsPartsThatAreNotOneSegment(t *testing.T) {
	pc := &ProxyClient{}
	configMap := schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}

	tests := []struct {
		name      string
		gvk       schema.GroupVersionKind
		namespace string
		resName   string
	}{
		{"a name that climbs out", configMap, "payments", "../../default"},
		{"a name with a slash", configMap, "payments", "orders/status"},
		{"a name with a percent sign", configMap, "payments", "orders%2Fstatus"},
		{"a dot-dot name", configMap, "payments", ".."},
		{"a name with a fragment", configMap, "payments", "orders#ignored"},
		{"a name with a query", configMap, "payments", "orders?x"},
		{"a namespace with a query", configMap, "kube-system?", "orders"},
		{"a namespace that climbs out", configMap, "../kube-system", "orders"},
		{"a group that climbs out", schema.GroupVersionKind{Group: "..", Version: "v1", Kind: "Widget"}, "payments", "orders"},
		{"a version that climbs out", schema.GroupVersionKind{Group: "apps", Version: "..", Kind: "Deployment"}, "payments", "orders"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pc.buildGetPath(tt.gvk, tt.namespace, tt.resName)
			assert.Error(t, err)
		})
	}

	_, err := pc.buildListPath(configMap, "../kube-system")
	assert.Error(t, err, "list path with a namespace that climbs out")

	// Names Kubernetes allows that aren't DNS names still pass.
	got, err := pc.buildGetPath(schema.GroupVersionKind{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRole"},
		"", "system:controller:job-controller")
	require.NoError(t, err)
	assert.Equal(t, "/apis/rbac.authorization.k8s.io/v1/clusterroles/system:controller:job-controller", got)
}

func TestProxyClientSendsNoRequestForANameThatClimbsOut(t *testing.T) {
	requests := 0
	pc := newTestProxyClient(t, func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"apiVersion":"v1","kind":"ConfigMapList","items":[]}`))
	})
	ctx := context.Background()
	escaping := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "../../default", Namespace: "payments"}}

	assert.Error(t, pc.Get(ctx, client.ObjectKey{Namespace: "payments", Name: "../../default"}, &corev1.ConfigMap{}))
	assert.Error(t, pc.Update(ctx, escaping.DeepCopy()))
	assert.Error(t, pc.Patch(ctx, escaping.DeepCopy(), client.MergeFrom(&corev1.ConfigMap{})))
	assert.Error(t, pc.Delete(ctx, escaping.DeepCopy()))
	assert.Error(t, pc.Status().Update(ctx, escaping.DeepCopy()))
	assert.Error(t, pc.List(ctx, &corev1.ConfigMapList{}, client.InNamespace("../kube-system")))
	assert.Error(t, pc.Get(ctx, client.ObjectKey{Namespace: "payments", Name: "orders#ignored"}, &corev1.ConfigMap{}))
	assert.Error(t, pc.Get(ctx, client.ObjectKey{Namespace: "payments", Name: "orders?x"}, &corev1.ConfigMap{}))
	assert.Zero(t, requests, "no request reaches the gateway")

	// A list's own query string is added after the check.
	require.NoError(t, pc.List(ctx, &corev1.ConfigMapList{}, client.InNamespace("payments"),
		client.MatchingLabels{"app": "orders"}))
	assert.Equal(t, 1, requests)
}

func TestBuildProxyURL(t *testing.T) {
	tests := []struct {
		name        string
		gatewayURL  string
		planeType   string
		planeID     string
		crNamespace string
		crName      string
		apiPath     string
		want        string
	}{
		{
			name:        "standard namespaced",
			gatewayURL:  "https://gateway.example.com",
			planeType:   "dataplane",
			planeID:     "prod",
			crNamespace: "acme",
			crName:      "dp1",
			apiPath:     "/api/v1/pods",
			want:        "https://gateway.example.com/api/proxy/dataplane/prod/acme/dp1/k8s/api/v1/pods",
		},
		{
			name:        "cluster-scoped with _cluster namespace",
			gatewayURL:  "https://gw",
			planeType:   "dataplane",
			planeID:     "shared",
			crNamespace: "_cluster",
			crName:      "shared-dp",
			apiPath:     "/api/v1/nodes",
			want:        "https://gw/api/proxy/dataplane/shared/_cluster/shared-dp/k8s/api/v1/nodes",
		},
		{
			name:        "workflowplane",
			gatewayURL:  "https://gw",
			planeType:   "workflowplane",
			planeID:     "ci",
			crNamespace: "team-a",
			crName:      "ci-wp",
			apiPath:     "/apis/argoproj.io/v1alpha1/workflows",
			want:        "https://gw/api/proxy/workflowplane/ci/team-a/ci-wp/k8s/apis/argoproj.io/v1alpha1/workflows",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pc := &ProxyClient{
				gatewayURL:  tt.gatewayURL,
				planeType:   tt.planeType,
				planeID:     tt.planeID,
				crNamespace: tt.crNamespace,
				crName:      tt.crName,
			}
			assert.Equal(t, tt.want, pc.buildProxyURL(tt.apiPath))
		})
	}
}

func TestBuildListQueryParams(t *testing.T) {
	pc := &ProxyClient{}

	t.Run("empty options", func(t *testing.T) {
		opts := &client.ListOptions{}
		assert.Empty(t, pc.buildListQueryParams(opts))
	})

	t.Run("label selector only", func(t *testing.T) {
		opts := &client.ListOptions{}
		client.MatchingLabels{"app": "web"}.ApplyToList(opts)
		got := pc.buildListQueryParams(opts)
		assert.Contains(t, got, "labelSelector=")
		assert.Contains(t, got, "app")
	})

	t.Run("limit only", func(t *testing.T) {
		opts := &client.ListOptions{Limit: 100}
		assert.Equal(t, "limit=100", pc.buildListQueryParams(opts))
	})

	t.Run("continue token only", func(t *testing.T) {
		opts := &client.ListOptions{Continue: "abc123"}
		assert.Equal(t, "continue=abc123", pc.buildListQueryParams(opts))
	})

	t.Run("limit and continue", func(t *testing.T) {
		opts := &client.ListOptions{Limit: 50, Continue: "tok"}
		got := pc.buildListQueryParams(opts)
		assert.Contains(t, got, "limit=50")
		assert.Contains(t, got, "continue=tok")
	})
}

func TestBuildPatchQueryParams(t *testing.T) {
	pc := &ProxyClient{}

	tests := []struct {
		name         string
		opts         *client.PatchOptions
		wantContains []string
		wantEmpty    bool
	}{
		{
			name:      "empty opts",
			opts:      &client.PatchOptions{},
			wantEmpty: true,
		},
		{
			name:         "field manager only",
			opts:         &client.PatchOptions{FieldManager: "my-controller"},
			wantContains: []string{"fieldManager=my-controller"},
		},
		{
			name:         "force true",
			opts:         &client.PatchOptions{Force: boolPtr(true)},
			wantContains: []string{"force=true"},
		},
		{
			name:      "force false",
			opts:      &client.PatchOptions{Force: boolPtr(false)},
			wantEmpty: true,
		},
		{
			name:         "field manager and force",
			opts:         &client.PatchOptions{FieldManager: "mgr", Force: boolPtr(true)},
			wantContains: []string{"fieldManager=mgr", "force=true"},
		},
		{
			name:         "dry run",
			opts:         &client.PatchOptions{DryRun: []string{metav1.DryRunAll}},
			wantContains: []string{"dryRun=All"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pc.buildPatchQueryParams(tt.opts)
			if tt.wantEmpty {
				assert.Empty(t, got)
				return
			}
			for _, want := range tt.wantContains {
				assert.Contains(t, got, want)
			}
		})
	}
}

func TestBuildSubResourcePatchQueryParams(t *testing.T) {
	pc := &ProxyClient{}

	t.Run("empty", func(t *testing.T) {
		opts := &client.SubResourcePatchOptions{}
		assert.Empty(t, pc.buildSubResourcePatchQueryParams(opts))
	})

	t.Run("field manager and force", func(t *testing.T) {
		opts := &client.SubResourcePatchOptions{}
		opts.FieldManager = "test-mgr"
		opts.Force = boolPtr(true)
		got := pc.buildSubResourcePatchQueryParams(opts)
		assert.Contains(t, got, "fieldManager=test-mgr")
		assert.Contains(t, got, "force=true")
	})

	t.Run("field manager is escaped", func(t *testing.T) {
		opts := &client.SubResourcePatchOptions{}
		opts.FieldManager = "controller#blue"
		opts.Force = boolPtr(true)
		assert.Equal(t, "fieldManager=controller%23blue&force=true", pc.buildSubResourcePatchQueryParams(opts))
	})

	t.Run("dry run", func(t *testing.T) {
		opts := (&client.SubResourcePatchOptions{}).ApplyOptions([]client.SubResourcePatchOption{
			client.FieldOwner("test-mgr"), client.DryRunAll})
		assert.Equal(t, "fieldManager=test-mgr&dryRun=All", pc.buildSubResourcePatchQueryParams(opts))
	})
}

func TestHandleErrorResponse(t *testing.T) {
	pc := &ProxyClient{}
	podGVK := schema.GroupVersionKind{Group: "", Version: "v1", Kind: "Pod"}

	tests := []struct {
		name       string
		statusCode int
		body       string
		errCheck   func(error) bool
		wantMsg    string
	}{
		{
			name:       "kubernetes Status object → StatusError",
			statusCode: http.StatusNotFound,
			body:       `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","message":"pods \"nginx\" not found","code":404}`,
			errCheck:   apierrors.IsNotFound,
		},
		{
			name:       "plain 404 body → NotFound",
			statusCode: http.StatusNotFound,
			body:       "pod not found",
			errCheck:   apierrors.IsNotFound,
		},
		{
			name:       "409 conflict",
			statusCode: http.StatusConflict,
			body:       "already exists",
			errCheck:   apierrors.IsConflict,
		},
		{
			name:       "403 forbidden",
			statusCode: http.StatusForbidden,
			body:       "forbidden",
			errCheck:   apierrors.IsForbidden,
		},
		{
			name:       "401 unauthorized",
			statusCode: http.StatusUnauthorized,
			body:       "unauthorized",
			errCheck:   apierrors.IsUnauthorized,
		},
		{
			name:       "400 bad request",
			statusCode: http.StatusBadRequest,
			body:       "bad request",
			errCheck:   apierrors.IsBadRequest,
		},
		{
			name:       "500 internal error",
			statusCode: http.StatusInternalServerError,
			body:       "internal error",
			errCheck:   apierrors.IsInternalError,
		},
		{
			name:       "503 service unavailable → internal error",
			statusCode: http.StatusServiceUnavailable,
			body:       "unavailable",
			errCheck:   apierrors.IsInternalError,
		},
		{
			name:       "unknown 418 → generic error with status code",
			statusCode: 418,
			body:       "teapot",
			wantMsg:    "418",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := fakeResponse(tt.statusCode, tt.body)
			err := pc.handleErrorResponse(resp, podGVK, testPodName)

			require.Error(t, err)
			if tt.errCheck != nil {
				assert.True(t, tt.errCheck(err), "errCheck failed for error: %v (type %T)", err, err)
			}
			if tt.wantMsg != "" {
				assert.Contains(t, err.Error(), tt.wantMsg)
			}
		})
	}
}

// ───────────────────────── ProxyClient HTTP CRUD tests ─────────────────────────

func TestProxyClientGet(t *testing.T) {
	t.Run("success returns populated object", func(t *testing.T) {
		var capturedMethod, capturedPath, capturedAccept string
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			capturedMethod = r.Method
			capturedPath = r.URL.Path
			capturedAccept = r.Header.Get("Accept")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(testPodJSON))
		})

		pod := &corev1.Pod{}
		err := pc.Get(context.Background(), client.ObjectKey{Namespace: testPodNamespace, Name: testPodName}, pod)

		require.NoError(t, err)
		assert.Equal(t, http.MethodGet, capturedMethod)
		assert.True(t, strings.HasSuffix(capturedPath, "/pods/nginx"), "path %q should end with /pods/nginx", capturedPath)
		assert.Equal(t, "application/json", capturedAccept)
		assert.Equal(t, testPodName, pod.Name)
	})

	t.Run("404 returns NotFound error", func(t *testing.T) {
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`))
		})

		pod := &corev1.Pod{}
		err := pc.Get(context.Background(), client.ObjectKey{Namespace: testPodNamespace, Name: testPodName}, pod)

		require.Error(t, err)
		assert.True(t, apierrors.IsNotFound(err), "expected NotFound error, got %T: %v", err, err)
	})

	t.Run("500 returns error", func(t *testing.T) {
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("internal error"))
		})

		pod := &corev1.Pod{}
		err := pc.Get(context.Background(), client.ObjectKey{Namespace: testPodNamespace, Name: testPodName}, pod)

		require.Error(t, err)
	})
}

func TestProxyClientList(t *testing.T) {
	t.Run("success returns list", func(t *testing.T) {
		var capturedPath string
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			capturedPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(testPodListJSON))
		})

		podList := &corev1.PodList{}
		err := pc.List(context.Background(), podList)

		require.NoError(t, err)
		assert.True(t, strings.HasSuffix(capturedPath, "/pods"), "list path %q should end with /pods", capturedPath)
		assert.Len(t, podList.Items, 1)
	})

	t.Run("with label selector adds query param", func(t *testing.T) {
		var capturedQuery string
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			capturedQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(testPodListJSON))
		})

		podList := &corev1.PodList{}
		err := pc.List(context.Background(), podList, client.MatchingLabels{"app": "web"})

		require.NoError(t, err)
		assert.Contains(t, capturedQuery, "labelSelector=")
	})

	t.Run("with namespace sets namespaced path", func(t *testing.T) {
		var capturedPath string
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			capturedPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(testPodListJSON))
		})

		podList := &corev1.PodList{}
		err := pc.List(context.Background(), podList, client.InNamespace("my-ns"))

		require.NoError(t, err)
		assert.Contains(t, capturedPath, "namespaces/my-ns")
	})

	t.Run("500 returns error", func(t *testing.T) {
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		})

		err := pc.List(context.Background(), &corev1.PodList{})
		require.Error(t, err)
	})
}

func TestProxyClientAlternateVersionDisappearsBeforeList(t *testing.T) {
	const proxyPrefix = "/api/proxy/dataplane/test-plane/test-ns/test-cr/k8s"
	var receivedListGET atomic.Bool
	pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case proxyPrefix + "/apis/people.example.com":
			_, _ = io.WriteString(w, `{"name":"people.example.com","versions":[{"groupVersion":"people.example.com/v2","version":"v2"}],"preferredVersion":{"groupVersion":"people.example.com/v2","version":"v2"}}`)
		case proxyPrefix + "/apis/people.example.com/v2":
			_, _ = io.WriteString(w, `{"groupVersion":"people.example.com/v2","resources":[{"name":"people","singularName":"person","namespaced":true,"kind":"Person","verbs":["get","list","delete"]}]}`)
		case proxyPrefix + "/apis/people.example.com/v2/namespaces/tenant/people":
			receivedListGET.Store(r.Method == http.MethodGet)
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","message":"the server could not find the requested resource","code":404}`)
		default:
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusBadRequest)
		}
	})

	requested := schema.GroupVersionKind{Group: "people.example.com", Version: "v1", Kind: "Person"}
	mapping, found, err := pc.FindAlternativeResource(context.Background(), requested)
	require.NoError(t, err)
	require.True(t, found)

	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(schema.GroupVersionKind{Group: mapping.GVK.Group, Version: mapping.GVK.Version, Kind: mapping.GVK.Kind + "List"})
	err = pc.ListWithResourceMapping(context.Background(), list, mapping, client.InNamespace("tenant"))
	assert.True(t, receivedListGET.Load(), "expected GET on the mapped people collection")
	require.Error(t, err)
	assert.True(t, apierrors.IsNotFound(err))
}

func TestProxyClientDiscoversAlternativeResourceVersion(t *testing.T) {
	const proxyPrefix = "/api/proxy/dataplane/test-plane/test-ns/test-cr/k8s"
	var capturedListPath, capturedDeletePath string
	var capturedDeleteOptions string
	pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case proxyPrefix + "/apis/people.example.com":
			_, _ = io.WriteString(w, `{"name":"people.example.com","versions":[{"groupVersion":"people.example.com/v2","version":"v2"}],"preferredVersion":{"groupVersion":"people.example.com/v2","version":"v2"}}`)
		case proxyPrefix + "/apis/people.example.com/v2":
			_, _ = io.WriteString(w, `{"groupVersion":"people.example.com/v2","resources":[{"name":"people","singularName":"person","namespaced":true,"kind":"Person","verbs":["get","list","delete"]}]}`)
		case proxyPrefix + "/apis/people.example.com/v2/namespaces/tenant/people":
			capturedListPath = r.URL.Path
			assert.Equal(t, "app=managed", r.URL.Query().Get("labelSelector"))
			_, _ = io.WriteString(w, `{"apiVersion":"people.example.com/v2","kind":"PersonList","metadata":{},"items":[{"apiVersion":"people.example.com/v2","kind":"Person","metadata":{"name":"one","namespace":"tenant","uid":"uid-1"}}]}`)
		case proxyPrefix + "/apis/people.example.com/v2/namespaces/tenant/people/one":
			capturedDeletePath = r.URL.Path
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			capturedDeleteOptions = string(body)
		default:
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
		}
	})

	requested := schema.GroupVersionKind{Group: "people.example.com", Version: "v1", Kind: "Person"}
	mapping, found, err := pc.FindAlternativeResource(context.Background(), requested)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, schema.GroupVersionKind{Group: "people.example.com", Version: "v2", Kind: "Person"}, mapping.GVK)
	assert.Equal(t, schema.GroupVersionResource{Group: "people.example.com", Version: "v2", Resource: "people"}, mapping.GVR)
	assert.True(t, mapping.Namespaced)

	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(schema.GroupVersionKind{Group: mapping.GVK.Group, Version: mapping.GVK.Version, Kind: mapping.GVK.Kind + "List"})
	err = pc.ListWithResourceMapping(context.Background(), list, mapping,
		client.InNamespace("tenant"), client.MatchingLabels{"app": "managed"})
	require.NoError(t, err)
	require.Len(t, list.Items, 1)
	assert.Equal(t, mapping.GVK, list.Items[0].GroupVersionKind())
	assert.Equal(t, proxyPrefix+"/apis/people.example.com/v2/namespaces/tenant/people", capturedListPath)

	uid := types.UID("uid-1")
	obj := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "one", "namespace": "tenant", "uid": string(uid)},
	}}
	obj.SetGroupVersionKind(mapping.GVK)
	require.NoError(t, pc.DeleteWithResourceMapping(context.Background(), obj, mapping, client.Preconditions{UID: &uid}))
	assert.Equal(t, proxyPrefix+"/apis/people.example.com/v2/namespaces/tenant/people/one", capturedDeletePath)
	assert.Contains(t, capturedDeleteOptions, `"uid":"uid-1"`)
}

func TestProxyClientAlternativeResourceDiscoveryErrors(t *testing.T) {
	pc := newTestProxyClient(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "discovery forbidden", http.StatusForbidden)
	})

	_, found, err := pc.FindAlternativeResource(context.Background(),
		schema.GroupVersionKind{Group: "widgets.example.com", Version: "v1", Kind: "CleanupWidget"})
	require.Error(t, err)
	assert.False(t, found)
	assert.Contains(t, err.Error(), "HTTP 403")
}

func TestProxyClientAlternativeResourceDiscoveryHTTPFailures(t *testing.T) {
	tests := []struct {
		name   string
		status int
	}{
		{name: "unauthorized", status: http.StatusUnauthorized},
		{name: "forbidden", status: http.StatusForbidden},
		{name: "throttled", status: http.StatusTooManyRequests},
		{name: "server error", status: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pc := newTestProxyClient(t, func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "discovery failed", tt.status)
			})
			_, found, err := pc.FindAlternativeResource(context.Background(),
				schema.GroupVersionKind{Group: "widgets.example.com", Version: "v1", Kind: "Widget"})
			require.Error(t, err)
			assert.False(t, found)
			assert.Contains(t, err.Error(), fmt.Sprintf("HTTP %d", tt.status))
		})
	}
}

func TestProxyClientAlternativeResourceDiscoveryDeadline(t *testing.T) {
	pc := newTestProxyClient(t, nil)
	start := time.Now()
	callerDeadline := start.Add(discoveryRequestTimeout / 2)
	ctx, cancel := context.WithDeadline(context.Background(), callerDeadline)
	defer cancel()

	for _, caller := range []context.Context{context.Background(), ctx} {
		pc.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			deadline, ok := req.Context().Deadline()
			require.True(t, ok)
			if want, bounded := caller.Deadline(); bounded {
				assert.Equal(t, want, deadline)
			} else {
				assert.False(t, deadline.Before(start.Add(discoveryRequestTimeout)))
				assert.False(t, deadline.After(time.Now().Add(discoveryRequestTimeout)))
			}
			return fakeResponse(http.StatusOK, "{}"), nil
		})
		_, _, err := pc.getDiscoveryDocument(caller, "/apis/people.example.com")
		require.NoError(t, err)
	}
}

type discoveryReadFunc func([]byte) (int, error)

func (f discoveryReadFunc) Read(p []byte) (int, error) { return f(p) }

func TestProxyClientAlternativeResourceDiscoveryCanceledDuringRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pc := newTestProxyClient(t, nil)
	pc.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		resp := fakeResponse(http.StatusNotFound, "")
		resp.Body = io.NopCloser(discoveryReadFunc(func([]byte) (int, error) {
			require.NoError(t, req.Context().Err())
			cancel()
			require.ErrorIs(t, req.Context().Err(), context.Canceled)
			return 0, req.Context().Err()
		}))
		return resp, nil
	})

	_, found, err := pc.FindAlternativeResource(ctx,
		schema.GroupVersionKind{Group: "people.example.com", Version: "v1", Kind: "Person"})
	require.ErrorIs(t, err, context.Canceled)
	assert.ErrorContains(t, err, "failed to read API discovery response")
	assert.False(t, found)
}

func TestProxyClientAlternativeResourceDiscoveryTransportFailure(t *testing.T) {
	pc := newTestProxyClient(t, nil)
	pc.httpClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("target plane unavailable")
	})

	_, found, err := pc.FindAlternativeResource(context.Background(),
		schema.GroupVersionKind{Group: "widgets.example.com", Version: "v1", Kind: "Widget"})
	require.Error(t, err)
	assert.False(t, found)
	assert.Contains(t, err.Error(), "target plane unavailable")
}

func TestProxyClientAlternativeResourceDiscoveryGatewayRoute404(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{name: "empty agent route response", body: "", wantErr: true},
		{name: "unexpected gateway body", body: "gateway route missing", wantErr: true},
		{name: "wrapped gateway 404 is ambiguous", body: "upstream route unavailable: 404 page not found", wantErr: true},
		{name: "kubernetes absent group", body: "404 page not found", wantErr: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pc := newTestProxyClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, tt.body)
			})
			_, found, err := pc.FindAlternativeResource(context.Background(),
				schema.GroupVersionKind{Group: "widgets.example.com", Version: "v1", Kind: "Widget"})
			if tt.wantErr {
				require.Error(t, err)
				assert.False(t, found)
				assert.Contains(t, err.Error(), "ambiguous API group discovery 404")
			} else {
				require.NoError(t, err)
				assert.False(t, found)
			}
		})
	}
}

func TestProxyClientAlternativeResourceDiscoveryRejectsMalformedDocuments(t *testing.T) {
	const proxyPrefix = "/api/proxy/dataplane/test-plane/test-ns/test-cr/k8s"
	pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == proxyPrefix+"/apis/people.example.com" {
			_, _ = io.WriteString(w, `{"name":`)
			return
		}
		http.Error(w, "unexpected path", http.StatusNotFound)
	})

	_, found, err := pc.FindAlternativeResource(context.Background(),
		schema.GroupVersionKind{Group: "people.example.com", Version: "v1", Kind: "Person"})
	require.Error(t, err)
	assert.False(t, found)
	assert.Contains(t, err.Error(), "failed to decode API group discovery")
}

func TestProxyClientDiscoversCoreResourceMapping(t *testing.T) {
	const proxyPrefix = "/api/proxy/dataplane/test-plane/test-ns/test-cr/k8s"
	pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case proxyPrefix + "/api":
			_, _ = io.WriteString(w, `{"versions":["v1"]}`)
		case proxyPrefix + "/api/v1":
			_, _ = io.WriteString(w, `{"groupVersion":"v1","resources":[{"name":"configmaps","singularName":"configmap","namespaced":true,"kind":"ConfigMap","verbs":["get","list","delete"]}]}`)
		default:
			http.Error(w, "unexpected path", http.StatusNotFound)
		}
	})

	mapping, found, err := pc.FindAlternativeResource(context.Background(),
		schema.GroupVersionKind{Group: "", Version: "v1", Kind: "ConfigMap"})
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, schema.GroupVersionResource{Group: "", Version: "v1", Resource: "configmaps"}, mapping.GVR)
	assert.True(t, mapping.Namespaced)
}

func TestProxyClientMappingAwareDeletePreservesUIDAndClassifies404(t *testing.T) {
	const proxyPrefix = "/api/proxy/dataplane/test-plane/test-ns/test-cr/k8s"
	tests := []struct {
		name       string
		body       string
		wantErr    bool
		wantErrMsg string
	}{
		{
			name: "missing object is success",
			body: `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","details":{"name":"gone","kind":"widgets"},"code":404}`,
		},
		{
			name:       "matching object details with Forbidden reason",
			body:       `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","details":{"name":"gone","kind":"widgets"},"code":404}`,
			wantErr:    true,
			wantErrMsg: "ambiguous HTTP 404",
		},
		{
			name:       "missing namespace is not missing object",
			body:       `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","message":"namespaces \"missing\" not found","details":{"name":"missing","kind":"namespaces"},"code":404}`,
			wantErr:    true,
			wantErrMsg: "namespaces",
		},
		{
			name:       "unserved kind propagates",
			body:       `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","message":"the server could not find the requested resource","code":404}`,
			wantErr:    true,
			wantErrMsg: "the server could not find",
		},
		{
			name:       "gateway route ambiguity propagates",
			body:       "404 page not found",
			wantErr:    true,
			wantErrMsg: "ambiguous HTTP 404",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodDelete, r.Method)
				assert.Equal(t, proxyPrefix+"/apis/widgets.example.com/v2/namespaces/tenant/widgets/gone", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, tt.body)
			})
			mapping := APIResourceMapping{
				GVK:        schema.GroupVersionKind{Group: "widgets.example.com", Version: "v2", Kind: "Widget"},
				GVR:        schema.GroupVersionResource{Group: "widgets.example.com", Version: "v2", Resource: "widgets"},
				Namespaced: true,
			}
			obj := &unstructured.Unstructured{}
			obj.SetGroupVersionKind(mapping.GVK)
			obj.SetNamespace("tenant")
			obj.SetName("gone")
			uid := types.UID("uid-gone")
			err := pc.DeleteWithResourceMapping(context.Background(), obj, mapping, client.Preconditions{UID: &uid})
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErrMsg)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestProxyClientAlternativeResourceDiscoveryStopsAtFirstMatch(t *testing.T) {
	const groupPath = "/api/proxy/dataplane/test-plane/test-ns/test-cr/k8s/apis/people.example.com"
	var v3Probes atomic.Int32
	pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case groupPath:
			_, _ = io.WriteString(w, `{"name":"people.example.com","versions":[{"groupVersion":"people.example.com/v3","version":"v3"},{"groupVersion":"people.example.com/v2","version":"v2"}],"preferredVersion":{"groupVersion":"people.example.com/v2","version":"v2"}}`)
		case groupPath + "/v2":
			_, _ = io.WriteString(w, `{"groupVersion":"people.example.com/v2","resources":[{"name":"people","namespaced":true,"kind":"Person"}]}`)
		case groupPath + "/v3":
			v3Probes.Add(1)
			http.Error(w, "discovery unavailable", http.StatusServiceUnavailable)
		default:
			t.Errorf("unexpected discovery path: %s", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusBadRequest)
		}
	})

	requested := schema.GroupVersionKind{Group: "people.example.com", Version: "v1", Kind: "Person"}
	mapping, found, err := pc.FindAlternativeResource(context.Background(), requested)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "v2", mapping.GVK.Version)
	assert.Zero(t, v3Probes.Load())

	// The same 503 must propagate when v3 is the requested version.
	requested.Version = "v3"
	_, found, err = pc.FindAlternativeResource(context.Background(), requested)
	require.ErrorContains(t, err, "HTTP 503")
	assert.False(t, found)
	assert.Equal(t, int32(1), v3Probes.Load())
}

func TestProxyClientAlternativeResourceDiscoveryFallsBackAcrossVersions(t *testing.T) {
	const groupPath = "/api/proxy/dataplane/test-plane/test-ns/test-cr/k8s/apis/people.example.com"
	type probe struct {
		path   string
		status int
		body   string
	}
	// After the requested and preferred versions, probe v10 before v2 in lexical order.
	group := probe{groupPath, http.StatusOK, `{
		"name":"people.example.com",
		"preferredVersion":{"groupVersion":"people.example.com/v3","version":"v3"},
		"versions":[{"groupVersion":"people.example.com/v2","version":"v2"},
		            {"groupVersion":"people.example.com/v10","version":"v10"},
		            {"groupVersion":"people.example.com/v3","version":"v3"},
		            {"groupVersion":"people.example.com/v10","version":"v10"}]
	}`}
	noPerson := func(version string) probe {
		return probe{groupPath + "/" + version, http.StatusOK, fmt.Sprintf(`{"groupVersion":"people.example.com/%s",
			"resources":[{"name":"teams","kind":"Team"},{"name":"people/status","kind":"Person"}]}`, version)}
	}
	people := func(version string) probe {
		return probe{groupPath + "/" + version, http.StatusOK, fmt.Sprintf(`{"groupVersion":"people.example.com/%s",
			"resources":[{"name":"people","kind":"Person","namespaced":true}]}`, version)}
	}
	notFound := probe{groupPath + "/v3", http.StatusNotFound,
		`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`}
	absent := probe{groupPath + "/v3", http.StatusNotFound, "404 page not found\n"}
	absentV10 := probe{groupPath + "/v10", http.StatusNotFound, "404 page not found\n"}
	ambiguous := probe{groupPath + "/v3", http.StatusNotFound, "gateway route missing"}
	authoritativeAbsenceGroup := probe{groupPath, http.StatusOK, `{
		"name":"people.example.com",
		"preferredVersion":{"groupVersion":"people.example.com/v3","version":"v3"},
		"versions":[{"groupVersion":"people.example.com/v3","version":"v3"}]
	}`}
	equivalentGroup := probe{groupPath, http.StatusOK, `{
		"name":"people.example.com",
		"preferredVersion":{"groupVersion":"people.example.com/v2","version":"v2"},
		"versions":[{"groupVersion":"people.example.com/v3","version":"v3"},
		            {"groupVersion":"people.example.com/v2","version":"v2"},
		            {"groupVersion":"people.example.com/v10","version":"v10"}]
	}`}
	incompleteGroup := probe{groupPath, http.StatusOK, `{
		"name":"people.example.com",
		"versions":[{"groupVersion":"people.example.com/v3","version":"v3"},{"version":"v4"}]
	}`}
	stalePreference := probe{groupPath, http.StatusOK, `{
		"name":"people.example.com",
		"preferredVersion":{"groupVersion":"people.example.com/v3","version":"v3"},
		"versions":[{"groupVersion":"people.example.com/v2","version":"v2"},
		            {"groupVersion":"people.example.com/v10","version":"v10"}]
	}`}

	type attempt struct {
		probes      []probe
		wantVersion string
		wantErr     string
	}
	const staleV3 = "advertised API version people.example.com/v3 became unavailable"
	tests := []struct {
		name      string
		requested string
		attempts  []attempt
	}{
		{
			"requested and preferred versions lack the kind", "v2",
			[]attempt{{probes: []probe{group, noPerson("v2"), noPerson("v3"), people("v10")}, wantVersion: "v10"}},
		},
		{
			"preferred version returns Kubernetes NotFound", "v1",
			[]attempt{{probes: []probe{group, notFound, people("v10")}, wantVersion: "v10"}},
		},
		{
			"preferred version is absent", "v1",
			[]attempt{{probes: []probe{group, absent, people("v10")}, wantVersion: "v10"}},
		},
		{
			"ambiguous version 404 stops discovery", "v1",
			[]attempt{{probes: []probe{group, ambiguous}, wantErr: "ambiguous API version discovery 404"}},
		},
		{
			"no version serves the kind", "v1",
			[]attempt{{probes: []probe{group, noPerson("v3"), noPerson("v10"), noPerson("v2"), group}}},
		},
		{
			"preferred version NotFound with a usable fallback", "v1",
			[]attempt{{probes: []probe{group, notFound, noPerson("v10"), people("v2")}, wantVersion: "v2"}},
		},
		{
			"advertised version NotFound without a usable mapping needs a retry", "v1",
			[]attempt{{probes: []probe{group, notFound, noPerson("v10"), noPerson("v2")}, wantErr: staleV3}},
		},
		{
			"advertised version plain-text absence without a usable mapping needs a retry", "v1",
			[]attempt{{
				probes:  []probe{group, noPerson("v3"), absentV10, noPerson("v2")},
				wantErr: "advertised API version people.example.com/v10 became unavailable",
			}},
		},
		{
			"authoritative discovery establishes genuine absence on a later pass", "v1",
			[]attempt{
				{probes: []probe{group, notFound, noPerson("v10"), noPerson("v2")}, wantErr: staleV3},
				{probes: []probe{authoritativeAbsenceGroup, noPerson("v3"), authoritativeAbsenceGroup}},
			},
		},
		{
			"order, duplicates and preferred version can change without changing the set", "v1",
			[]attempt{{probes: []probe{group, noPerson("v3"), noPerson("v10"), noPerson("v2"), equivalentGroup}}},
		},
		{
			"group disappears during refresh", "v1",
			[]attempt{{probes: []probe{authoritativeAbsenceGroup, noPerson("v3"), {groupPath, http.StatusNotFound, notFound.body}}}},
		},
		{
			"ambiguous group refresh cannot establish absence", "v1",
			[]attempt{{
				probes:  []probe{authoritativeAbsenceGroup, noPerson("v3"), {groupPath, http.StatusNotFound, ambiguous.body}},
				wantErr: "ambiguous API group discovery 404",
			}},
		},
		{
			"failed group refresh cannot establish absence", "v1",
			[]attempt{{
				probes:  []probe{authoritativeAbsenceGroup, noPerson("v3"), {groupPath, http.StatusServiceUnavailable, "unavailable"}},
				wantErr: "HTTP 503",
			}},
		},
		{
			"malformed group refresh cannot establish absence", "v1",
			[]attempt{{
				probes:  []probe{authoritativeAbsenceGroup, noPerson("v3"), {groupPath, http.StatusOK, `{"name":`}},
				wantErr: "failed to decode API group discovery",
			}},
		},
		{
			"incomplete version entry cannot be ignored during refresh", "v1",
			[]attempt{{
				probes:  []probe{authoritativeAbsenceGroup, noPerson("v3"), incompleteGroup},
				wantErr: `invalid discovered group version "" for version "v4"`,
			}},
		},
		{
			"stale preference cannot hide a removed version", "v1",
			[]attempt{{
				probes:  []probe{group, noPerson("v3"), noPerson("v10"), noPerson("v2"), stalePreference},
				wantErr: `did not advertise its preferred version "v3"`,
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var probes []probe
			for _, a := range tt.attempts {
				probes = append(probes, a.probes...)
			}
			var calls atomic.Int32
			pc := newTestProxyClient(t, nil)
			pc.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				i := int(calls.Add(1)) - 1
				if i >= len(probes) || req.Method != http.MethodGet || req.URL.RequestURI() != probes[i].path {
					t.Errorf("unexpected discovery request %d: %s %s", i+1, req.Method, req.URL.RequestURI())
					return fakeResponse(http.StatusBadRequest, "unexpected discovery request"), nil
				}
				return fakeResponse(probes[i].status, probes[i].body), nil
			})

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			requested := schema.GroupVersionKind{Group: "people.example.com", Version: tt.requested, Kind: "Person"}
			wantCalls := 0
			for _, a := range tt.attempts {
				mapping, found, err := pc.FindAlternativeResource(ctx, requested)
				wantCalls += len(a.probes)
				assert.Equal(t, wantCalls, int(calls.Load()))
				if a.wantErr != "" {
					require.ErrorContains(t, err, a.wantErr)
				} else {
					require.NoError(t, err)
				}
				wantFound := a.wantVersion != ""
				assert.Equal(t, wantFound, found)
				if wantFound {
					assert.Equal(t, APIResourceMapping{
						GVK:        schema.GroupVersionKind{Group: requested.Group, Version: a.wantVersion, Kind: requested.Kind},
						GVR:        schema.GroupVersionResource{Group: requested.Group, Version: a.wantVersion, Resource: "people"},
						Namespaced: true,
					}, mapping)
				} else {
					assert.Zero(t, mapping)
				}
			}
		})
	}
}

func TestProxyClientAlternativeResourceDiscoveryRetriesAfterKindMoves(t *testing.T) {
	const groupPath = "/api/proxy/dataplane/test-plane/test-ns/test-cr/k8s/apis/widgets.example.com"
	const updatedGroup = `{
		"name":"widgets.example.com",
		"preferredVersion":{"groupVersion":"widgets.example.com/v3","version":"v3"},
		"versions":[{"groupVersion":"widgets.example.com/v2","version":"v2"},
		            {"groupVersion":"widgets.example.com/v3","version":"v3"}]
	}`
	probes := []struct{ path, body string }{
		{groupPath, `{
			"name":"widgets.example.com",
			"preferredVersion":{"groupVersion":"widgets.example.com/v2","version":"v2"},
			"versions":[{"groupVersion":"widgets.example.com/v2","version":"v2"}]
		}`},
		// Widget moved to v3, but Team keeps the v2 endpoint available.
		{groupPath + "/v2", `{"groupVersion":"widgets.example.com/v2","resources":[{"name":"teams","kind":"Team"}]}`},
		{groupPath, updatedGroup},
		// The next reconciliation should stop at the preferred v3 mapping.
		{groupPath, updatedGroup},
		{groupPath + "/v3", `{"groupVersion":"widgets.example.com/v3","resources":[{"name":"widgets","kind":"Widget","namespaced":true}]}`},
	}
	pc := newTestProxyClient(t, nil)
	calls := 0
	pc.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Less(t, calls, len(probes), "unexpected discovery request %s", req.URL.RequestURI())
		p := probes[calls]
		calls++
		require.Equal(t, http.MethodGet, req.Method)
		require.Equal(t, p.path, req.URL.RequestURI())
		return fakeResponse(http.StatusOK, p.body), nil
	})

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	requested := schema.GroupVersionKind{Group: "widgets.example.com", Version: "v1", Kind: "Widget"}
	mapping, found, err := pc.FindAlternativeResource(ctx, requested)
	require.Equal(t, 3, calls)
	require.ErrorContains(t, err, `advertised API versions for "widgets.example.com" changed during discovery from [v2] to [v2 v3]`)
	assert.False(t, found)
	assert.Zero(t, mapping)

	mapping, found, err = pc.FindAlternativeResource(ctx, requested)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, len(probes), calls)
	v3 := schema.GroupVersion{Group: requested.Group, Version: "v3"}
	assert.Equal(t, APIResourceMapping{
		GVK: v3.WithKind("Widget"), GVR: v3.WithResource("widgets"), Namespaced: true,
	}, mapping)
}

func TestProxyClientAlternativeResourceDiscoveryKeepsServedVersion(t *testing.T) {
	const proxyPrefix = "/api/proxy/dataplane/test-plane/test-ns/test-cr/k8s"
	pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case proxyPrefix + "/apis/people.example.com":
			_, _ = io.WriteString(w, `{"name":"people.example.com","versions":[{"groupVersion":"people.example.com/v1","version":"v1"},{"groupVersion":"people.example.com/v2","version":"v2"}],"preferredVersion":{"groupVersion":"people.example.com/v2","version":"v2"}}`)
		case proxyPrefix + "/apis/people.example.com/v1":
			_, _ = io.WriteString(w, `{"groupVersion":"people.example.com/v1","resources":[{"name":"people","singularName":"person","namespaced":true,"kind":"Person","verbs":["get","list","delete"]}]}`)
		case proxyPrefix + "/apis/people.example.com/v2":
			_, _ = io.WriteString(w, `{"groupVersion":"people.example.com/v2","resources":[{"name":"people","singularName":"person","namespaced":true,"kind":"Person","verbs":["get","list","delete"]}]}`)
		default:
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
		}
	})

	mapping, found, err := pc.FindAlternativeResource(context.Background(),
		schema.GroupVersionKind{Group: "people.example.com", Version: "v1", Kind: "Person"})
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, schema.GroupVersionKind{Group: "people.example.com", Version: "v1", Kind: "Person"}, mapping.GVK)
	assert.Equal(t, "people", mapping.GVR.Resource)
}

func TestProxyClientAlternativeResourceDiscoveryRejectsEmptyVersions(t *testing.T) {
	const proxyPrefix = "/api/proxy/dataplane/test-plane/test-ns/test-cr/k8s"
	pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != proxyPrefix+"/apis/people.example.com" {
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"people.example.com","versions":[]}`)
	})

	_, found, err := pc.FindAlternativeResource(context.Background(),
		schema.GroupVersionKind{Group: "people.example.com", Version: "v1", Kind: "Person"})
	require.Error(t, err)
	assert.False(t, found)
	assert.Contains(t, err.Error(), "advertised no versions")
}

func TestBuildListPathForDiscoveredClusterScopedResource(t *testing.T) {
	pc := &ProxyClient{}
	mapping := APIResourceMapping{
		GVK:        schema.GroupVersionKind{Group: "people.example.com", Version: "v2", Kind: "Person"},
		GVR:        schema.GroupVersionResource{Group: "people.example.com", Version: "v2", Resource: "people"},
		Namespaced: false,
	}

	got, err := pc.buildListPathForMapping(mapping, "tenant")
	require.NoError(t, err)
	assert.Equal(t, "/apis/people.example.com/v2/people", got)
}

func TestProxyClientCreate(t *testing.T) {
	t.Run("success updates object from response", func(t *testing.T) {
		var capturedMethod, capturedContentType string
		var capturedPath string
		const serverAssignedUID = "server-assigned-uid-abc123"
		serverResponse := `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"nginx","namespace":"default","uid":"` + serverAssignedUID + `","resourceVersion":"42"}}`
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			capturedMethod = r.Method
			capturedContentType = r.Header.Get("Content-Type")
			capturedPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(serverResponse))
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		err := pc.Create(context.Background(), pod)

		require.NoError(t, err)
		assert.Equal(t, http.MethodPost, capturedMethod)
		assert.Equal(t, "application/json", capturedContentType)
		// Create path should not include the pod name (collection path)
		assert.False(t, strings.HasSuffix(capturedPath, "/"+testPodName), "create path %q should not end with resource name", capturedPath)
		// Server-assigned fields must be decoded back into the passed-in object
		assert.Equal(t, serverAssignedUID, string(pod.UID), "pod.UID should be set from server response")
		assert.Equal(t, "42", pod.ResourceVersion, "pod.ResourceVersion should be set from server response")
	})

	t.Run("409 conflict returns error", func(t *testing.T) {
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte("already exists"))
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		err := pc.Create(context.Background(), pod)

		require.Error(t, err)
		assert.True(t, apierrors.IsConflict(err), "expected Conflict, got %T: %v", err, err)
	})
}

func TestProxyClientUpdate(t *testing.T) {
	t.Run("success with PUT method", func(t *testing.T) {
		var capturedMethod string
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			capturedMethod = r.Method
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(testPodJSON))
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		err := pc.Update(context.Background(), pod)

		require.NoError(t, err)
		assert.Equal(t, http.MethodPut, capturedMethod)
	})

	t.Run("404 not found returns error", func(t *testing.T) {
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("not found"))
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		err := pc.Update(context.Background(), pod)

		require.Error(t, err)
		assert.True(t, apierrors.IsNotFound(err), "expected NotFound, got %T: %v", err, err)
	})
}

func TestProxyClientPatch(t *testing.T) {
	t.Run("merge patch uses correct content-type", func(t *testing.T) {
		var capturedMethod, capturedContentType string
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			capturedMethod = r.Method
			capturedContentType = r.Header.Get("Content-Type")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(testPodJSON))
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		patch := client.RawPatch(types.MergePatchType, []byte(`{"metadata":{"labels":{"x":"y"}}}`))
		err := pc.Patch(context.Background(), pod, patch)

		require.NoError(t, err)
		assert.Equal(t, http.MethodPatch, capturedMethod)
		assert.Equal(t, string(types.MergePatchType), capturedContentType)
	})

	t.Run("patch with field manager adds query param", func(t *testing.T) {
		var capturedQuery string
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			capturedQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(testPodJSON))
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		patch := client.RawPatch(types.MergePatchType, []byte(`{}`))
		err := pc.Patch(context.Background(), pod, patch, &client.PatchOptions{FieldManager: "test-ctrl"})

		require.NoError(t, err)
		assert.Contains(t, capturedQuery, "fieldManager=test-ctrl")
	})

	t.Run("a dry run is sent as one", func(t *testing.T) {
		var capturedQuery string
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			capturedQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(testPodJSON))
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		err := pc.Patch(context.Background(), pod, client.Apply, client.ForceOwnership, client.FieldOwner("test-ctrl"), client.DryRunAll)

		require.NoError(t, err)
		assert.Equal(t, "fieldManager=test-ctrl&force=true&dryRun=All", capturedQuery)
	})

	t.Run("a field manager with a # keeps the dry run", func(t *testing.T) {
		var capturedQuery url.Values
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			capturedQuery = r.URL.Query()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(testPodJSON))
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		err := pc.Patch(context.Background(), pod, client.Apply, client.FieldOwner("controller#blue"), client.DryRunAll)

		require.NoError(t, err)
		assert.Equal(t, "controller#blue", capturedQuery.Get("fieldManager"))
		assert.Equal(t, []string{"All"}, capturedQuery["dryRun"])
	})
}

func TestProxyClientDelete(t *testing.T) {
	t.Run("200 OK is success", func(t *testing.T) {
		var capturedMethod string
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			capturedMethod = r.Method
			w.WriteHeader(http.StatusOK)
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		err := pc.Delete(context.Background(), pod)

		require.NoError(t, err)
		assert.Equal(t, http.MethodDelete, capturedMethod)
	})

	t.Run("202 Accepted is success", func(t *testing.T) {
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusAccepted)
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		assert.NoError(t, pc.Delete(context.Background(), pod))
	})

	t.Run("404 is not an error for delete", func(t *testing.T) {
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		// 404 on delete is intentionally treated as success
		assert.NoError(t, pc.Delete(context.Background(), pod))
	})

	t.Run("500 returns error", func(t *testing.T) {
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("internal error"))
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		require.Error(t, pc.Delete(context.Background(), pod))
	})

	options := []struct {
		name     string
		opts     []client.DeleteOption
		wantType string
		wantBody string
	}{
		{name: "no options"},
		{
			name:     "a UID",
			opts:     []client.DeleteOption{client.Preconditions{UID: ptr.To(types.UID("1234"))}},
			wantType: "application/json",
			wantBody: `{"preconditions":{"uid":"1234"}}`,
		},
		{
			name:     "a resourceVersion",
			opts:     []client.DeleteOption{client.Preconditions{ResourceVersion: ptr.To("42")}},
			wantType: "application/json",
			wantBody: `{"preconditions":{"resourceVersion":"42"}}`,
		},
		{
			name: "several options",
			opts: []client.DeleteOption{client.GracePeriodSeconds(0),
				client.PropagationPolicy(metav1.DeletePropagationForeground), client.DryRunAll},
			wantType: "application/json",
			wantBody: `{"gracePeriodSeconds":0,"propagationPolicy":"Foreground","dryRun":["All"]}`,
		},
	}
	for _, tt := range options {
		t.Run("sends "+tt.name, func(t *testing.T) {
			var capturedType, capturedBody string
			pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				capturedType, capturedBody = r.Header.Get("Content-Type"), string(body)
				w.WriteHeader(http.StatusOK)
			})

			pod := &corev1.Pod{}
			pod.Name = testPodName
			pod.Namespace = testPodNamespace
			require.NoError(t, pc.Delete(context.Background(), pod, tt.opts...))

			assert.Equal(t, tt.wantType, capturedType)
			assert.Equal(t, tt.wantBody, capturedBody)
		})
	}
}

func TestProxyClientStatusUpdate(t *testing.T) {
	t.Run("status update uses PUT to /status path", func(t *testing.T) {
		var capturedMethod, capturedPath string
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			capturedMethod = r.Method
			capturedPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(testPodJSON))
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		err := pc.Status().Update(context.Background(), pod)

		require.NoError(t, err)
		assert.Equal(t, http.MethodPut, capturedMethod)
		assert.True(t, strings.HasSuffix(capturedPath, "/status"), "path %q should end with /status", capturedPath)
	})

	t.Run("status create is not supported", func(t *testing.T) {
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {})
		pod := &corev1.Pod{}
		require.Error(t, pc.Status().Create(context.Background(), pod, pod))
	})
}

func TestProxyClientStatusPatch(t *testing.T) {
	t.Run("status patch uses PATCH to /status path", func(t *testing.T) {
		var capturedMethod, capturedPath, capturedContentType string
		pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {
			capturedMethod = r.Method
			capturedPath = r.URL.Path
			capturedContentType = r.Header.Get("Content-Type")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(testPodJSON))
		})

		pod := &corev1.Pod{}
		pod.Name = testPodName
		pod.Namespace = testPodNamespace
		patch := client.RawPatch(types.MergePatchType, []byte(`{"status":{}}`))
		err := pc.Status().Patch(context.Background(), pod, patch)

		require.NoError(t, err)
		assert.Equal(t, http.MethodPatch, capturedMethod)
		assert.True(t, strings.HasSuffix(capturedPath, "/status"), "path %q should end with /status", capturedPath)
		assert.Equal(t, string(types.MergePatchType), capturedContentType)
	})
}

func TestProxyClientStubs(t *testing.T) {
	pc := newTestProxyClient(t, func(w http.ResponseWriter, r *http.Request) {})

	t.Run("DeleteAllOf returns not-implemented error", func(t *testing.T) {
		err := pc.DeleteAllOf(context.Background(), &corev1.Pod{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not implemented")
	})

	t.Run("SubResource.Get returns not-implemented", func(t *testing.T) {
		err := pc.SubResource("logs").Get(context.Background(), &corev1.Pod{}, &corev1.Pod{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not implemented")
	})

	t.Run("SubResource.Create returns not-implemented", func(t *testing.T) {
		err := pc.SubResource("logs").Create(context.Background(), &corev1.Pod{}, &corev1.Pod{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not implemented")
	})

	t.Run("SubResource.Update returns not-implemented", func(t *testing.T) {
		err := pc.SubResource("logs").Update(context.Background(), &corev1.Pod{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not implemented")
	})

	t.Run("SubResource.Patch returns not-implemented", func(t *testing.T) {
		patch := client.RawPatch(types.MergePatchType, []byte(`{}`))
		err := pc.SubResource("logs").Patch(context.Background(), &corev1.Pod{}, patch)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not implemented")
	})

	t.Run("Scheme returns non-nil", func(t *testing.T) {
		assert.NotNil(t, pc.Scheme())
	})

	t.Run("RESTMapper returns nil", func(t *testing.T) {
		assert.Nil(t, pc.RESTMapper())
	})

	t.Run("GroupVersionKindFor returns Pod GVK", func(t *testing.T) {
		gvk, err := pc.GroupVersionKindFor(&corev1.Pod{})
		require.NoError(t, err)
		assert.Equal(t, "Pod", gvk.Kind)
	})

	t.Run("IsObjectNamespaced Pod returns true", func(t *testing.T) {
		namespaced, err := pc.IsObjectNamespaced(&corev1.Pod{})
		require.NoError(t, err)
		assert.True(t, namespaced, "Pod should be namespaced")
	})

	t.Run("IsObjectNamespaced Namespace returns false", func(t *testing.T) {
		namespaced, err := pc.IsObjectNamespaced(&corev1.Namespace{})
		require.NoError(t, err)
		assert.False(t, namespaced, "Namespace resource should not be namespaced")
	})
}
