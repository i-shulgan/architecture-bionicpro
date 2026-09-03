package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const testIssuer = "https://iam.example/realms/reports-realm"
const testSubject = "00000000-0000-4000-8000-000000000004"

var keyOnce sync.Once
var signingKey, otherKey *rsa.PrivateKey

func testKeys(t *testing.T) {
	t.Helper()
	keyOnce.Do(func() {
		var err error
		signingKey, err = rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		otherKey, err = rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
	})
}

func jwk(key *rsa.PrivateKey, kid string) map[string]string {
	return map[string]string{"kid": kid, "kty": "RSA", "use": "sig", "alg": "RS256",
		"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}
}

func claims() jwt.MapClaims {
	return jwt.MapClaims{"iss": testIssuer, "aud": "reports-api", "sub": testSubject,
		"azp": "reports-frontend", "typ": "Bearer", "iat": time.Now().Unix(),
		"exp":          time.Now().Add(3 * time.Minute).Unix(),
		"realm_access": map[string]any{"roles": []string{"prothetic_user"}}}
}

func sign(t *testing.T, claims jwt.MapClaims, key *rsa.PrivateKey, kid string) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = kid
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func testAuth(t *testing.T) *authenticator {
	t.Helper()
	testKeys(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{jwk(signingKey, "local")}})
	}))
	t.Cleanup(server.Close)
	return &authenticator{issuer: testIssuer, keys: newJWKS(server.URL, httpClient(time.Second))}
}

func authenticate(a *authenticator, header string) (string, *apiError) {
	req := httptest.NewRequest("GET", "/reports", nil)
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	return a.authenticate(req)
}

func TestAuthentication(t *testing.T) {
	a := testAuth(t)
	for _, header := range []string{"", "Basic abc", "Bearer"} {
		_, err := authenticate(a, header)
		if err == nil || err.status != 401 || err.code != "authentication_required" {
			t.Fatalf("missing auth: %v", err)
		}
	}
	user, err := authenticate(a, "bEaReR "+sign(t, claims(), signingKey, "local"))
	if err != nil || user != testSubject {
		t.Fatalf("valid token: %s %v", user, err)
	}
	changed := map[string]any{"iss": "https://external.example", "aud": "other", "azp": "other", "exp": 1,
		"iat": time.Now().Add(time.Hour).Unix(), "nbf": time.Now().Add(time.Hour).Unix(), "sub": "", "typ": "ID"}
	for field, value := range changed {
		t.Run("invalid_"+field, func(t *testing.T) {
			c := claims()
			c[field] = value
			_, err := authenticate(a, "Bearer "+sign(t, c, signingKey, "local"))
			if err == nil || err.code != "invalid_token" {
				t.Fatalf("invalid claim accepted: %v", err)
			}
		})
	}
	for _, field := range []string{"exp", "iat", "iss", "aud", "sub", "azp", "typ"} {
		t.Run("missing_"+field, func(t *testing.T) {
			c := claims()
			delete(c, field)
			_, err := authenticate(a, "Bearer "+sign(t, c, signingKey, "local"))
			if err == nil || err.status != 401 {
				t.Fatalf("missing claim accepted: %v", err)
			}
		})
	}
	for _, value := range []any{nil, 42, []string{"wrong"}} {
		c := claims()
		c["sub"] = value
		_, err := authenticate(a, "Bearer "+sign(t, c, signingKey, "local"))
		if err == nil || err.status != 401 {
			t.Fatalf("invalid subject accepted: %v", err)
		}
	}
	c := claims()
	c["aud"] = []string{"account", "reports-api"}
	if _, err := authenticate(a, "Bearer "+sign(t, c, signingKey, "local")); err != nil {
		t.Fatal(err)
	}
}

