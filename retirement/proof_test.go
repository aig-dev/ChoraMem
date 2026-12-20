package retirement

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestSinglePurposeProof(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	wrong, _, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := ParsePublicKey(base64.StdEncoding.EncodeToString(pub)); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"", "not-a-key", base64.StdEncoding.EncodeToString(priv)} {
		if _, err := ParsePublicKey(k); err == nil {
			t.Fatal("accepted invalid public key")
		}
	}
	now := time.Now().UTC()
	proof, err := Sign(priv, "tenant-A", "op-1", now)
	if err != nil {
		t.Fatal(err)
	}
	id, err := Verify(pub, proof)
	if err != nil || id.TenantRef != "tenant-A" || id.RetirementRef != "op-1" {
		t.Fatalf("wrong identity %v", err)
	}
	if _, err := Verify(wrong, proof); err == nil {
		t.Fatal("wrong authority")
	}
	for _, name := range []string{"expired", "future", "no-iat", "no-exp", "too-long", "other-audience", "issuer", "no-op", "no-tenant", "bad-ref", "algorithm"} {
		t.Run(name, func(t *testing.T) {
			claims := jwt.MapClaims{"iss": issuer, "aud": audience, "sub": "tenant-A", "jti": "op-1", "iat": now.Unix(), "exp": now.Add(time.Minute).Unix()}
			method, key := jwt.SigningMethod(jwt.SigningMethodEdDSA), any(priv)
			switch name {
			case "expired":
				claims["iat"] = now.Add(-time.Minute).Unix()
				claims["exp"] = now.Unix()
			case "future":
				claims["iat"] = now.Add(10 * time.Second).Unix()
			case "no-iat":
				delete(claims, "iat")
			case "no-exp":
				delete(claims, "exp")
			case "too-long":
				claims["exp"] = now.Add(time.Hour).Unix()
			case "other-audience":
				claims["aud"] = "memory"
			case "issuer":
				claims["iss"] = "user"
			case "no-op":
				delete(claims, "jti")
			case "no-tenant":
				delete(claims, "sub")
			case "bad-ref":
				claims["sub"] = "tenant A"
			case "algorithm":
				method, key = jwt.SigningMethodHS256, []byte(pub)
			}
			token, err := jwt.NewWithClaims(method, claims).SignedString(key)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Verify(pub, token); err == nil {
				t.Fatal("invalid proof accepted")
			}
		})
	}
}
