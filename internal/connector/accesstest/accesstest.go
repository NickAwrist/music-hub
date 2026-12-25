// Package accesstest signs test Cloudflare Access JWTs and serves their JWKS.
package accesstest

import (
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"maps"
	"math/big"
	"net/http"
	"testing"
	"time"
)

const (
	Host       = "hub.example.dev"
	TeamDomain = "test-team.cloudflareaccess.com"
	Audience   = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	Email      = "someone@example.com"
)

// Key is one of the keys Access signs with.
type Key struct {
	ID      string
	private *rsa.PrivateKey
}

func NewKey(t testing.TB, id string) Key {
	t.Helper()
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return Key{id, private}
}

// Claims returns default valid JWT claims with changes applied; nil values remove keys.
func Claims(changes map[string]any) map[string]any {
	now := time.Now()
	claims := map[string]any{"iss": "https://" + TeamDomain, "aud": []string{Audience}, "email": Email, "type": "app",
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Hour).Unix(), "sub": "a-person"}
	maps.Copy(claims, changes)
	maps.DeleteFunc(claims, func(_ string, v any) bool { return v == nil })
	return claims
}

func encode(t testing.TB, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// Sign returns an RS256 JWT signed by k.
func (k Key) Sign(t testing.TB, claims map[string]any) string {
	t.Helper()
	body := encode(t, map[string]string{"alg": "RS256", "kid": k.ID, "typ": "JWT"}) + "." + encode(t, claims)
	sum := sha256.Sum256([]byte(body))
	signature, err := rsa.SignPKCS1v15(rand.Reader, k.private, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return body + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// Unsigned returns a JWT with alg=none and an empty signature.
func (k Key) Unsigned(t testing.TB, claims map[string]any) string {
	return encode(t, map[string]string{"alg": "none", "kid": k.ID}) + "." + encode(t, claims) + "."
}

// Confused returns an HS256 JWT signed with the RSA public key to test algorithm confusion checks.
func (k Key) Confused(t testing.TB, claims map[string]any) string {
	body := encode(t, map[string]string{"alg": "HS256", "kid": k.ID}) + "." + encode(t, claims)
	public, err := x509.MarshalPKIXPublicKey(&k.private.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	h := hmac.New(sha256.New, public)
	h.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// ServeKeys writes a JWKS JSON response in Cloudflare Access /cdn-cgi/access/certs format.
func ServeKeys(w http.ResponseWriter, keys ...Key) {
	var all []map[string]string
	for _, k := range keys {
		all = append(all, map[string]string{"kid": k.ID, "kty": "RSA", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(k.private.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.private.E)).Bytes())})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": all})
}
