package main

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"sync"
	"time"
)

type jwksCache struct {
	mu              sync.Mutex
	url             string
	client          *http.Client
	keys            map[string]*rsa.PublicKey
	expires         time.Time
	lastMissRefresh time.Time
	now             func() time.Time
}

func newJWKS(url string, client *http.Client) *jwksCache {
	return &jwksCache{url: url, client: client, now: time.Now}
}

func (c *jwksCache) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	fresh := now.Before(c.expires)
	if fresh {
		if key := c.keys[kid]; key != nil {
			return key, nil
		}
		// Refresh for key rotation, but coalesce requests with arbitrary unknown IDs.
		if now.Sub(c.lastMissRefresh) < 5*time.Second {
			return nil, errInvalidToken
		}
		c.lastMissRefresh = now
	}
	keys, err := c.fetch(ctx)
	if err != nil {
		return nil, err
	}
	c.keys, c.expires = keys, c.now().Add(5*time.Minute)
	if key := keys[kid]; key != nil {
		return key, nil
	}
	c.lastMissRefresh = now
	return nil, errInvalidToken
}

func (c *jwksCache) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return nil, errIdentityUnavailable
	}
	response, err := c.client.Do(req)
	if err != nil {
		return nil, errIdentityUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errIdentityUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return nil, errIdentityUnavailable
	}
	var document struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			Use string `json:"use"`
			Alg string `json:"alg"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if json.Unmarshal(data, &document) != nil {
		return nil, errIdentityUnavailable
	}
	keys := make(map[string]*rsa.PublicKey)
	for _, item := range document.Keys {
		if item.Kid == "" || item.Kty != "RSA" || (item.Use != "" && item.Use != "sig") ||
			(item.Alg != "" && item.Alg != "RS256") {
			continue
		}
		modulus, errN := base64.RawURLEncoding.DecodeString(item.N)
		exponent, errE := base64.RawURLEncoding.DecodeString(item.E)
		n := new(big.Int).SetBytes(modulus)
		e := new(big.Int).SetBytes(exponent)
		if errN != nil || errE != nil || n.BitLen() < 2048 || n.BitLen() > 8192 ||
			!e.IsInt64() || e.Int64() < 3 || e.Int64() > 2147483647 || e.Int64()%2 == 0 {
			continue
		}
		if keys[item.Kid] != nil {
			return nil, errIdentityUnavailable
		}
		keys[item.Kid] = &rsa.PublicKey{N: n, E: int(e.Int64())}
	}
	if len(keys) == 0 {
		return nil, errIdentityUnavailable
	}
	return keys, nil
}
