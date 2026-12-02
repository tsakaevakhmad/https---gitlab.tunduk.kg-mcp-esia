// Package kyzmat — всё, что сервер берёт у Kyzmat AI: проверка JWT человека по открытым ключам
// (JWKS) и список ролей (API интеграции).
//
// JWT Kyzmat AI подписан RS256 закрытым ключом, который есть только у Kyzmat AI. Открытые ключи —
// {KYZMAT_URL}/.well-known/jwks.json, ключ выбирается по kid из заголовка токена. Содержимое:
//
//	iss        "kyzmat-ai"
//	sub        ПИН человека (14 цифр)
//	name       ФИО
//	role       id роли числом — та роль, которую человек выбрал при входе
//	role_name  название роли
//	iat, exp   выпущен, истекает (живёт минуты: каждый вопрос — свежий токен)
package kyzmat

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"go.uber.org/fx"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/config"
)

// Module даёт *Verifier и *Roles и при запуске сверяет ALLOWED_ROLES со списком ролей.
var Module = fx.Module("kyzmat", fx.Provide(NewVerifier, NewRoles), fx.Invoke(checkRoles))

// ErrInvalidToken — токен не наш, испорчен или истёк: ответ 401.
var ErrInvalidToken = errors.New("токен Kyzmat AI не принят")

// leeway — запас на расхождение часов между серверами.
const leeway = 60 * time.Second

// Claims — содержимое JWT Kyzmat AI.
type Claims struct {
	Name     string `json:"name"`
	Role     uint64 `json:"role"`
	RoleName string `json:"role_name"`
	jwt.RegisteredClaims
}

// PIN — ПИН человека (sub).
func (c *Claims) PIN() string { return c.Subject }

// RoleID — id роли строкой, как в ALLOWED_ROLES и в списке ролей. 0 — роли нет.
func (c *Claims) RoleID() string {
	if c.Role == 0 {
		return ""
	}
	return strconv.FormatUint(c.Role, 10)
}

// Verifier проверяет JWT по открытым ключам Kyzmat AI. Ключи кэшируются; незнакомый kid
// (Kyzmat AI сменил ключ) — повод перечитать JWKS, но не чаще раза в refetchEvery.
type Verifier struct {
	url    string
	issuer string
	http   *http.Client
	log    *slog.Logger

	mu        sync.Mutex
	keys      map[string]*rsa.PublicKey
	fetchedAt time.Time
}

const (
	keysTTL      = 10 * time.Minute
	refetchEvery = 30 * time.Second
)

// NewVerifier — проверка по KYZMAT_JWKS_URL и KYZMAT_ISSUER.
func NewVerifier(cfg *config.Config, log *slog.Logger) *Verifier {
	return &Verifier{url: cfg.JWKSURL, issuer: cfg.Issuer, http: &http.Client{Timeout: 10 * time.Second}, log: log}
}

// Verify проверяет подпись, алгоритм (только RS256), iss, exp, nbf и наличие sub.
// ErrInvalidToken — токен не принят (401); другая ошибка — ключи недоступны (500).
func (v *Verifier) Verify(ctx context.Context, token string) (*Claims, error) {
	var keyErr error
	var claims Claims
	_, err := jwt.ParseWithClaims(token, &claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		key, err := v.key(ctx, kid)
		if err != nil {
			keyErr = err
		}
		return key, err
	},
		jwt.WithValidMethods([]string{"RS256"}), // не HS*, не none: открытый ключ — не секрет
		jwt.WithIssuer(v.issuer),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(leeway),
	)
	if keyErr != nil && !errors.Is(keyErr, errUnknownKID) {
		return nil, keyErr
	}
	if err != nil || claims.Subject == "" {
		return nil, ErrInvalidToken
	}
	return &claims, nil
}

var errUnknownKID = errors.New("неизвестный kid")

func (v *Verifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	stale := time.Since(v.fetchedAt) > keysTTL
	if key := v.keys[kid]; key != nil && !stale {
		return key, nil
	}
	if v.keys != nil && !stale && time.Since(v.fetchedAt) < refetchEvery {
		return nil, errUnknownKID // только что перечитали — такого ключа нет
	}
	keys, err := v.fetch(ctx)
	if err != nil {
		if key := v.keys[kid]; key != nil {
			v.log.WarnContext(ctx, "JWKS не обновился, работаем на прежних ключах", slog.Any("error", err))
			return key, nil
		}
		return nil, err
	}
	v.keys, v.fetchedAt = keys, time.Now()
	if key := keys[kid]; key != nil {
		return key, nil
	}
	return nil, errUnknownKID
}

func (v *Verifier) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := v.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("JWKS Kyzmat AI недоступен: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("JWKS Kyzmat AI ответил %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kty, Kid, Alg, N, E string
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set); err != nil {
		return nil, fmt.Errorf("JWKS Kyzmat AI: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" || (k.Alg != "" && k.Alg != "RS256") {
			continue
		}
		n, errN := base64.RawURLEncoding.DecodeString(k.N)
		e, errE := base64.RawURLEncoding.DecodeString(k.E)
		if errN != nil || errE != nil || len(e) > 4 {
			continue
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		if pub.N.BitLen() < 2048 {
			continue
		}
		keys[k.Kid] = pub
	}
	if len(keys) == 0 {
		return nil, errors.New("JWKS Kyzmat AI: нет ключей RS256")
	}
	return keys, nil
}