func TestSignaturesAndRoles(t *testing.T) {
	a := testAuth(t)
	hmac := jwt.NewWithClaims(jwt.SigningMethodHS256, claims())
	hmac.Header["kid"] = "local"
	hs, _ := hmac.SignedString([]byte("untrusted"))
	for _, token := range []string{"broken", sign(t, claims(), otherKey, "local"), sign(t, claims(), signingKey, "unknown"), sign(t, claims(), signingKey, ""), hs} {
		_, err := authenticate(a, "Bearer "+token)
		if err == nil || err.code != "invalid_token" {
			t.Fatalf("untrusted token accepted: %v", err)
		}
	}
	for _, access := range []any{nil, "wrong", []string{"prothetic_user"}, map[string]any{"roles": "prothetic_user"},
		map[string]any{"roles": []string{}}, map[string]any{"roles": []string{"administrator"}}} {
		c := claims()
		c["realm_access"] = access
		_, err := authenticate(a, "Bearer "+sign(t, c, signingKey, "local"))
		if err == nil || err.status != 403 {
			t.Fatalf("role check: %v", err)
		}
	}
	req := httptest.NewRequest("GET", "/reports", nil)
	req.Header.Add("Authorization", "Bearer "+sign(t, claims(), signingKey, "local"))
	req.Header.Add("Authorization", "Bearer invalid")
	if _, err := a.authenticate(req); err == nil || err.status != 401 {
		t.Fatal("multiple credentials accepted")
	}
}

func TestJWKSCacheRotationAndOutage(t *testing.T) {
	testKeys(t)
	var requests atomic.Int32
	var rotated, unavailable atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if unavailable.Load() {
			w.WriteHeader(503)
			return
		}
		key, kid := signingKey, "local"
		if rotated.Load() {
			key, kid = otherKey, "rotated"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{jwk(key, kid)}})
	}))
	defer server.Close()
	cache := newJWKS(server.URL, httpClient(time.Second))
	now := time.Now()
	cache.now = func() time.Time { return now }
	a := &authenticator{issuer: testIssuer, keys: cache}
	local := sign(t, claims(), signingKey, "local")
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := authenticate(a, "Bearer "+local); err != nil {
				t.Errorf("concurrent auth: %v", err)
			}
		})
	}
	wg.Wait()
	if requests.Load() != 1 {
		t.Fatalf("cache requests: %d", requests.Load())
	}
	rotated.Store(true)
	if _, err := authenticate(a, "Bearer "+sign(t, claims(), otherKey, "rotated")); err != nil {
		t.Fatalf("rotation failed: %v", err)
	}
	if requests.Load() != 2 {
		t.Fatal("rotation did not refresh")
	}
	unavailable.Store(true)
	rotatedToken := sign(t, claims(), otherKey, "rotated")
	if _, err := authenticate(a, "Bearer "+rotatedToken); err != nil {
		t.Fatal("fresh cached key should work")
	}
	now = now.Add(6 * time.Minute)
	if _, err := authenticate(a, "Bearer "+rotatedToken); err == nil || err.code != "identity_service_unavailable" {
		t.Fatalf("expired key reused: %v", err)
	}
	unavailable.Store(false)
	if _, err := authenticate(a, "Bearer "+rotatedToken); err != nil {
		t.Fatalf("recovery failed: %v", err)
	}
}

func TestJWKSRejectsMalformedResponsesAndRedirects(t *testing.T) {
	testKeys(t)
	for _, body := range []string{`not-json`, `{"keys":[]}`, `{"keys":[{"kid":"local","kty":"RSA","n":"bad","e":"AQAB"}]}`, strings.Repeat("x", (1<<20)+1)} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
		cache := newJWKS(server.URL, httpClient(time.Second))
		if _, err := cache.key(context.Background(), "local"); err != errIdentityUnavailable {
			t.Fatalf("bad JWKS accepted: %v", err)
		}
		server.Close()
	}
	var leaked atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Store(true) }))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) }))
	defer redirect.Close()
	if _, err := newJWKS(redirect.URL, httpClient(time.Second)).key(context.Background(), "local"); err != errIdentityUnavailable || leaked.Load() {
		t.Fatal("followed JWKS redirect")
	}
}
