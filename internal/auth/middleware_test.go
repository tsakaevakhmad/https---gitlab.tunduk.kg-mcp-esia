package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/config"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/kyzmat"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/system"
)

var platformKey = strings.Repeat("p", 32)

// fakeTokens: «jwt-<роль>» — токен человека с ПИН 21234567890123 и этой ролью; «down» — ключи недоступны.
type fakeTokens struct{}

func (fakeTokens) Verify(_ context.Context, token string) (*kyzmat.Claims, error) {
	role, ok := strings.CutPrefix(token, "jwt-")
	switch {
	case token == "down":
		return nil, errors.New("JWKS недоступен")
	case !ok:
		return nil, kyzmat.ErrInvalidToken
	}
	c := &kyzmat.Claims{Name: "Асанов Асан", RoleName: "Роль " + role}
	c.Subject = "21234567890123"
	for _, ch := range role {
		c.Role = c.Role*10 + uint64(ch-'0')
	}
	return c, nil
}

// fakeUsers: в системе есть один человек; down — система недоступна.
type fakeUsers struct{ known, down bool }

func (f fakeUsers) UserByPIN(_ context.Context, pin string) (*system.User, error) {
	switch {
	case f.down:
		return nil, errors.New("connection refused")
	case f.known && pin == "21234567890123":
		return &system.User{ID: "42", OrgID: "7", OrgName: "Минфин", Active: true}, nil
	default:
		return nil, system.ErrNotFound
	}
}

func TestGuard(t *testing.T) {
	user := &system.User{ID: "42", OrgID: "7", OrgName: "Минфин", Active: true}
	tests := []struct {
		name       string
		mode       config.UserMode
		users      fakeUsers
		bearer     string
		platform   string // X-Platform-Key
		wantStatus int
		want       Caller
	}{
		{name: "платформа без человека — только список", bearer: platformKey, wantStatus: 200, want: Caller{Discovery: true}},
		{name: "JWT без ключа платформы — в обход платформы", bearer: "jwt-5", wantStatus: 401},
		{name: "неверный ключ платформы", bearer: "jwt-5", platform: "x" + platformKey[1:], wantStatus: 401},
		{name: "без Authorization", platform: platformKey, wantStatus: 401},
		{name: "JWT не принят", bearer: "garbage", platform: platformKey, wantStatus: 401},
		{name: "ключи Kyzmat AI недоступны — не 401", bearer: "down", platform: platformKey, wantStatus: 500},
		{name: "открытая система: роль допущена", mode: config.UserOpen, bearer: "jwt-5", platform: platformKey, wantStatus: 200,
			want: Caller{PIN: "21234567890123", Name: "Асанов Асан", RoleID: "5", RoleName: "Роль 5"}},
		{name: "роль не допущена — не 401, а закрыто", mode: config.UserOpen, bearer: "jwt-3", platform: platformKey, wantStatus: 200,
			want: Caller{PIN: "21234567890123", Name: "Асанов Асан", RoleID: "3", RoleName: "Роль 3", Denied: "роль не допущена"}},
		{name: "без роли — закрыто", mode: config.UserOpen, bearer: "jwt-", platform: platformKey, wantStatus: 200,
			want: Caller{PIN: "21234567890123", Name: "Асанов Асан", RoleName: "Роль ", Denied: "роль не допущена"}},
		{name: "закрытая система: человек найден", mode: config.UserLinked, users: fakeUsers{known: true}, bearer: "jwt-5",
			platform: platformKey, wantStatus: 200,
			want: Caller{PIN: "21234567890123", Name: "Асанов Асан", RoleID: "5", RoleName: "Роль 5", User: user}},
		{name: "закрытая система: человека нет", mode: config.UserLinked, bearer: "jwt-5", platform: platformKey, wantStatus: 200,
			want: Caller{PIN: "21234567890123", Name: "Асанов Асан", RoleID: "5", RoleName: "Роль 5", Denied: "нет в системе"}},
		{name: "закрытая система недоступна — 500", mode: config.UserLinked, users: fakeUsers{down: true}, bearer: "jwt-5",
			platform: platformKey, wantStatus: 500},
		{name: "закрытая система: роль не та — в систему не ходим", mode: config.UserLinked, users: fakeUsers{down: true},
			bearer: "jwt-3", platform: platformKey, wantStatus: 200,
			want: Caller{PIN: "21234567890123", Name: "Асанов Асан", RoleID: "3", RoleName: "Роль 3", Denied: "роль не допущена"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mode := tt.mode
			if mode == "" {
				mode = config.UserOpen
			}
			cfg := &config.Config{PlatformKey: platformKey, AllowedRoles: []string{"5", "6"}, UserMode: mode}
			guard := NewGuard(cfg, fakeTokens{}, tt.users, slog.New(slog.NewTextHandler(io.Discard, nil)))
			var got Caller
			h := guard.Wrap(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				got = FromTokenInfo(sdkauth.TokenInfoFromContext(r.Context()))
			}))
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			if tt.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+tt.bearer)
			}
			if tt.platform != "" {
				req.Header.Set(PlatformKeyHeader, tt.platform)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.wantStatus {
				t.Fatalf("статус %d, ожидали %d (%s)", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantStatus != 200 {
				return
			}
			gotUser, wantUser := got.User, tt.want.User
			got.User, tt.want.User = nil, nil
			if got != tt.want || (gotUser == nil) != (wantUser == nil) || (gotUser != nil && *gotUser != *wantUser) {
				t.Fatalf("caller %+v (%+v), ожидали %+v (%+v)", got, gotUser, tt.want, wantUser)
			}
		})
	}
}
