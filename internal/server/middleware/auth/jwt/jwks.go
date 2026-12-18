// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package jwt

import (
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// JWK represents a JSON Web Key
type JWK struct {
	Kid string   `json:"kid"`
	Kty string   `json:"kty"`
	Use string   `json:"use"`
	N   string   `json:"n"`
	E   string   `json:"e"`
	Alg string   `json:"alg"`
	X5c []string `json:"x5c,omitempty"`
}

// JWKS represents a JSON Web Key Set
type JWKS struct {
	Keys []JWK `json:"keys"`
}

// cachedJWK holds a JWK and its parsed RSA public key
type cachedJWK struct {
	JWK       JWK
	PublicKey *rsa.PublicKey
}

// jwksRefreshCooldown is the shortest gap between two JWKS fetches.
// Without it, a down provider or tokens with unknown kids would trigger a fetch on every request.
const jwksRefreshCooldown = 10 * time.Second

// errKeyNotFound means the token's kid is not in the cached JWKS.
var errKeyNotFound = errors.New("not found in JWKS")

// jwksCache holds the cached JWKS and related metadata
type jwksCache struct {
	mu              sync.RWMutex // guards keys
	keys            map[string]*cachedJWK
	jwksURL         string
	refreshInterval time.Duration
	httpClient      *http.Client
	logger          *slog.Logger

	// refreshMu lets only one fetch run at a time. It is separate from mu
	// so requests can still read keys while a slow fetch is in progress.
	refreshMu       sync.Mutex
	lastAttempt     time.Time // when we last tried to fetch, even if it failed
	refreshCooldown time.Duration
}

// getKey retrieves a public key from the cache by key ID and validates the algorithm
func (c *jwksCache) getKey(kid string, tokenAlg string) (*rsa.PublicKey, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	cached, exists := c.keys[kid]
	if !exists {
		return nil, fmt.Errorf("key with kid '%s' %w", kid, errKeyNotFound)
	}

	// Validate algorithm if the JWK contains an alg parameter
	if cached.JWK.Alg != "" && cached.JWK.Alg != tokenAlg {
		return nil, fmt.Errorf("algorithm mismatch: JWK specifies '%s' but token uses '%s'", cached.JWK.Alg, tokenAlg)
	}

	return cached.PublicKey, nil
}

// lookupKey returns the public key for kid. If the kid is unknown, the provider
// may have just rotated in a new signing key, so it fetches the JWKS again and retries once.
func (c *jwksCache) lookupKey(kid string, tokenAlg string) (*rsa.PublicKey, error) {
	key, err := c.getKey(kid, tokenAlg)
	if !errors.Is(err, errKeyNotFound) {
		return key, err
	}

	if err := c.refresh(); err != nil {
		c.logger.Warn("Failed to refresh JWKS cache", "error", err)
	}
	return c.getKey(kid, tokenAlg)
}

// refresh fetches the JWKS from the URL and updates the cache.
// It does nothing if a fetch was tried within the cooldown, whether that fetch worked or not.
func (c *jwksCache) refresh() error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	if time.Since(c.lastAttempt) < c.refreshCooldown {
		return nil
	}
	c.lastAttempt = time.Now()

	c.logger.Debug("Refreshing JWKS", "url", c.jwksURL)

	resp, err := c.httpClient.Get(c.jwksURL)
	if err != nil {
		return fmt.Errorf("failed to fetch JWKS: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("JWKS endpoint returned status %d", resp.StatusCode)
	}

	var jwks JWKS
	if err := json.NewDecoder(resp.Body).Decode(&jwks); err != nil {
		return fmt.Errorf("failed to decode JWKS: %w", err)
	}

	// Parse and store keys
	newKeys := make(map[string]*cachedJWK)
	for _, jwk := range jwks.Keys {
		if jwk.Kty != "RSA" {
			c.logger.Debug("Skipping non-RSA key", "kid", jwk.Kid, "kty", jwk.Kty)
			continue
		}

		key, err := parseRSAPublicKeyFromJWK(&jwk)
		if err != nil {
			c.logger.Warn("Failed to parse JWK", "kid", jwk.Kid, "error", err)
			continue
		}

		newKeys[jwk.Kid] = &cachedJWK{
			JWK:       jwk,
			PublicKey: key,
		}
	}

	if len(newKeys) == 0 {
		return errors.New("no valid RSA keys found in JWKS")
	}

	c.mu.Lock()
	c.keys = newKeys
	c.mu.Unlock()
	c.logger.Info("JWKS refreshed successfully", "key_count", len(newKeys))

	return nil
}

// startBackgroundRefresh starts a background goroutine to periodically refresh JWKS
func (c *jwksCache) startBackgroundRefresh() {
	go func() {
		ticker := time.NewTicker(c.refreshInterval)
		defer ticker.Stop()
		for range ticker.C {
			if err := c.refresh(); err != nil {
				c.logger.Error("Failed to refresh JWKS", "error", err)
			}
		}
	}()
}

// parseRSAPublicKeyFromJWK parses an RSA public key from a JWK
func parseRSAPublicKeyFromJWK(jwk *JWK) (*rsa.PublicKey, error) {
	// Decode the modulus (n)
	nBytes, err := jwt.NewParser().DecodeSegment(jwk.N)
	if err != nil {
		return nil, fmt.Errorf("failed to decode modulus: %w", err)
	}

	// Decode the exponent (e)
	eBytes, err := jwt.NewParser().DecodeSegment(jwk.E)
	if err != nil {
		return nil, fmt.Errorf("failed to decode exponent: %w", err)
	}

	// Convert bytes to big integers
	var n big.Int
	n.SetBytes(nBytes)

	// Convert exponent bytes to int
	var e int
	for _, b := range eBytes {
		e = e*256 + int(b)
	}

	// Create RSA public key
	return &rsa.PublicKey{
		N: &n,
		E: e,
	}, nil
}
