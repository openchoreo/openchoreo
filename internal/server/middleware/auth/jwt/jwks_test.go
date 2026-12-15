// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package jwt

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// testJWK builds an RSA JWK with the given kid.
func testJWK(t *testing.T, kid string) JWK {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("failed to generate RSA key: %v", err)
	}
	return JWK{
		Kid: kid,
		Kty: "RSA",
		Alg: "RS256",
		N:   base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		E:   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
	}
}

func newTestCache(url string, cooldown time.Duration) *jwksCache {
	return &jwksCache{
		keys:            make(map[string]*cachedJWK),
		jwksURL:         url,
		refreshInterval: time.Hour,
		httpClient:      &http.Client{Timeout: 5 * time.Second},
		logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		refreshCooldown: cooldown,
	}
}

// After the provider rotates in a new key, a token signed with it should be
// accepted right away, not after the next hourly refresh.
func TestJWKSCache_FindsRotatedKey(t *testing.T) {
	oldKey, newKey := testJWK(t, "old-key"), testJWK(t, "new-key")

	var mu sync.Mutex
	served := JWKS{Keys: []JWK{oldKey}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.NewEncoder(w).Encode(served)
	}))
	defer server.Close()

	cache := newTestCache(server.URL, 0)

	if _, err := cache.lookupKey("old-key", "RS256"); err != nil {
		t.Fatalf("expected old key to be found, got: %v", err)
	}

	// The provider rotates its signing key.
	mu.Lock()
	served = JWKS{Keys: []JWK{newKey}}
	mu.Unlock()

	if _, err := cache.lookupKey("new-key", "RS256"); err != nil {
		t.Fatalf("expected rotated key to be found, got: %v", err)
	}
}

// When the provider is down, we should not call it on every request.
func TestJWKSCache_ProviderDownIsNotCalledOnEveryRequest(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	cache := newTestCache(server.URL, time.Minute)

	for range 50 {
		if _, err := cache.lookupKey("some-key", "RS256"); err == nil {
			t.Fatal("expected an error while the provider is down")
		}
	}

	if got := hits.Load(); got != 1 {
		t.Fatalf("expected 1 call to the provider, got %d", got)
	}
}

// A kid we already have should not trigger a fetch.
func TestJWKSCache_KnownKeyDoesNotFetch(t *testing.T) {
	var hits atomic.Int32
	key := testJWK(t, "key-1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_ = json.NewEncoder(w).Encode(JWKS{Keys: []JWK{key}})
	}))
	defer server.Close()

	cache := newTestCache(server.URL, 0)

	for range 20 {
		if _, err := cache.lookupKey("key-1", "RS256"); err != nil {
			t.Fatalf("expected key to be found, got: %v", err)
		}
	}

	if got := hits.Load(); got != 1 {
		t.Fatalf("expected 1 call to the provider, got %d", got)
	}
}

// A slow fetch should not stop other requests from reading keys we already have.
func TestJWKSCache_SlowFetchDoesNotBlockReads(t *testing.T) {
	key := testJWK(t, "key-1")
	release := make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) > 1 {
			<-release // every fetch after the first one hangs until the test ends
		}
		_ = json.NewEncoder(w).Encode(JWKS{Keys: []JWK{key}})
	}))
	defer server.Close()
	defer close(release)

	cache := newTestCache(server.URL, 0)
	if _, err := cache.lookupKey("key-1", "RS256"); err != nil {
		t.Fatalf("expected key to be found, got: %v", err)
	}

	// An unknown kid starts a fetch that hangs.
	go func() { _, _ = cache.lookupKey("unknown", "RS256") }()
	for calls.Load() < 2 {
		time.Sleep(time.Millisecond)
	}

	done := make(chan struct{})
	go func() {
		_, _ = cache.getKey("key-1", "RS256")
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("reading a known key was blocked by a slow fetch")
	}
}
