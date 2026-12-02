package kyzmat

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/config"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/kyzmattest"
)

func newVerifier(k *kyzmattest.Kyzmat) *Verifier {
	return NewVerifier(&config.Config{JWKSURL: k.JWKSURL(), Issuer: kyzmattest.Issuer},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestVerify(t *testing.T) {
	k := kyzmattest.New(t)
	other := kyzmattest.New(t) // чужой ключ с тем же kid
	v := newVerifier(k)
	ctx := context.Background()
	now := time.Now()

	c, err := v.Verify(ctx, k.Token(t, "21234567890123", 5))
	if err != nil || c.PIN() != "21234567890123" || c.RoleID() != "5" || c.Name != "Асанов Асан" {
		t.Fatalf("свой токен: %+v, %v", c, err)
	}

	hs := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"iss": kyzmattest.Issuer, "sub": "1", "exp": now.Add(time.Hour).Unix()})
	hsToken, _ := hs.SignedString([]byte("secret"))
	bad := map[string]string{
		"чужой ключ":   other.Token(t, "1", 5),
		"истёк":        k.Sign(t, jwt.MapClaims{"iss": kyzmattest.Issuer, "sub": "1", "exp": now.Add(-2 * time.Minute).Unix()}),
		"без exp":      k.Sign(t, jwt.MapClaims{"iss": kyzmattest.Issuer, "sub": "1"}),
		"чужой iss":    k.Sign(t, jwt.MapClaims{"iss": "other", "sub": "1", "exp": now.Add(time.Hour).Unix()}),
		"без sub":      k.Sign(t, jwt.MapClaims{"iss": kyzmattest.Issuer, "exp": now.Add(time.Hour).Unix()}),
		"ещё не начал": k.Sign(t, jwt.MapClaims{"iss": kyzmattest.Issuer, "sub": "1", "nbf": now.Add(time.Hour).Unix(), "exp": now.Add(2 * time.Hour).Unix()}),
		"HS256":        hsToken,
		"не JWT":       "abc",
	}
	for name, token := range bad {
		if _, err := v.Verify(ctx, token); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%s: %v, ждали ErrInvalidToken", name, err)
		}
	}

	// Часы расходятся на полминуты — токен ещё принимаем.
	if _, err := v.Verify(ctx, k.Sign(t, jwt.MapClaims{"iss": kyzmattest.Issuer, "sub": "1", "exp": now.Add(-30 * time.Second).Unix()})); err != nil {
		t.Fatalf("запас на часы: %v", err)
	}
}

func TestVerifyKeyRotationAndOutage(t *testing.T) {
	k := kyzmattest.New(t)
	v := newVerifier(k)
	ctx := context.Background()
	if _, err := v.Verify(ctx, k.Token(t, "1", 1)); err != nil {
		t.Fatal(err)
	}
	// Новый kid — перечитываем JWKS (прошлое чтение старше refetchEvery).
	v.fetchedAt = time.Now().Add(-time.Minute)
	k.Rotate(t)
	if _, err := v.Verify(ctx, k.Token(t, "1", 1)); err != nil {
		t.Fatalf("после смены ключа: %v", err)
	}

	// JWKS недоступен и ключа нет — это не «токен не принят» (500, а не 401).
	cold := newVerifier(k)
	k.Down.Store(true)
	if _, err := cold.Verify(ctx, k.Token(t, "1", 1)); err == nil || errors.Is(err, ErrInvalidToken) {
		t.Fatalf("JWKS недоступен: %v", err)
	}
	// А с уже известным ключом недоступность JWKS работе не мешает.
	v.fetchedAt = time.Now().Add(-time.Hour)
	if _, err := v.Verify(ctx, k.Token(t, "1", 1)); err != nil {
		t.Fatalf("прежний ключ при недоступном JWKS: %v", err)
	}
}
