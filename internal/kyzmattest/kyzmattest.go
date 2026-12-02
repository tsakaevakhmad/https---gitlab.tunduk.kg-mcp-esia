// Package kyzmattest — поддельный Kyzmat AI для тестов: свой ключ RS256, JWKS и выпуск JWT
// с тем же содержимым, что у настоящего (iss, sub = ПИН, name, role, role_name, exp).
package kyzmattest

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Issuer — iss настоящего Kyzmat AI.
const Issuer = "kyzmat-ai"

// Kyzmat — поддельный Kyzmat AI.
type Kyzmat struct {
	URL  string      // база: JWKS — URL + /.well-known/jwks.json
	Down atomic.Bool // true — JWKS отвечает 503

	mu  sync.Mutex
	key *rsa.PrivateKey
	kid string
}

// New поднимает поддельный Kyzmat AI на время теста.
func New(t *testing.T) *Kyzmat {
	t.Helper()
	k := &Kyzmat{key: newKey(t), kid: "test-1"}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/jwks.json", func(w http.ResponseWriter, _ *http.Request) {
		if k.Down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		k.mu.Lock()
		pub, kid := k.key.PublicKey, k.kid
		k.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": kid,
			"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
		}}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	k.URL = srv.URL
	return k
}

// JWKSURL — адрес открытых ключей.
func (k *Kyzmat) JWKSURL() string { return k.URL + "/.well-known/jwks.json" }

// Rotate — Kyzmat AI сменил ключ подписи (новый kid).
func (k *Kyzmat) Rotate(t *testing.T) {
	t.Helper()
	key := newKey(t)
	k.mu.Lock()
	k.key, k.kid = key, k.kid+"x"
	k.mu.Unlock()
}

// Token — JWT человека с ПИН pin и ролью role (0 — без роли), живёт 15 минут.
func (k *Kyzmat) Token(t *testing.T, pin string, role uint64) string {
	t.Helper()
	now := time.Now()
	return k.Sign(t, jwt.MapClaims{"iss": Issuer, "sub": pin, "name": "Асанов Асан", "role": role,
		"role_name": "Тестовая роль", "iat": now.Unix(), "exp": now.Add(15 * time.Minute).Unix()})
}

// Sign подписывает произвольное содержимое ключом Kyzmat AI (для тестов испорченных токенов).
func (k *Kyzmat) Sign(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	k.mu.Lock()
	key, kid := k.key, k.kid
	k.mu.Unlock()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = kid
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}
