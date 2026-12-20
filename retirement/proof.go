// Package retirement signs a single, permanent, tenant-scoped operation.
// The issuing service is responsible for its own authorization and deadlines.
// Never distribute the authority's private key to Core or its index.
package retirement

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"time"

	"github.com/aig-dev/ChoraMem/processing"
	"github.com/golang-jwt/jwt/v5"
)

const (
	issuer   = "memory-retirement-authority"
	audience = "memory-retirement.v1"
	validity = 2 * time.Minute
)

var errProof = errors.New("invalid tenant retirement proof")

type Identity struct {
	TenantRef     string `json:"tenant_ref"`
	RetirementRef string `json:"retirement_ref"`
}

type Receipt struct {
	Identity
	IndexRetired bool `json:"index_retired"`
}

func ParsePublicKey(encoded string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(raw) != ed25519.PublicKeySize || base64.StdEncoding.EncodeToString(raw) != encoded {
		return nil, errProof
	}
	return ed25519.PublicKey(raw), nil
}

func Sign(key ed25519.PrivateKey, tenant, operation string, now time.Time) (string, error) {
	if len(key) != ed25519.PrivateKeySize || !processing.ValidControllerRef(tenant) || !processing.ValidControllerRef(operation) || now.IsZero() {
		return "", errProof
	}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.RegisteredClaims{
		Issuer: issuer, Audience: jwt.ClaimStrings{audience}, Subject: tenant, ID: operation,
		IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(validity)),
	})
	return token.SignedString(key)
}

func Verify(pub ed25519.PublicKey, proof string) (Identity, error) {
	if len(pub) != ed25519.PublicKeySize || proof == "" || len(proof) > 4096 {
		return Identity{}, errProof
	}
	var c jwt.RegisteredClaims
	token, err := jwt.ParseWithClaims(proof, &c, func(*jwt.Token) (any, error) { return pub, nil },
		jwt.WithValidMethods([]string{"EdDSA"}), jwt.WithIssuer(issuer), jwt.WithAudience(audience), jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithStrictDecoding())
	if err != nil || !token.Valid || len(c.Audience) != 1 || c.IssuedAt == nil || c.ExpiresAt == nil ||
		!c.ExpiresAt.After(c.IssuedAt.Time) || c.ExpiresAt.Sub(c.IssuedAt.Time) > validity ||
		!processing.ValidControllerRef(c.Subject) || !processing.ValidControllerRef(c.ID) {
		return Identity{}, errProof
	}
	return Identity{TenantRef: c.Subject, RetirementRef: c.ID}, nil
}
