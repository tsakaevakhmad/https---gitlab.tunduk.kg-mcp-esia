// Package auth решает, кто обращается к серверу и что ему можно. Порядок проверок:
//
//  1. Ключ платформы. Authorization: Bearer <PLATFORM_KEY> — платформа без человека: только список
//     инструментов. Иначе заголовок X-Platform-Key должен совпасть с PLATFORM_KEY — так сервер знает,
//     что запрос пришёл через платформу (с её проверками и журналом), а не напрямую с украденным JWT.
//     Нет или неверный — 401.
//  2. JWT Kyzmat AI в Authorization: подпись по открытым ключам Kyzmat AI (JWKS), RS256, iss, exp.
//     Не принят — 401. Ключи недоступны — 500 (это не «токен не принят»).
//  3. Роль (claim role) — в ALLOWED_ROLES? Нет — человек «не допущен».
//  4. USER_MODE=linked: человек должен быть в вашей системе (поиск по ПИН из sub). Нет — «не допущен».
//     Система недоступна — 500.
//
// «Не допущен» — не 401: запрос проходит, но списки инструментов, ресурсов и промптов пустые,
// а любой вызов — HTTP 403 (mcpserver). 401/403 на списке платформа поняла бы как «войдите заново».
package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"go.uber.org/fx"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/config"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/kyzmat"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/system"
)

// Module даёт *Guard.
var Module = fx.Module("auth",
	fx.Provide(
		func(v *kyzmat.Verifier) TokenVerifier { return v },
		func(c *system.Client) UserFinder { return c },
		NewGuard,
	),
)

// PlatformKeyHeader — заголовок, в котором платформа присылает служебный ключ вместе с JWT человека.
const PlatformKeyHeader = "X-Platform-Key"

// TokenVerifier проверяет JWT Kyzmat AI. Его реализует *kyzmat.Verifier.
type TokenVerifier interface {
	Verify(ctx context.Context, token string) (*kyzmat.Claims, error)
}

// UserFinder ищет человека в вашей системе по ПИН. Его реализует *system.Client.
type UserFinder interface {
	UserByPIN(ctx context.Context, pin string) (*system.User, error)
}

// Guard пропускает к MCP только принятые запросы.
type Guard struct {
	wrap func(http.Handler) http.Handler
}

// NewGuard собирает проверку. Разбор Authorization и ответ 401 делает go-sdk (auth.RequireBearerToken),
// здесь — только решение «кто это и что ему можно» (verify).
func NewGuard(cfg *config.Config, tokens TokenVerifier, users UserFinder, log *slog.Logger) *Guard {
	v := &verifier{cfg: cfg, tokens: tokens, users: users, log: log}
	return &Guard{wrap: sdkauth.RequireBearerToken(v.verify, &sdkauth.RequireBearerTokenOptions{
		// Срок жизни JWT проверяет verify (exp обязателен, с запасом на часы).
		AllowMissingExpiration: true,
	})}
}

// Wrap оборачивает обработчик проверкой.
func (g *Guard) Wrap(next http.Handler) http.Handler { return g.wrap(next) }

type verifier struct {
	cfg    *config.Config
	tokens TokenVerifier
	users  UserFinder
	log    *slog.Logger
}

// verify вызывается на каждый HTTP-запрос к MCP. Ошибка с sdkauth.ErrInvalidToken — ответ 401,
// любая другая — 500.
func (v *verifier) verify(ctx context.Context, token string, r *http.Request) (*sdkauth.TokenInfo, error) {
	// 1. Ключ платформы.
	if v.isPlatformKey(token) {
		return tokenInfo(Caller{Discovery: true}), nil
	}
	if !v.isPlatformKey(r.Header.Get(PlatformKeyHeader)) {
		return nil, fmt.Errorf("%w: нет ключа платформы (X-Platform-Key)", sdkauth.ErrInvalidToken)
	}

	// 2. JWT Kyzmat AI.
	claims, err := v.tokens.Verify(ctx, token)
	switch {
	case errors.Is(err, kyzmat.ErrInvalidToken):
		return nil, fmt.Errorf("%w: JWT Kyzmat AI не принят", sdkauth.ErrInvalidToken)
	case err != nil:
		v.log.ErrorContext(ctx, "проверка JWT", slog.Any("error", err))
		return nil, errors.New("не удалось проверить JWT: ключи Kyzmat AI недоступны")
	}
	c := Caller{PIN: claims.PIN(), Name: claims.Name, RoleID: claims.RoleID(), RoleName: claims.RoleName}

	// 3. Роль.
	if !v.cfg.RoleAllowed(c.RoleID) {
		c.Denied = "роль не допущена"
		v.log.InfoContext(ctx, "роль не допущена", slog.String("role", c.RoleID))
		return tokenInfo(c), nil
	}

	// 4. Человек в системе — только для закрытой системы. Если поиск дорогой, добавьте короткий кэш
	// (ключ — ПИН, срок — минута): платформа делает несколько HTTP-запросов на один вопрос.
	if v.cfg.UserMode == config.UserLinked {
		user, err := v.users.UserByPIN(ctx, c.PIN)
		switch {
		case errors.Is(err, system.ErrNotFound):
			c.Denied = "нет в системе"
			v.log.InfoContext(ctx, "человека нет в системе", slog.String("role", c.RoleID))
			return tokenInfo(c), nil
		case err != nil:
			v.log.ErrorContext(ctx, "поиск человека по ПИН", slog.Any("error", err))
			return nil, errors.New("не удалось проверить человека: система недоступна")
		}
		c.User = user
	}
	return tokenInfo(c), nil
}

// isPlatformKey сравнивает за постоянное время, чтобы ключ нельзя было подобрать по задержке ответа.
func (v *verifier) isPlatformKey(key string) bool {
	return key != "" && subtle.ConstantTimeCompare([]byte(key), []byte(v.cfg.PlatformKey)) == 1
}
