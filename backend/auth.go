package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/golang-jwt/jwt/v5"
)

var errIdentityUnavailable = errors.New("identity service unavailable")
var errInvalidToken = errors.New("invalid token")

type accessClaims struct {
	jwt.RegisteredClaims
	AuthorizedParty string          `json:"azp"`
	Type            string          `json:"typ"`
	RealmAccess     json.RawMessage `json:"realm_access"`
}

type authenticator struct {
	issuer string
	keys   *jwksCache
}

func (a *authenticator) authenticate(r *http.Request) (string, *apiError) {
	headers := r.Header.Values("Authorization")
	if len(headers) > 1 {
		return "", &apiError{401, "invalid_token"}
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) == 0 || !strings.EqualFold(parts[0], "Bearer") || len(parts) == 1 {
		return "", &apiError{401, "authentication_required"}
	}
	if len(parts) != 2 {
		return "", &apiError{401, "invalid_token"}
	}
	claims := &accessClaims{}
	token, err := jwt.ParseWithClaims(parts[1], claims, func(token *jwt.Token) (any, error) {
		kid, ok := token.Header["kid"].(string)
		if !ok || kid == "" {
			return nil, errInvalidToken
		}
		// Only the configured local JWKS URL is trusted; jku/x5u/iss never select a URL.
		return a.keys.key(r.Context(), kid)
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(a.issuer),
		jwt.WithAudience("reports-api"), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if errors.Is(err, errIdentityUnavailable) {
		return "", &apiError{503, "identity_service_unavailable"}
	}
	if err != nil || !token.Valid || claims.IssuedAt == nil || claims.Subject == "" ||
		claims.AuthorizedParty != "reports-frontend" || claims.Type != "Bearer" {
		return "", &apiError{401, "invalid_token"}
	}
	var access struct {
		Roles []string `json:"roles"`
	}
	if json.Unmarshal(claims.RealmAccess, &access) == nil {
		for _, role := range access.Roles {
			if role == "prothetic_user" {
				return claims.Subject, nil
			}
		}
	}
	return "", &apiError{403, "report_access_denied"}
}
