// Package system — клиент API статистики пользователей ЕСИ (/Grafana/api/v1).
//
// API отдаёт только обезличенные счётчики, поэтому данные одинаковы для всех допущенных ролей
// (USER_MODE=open). JWT Kyzmat AI ЕСИ не знает: сервер ходит в неё своим OAuth-клиентом
// (client_credentials, ESIA_CLIENT_ID / ESIA_CLIENT_SECRET), токен кэшируется до истечения.
package system

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"go.uber.org/fx"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/config"
)

// Module даёт *Client.
var Module = fx.Module("system", fx.Provide(New))

// ErrNotFound — такой записи (пользователя) в системе нет.
var ErrNotFound = errors.New("не найдено в системе")

// ErrBadRequest — ЕСИ отклонила параметры (400), например неверный interval.
var ErrBadRequest = errors.New("ЕСИ отклонила параметры запроса")

// maxBody ограничивает ответ ЕСИ: огромный ответ всё равно не поместится в контекст модели.
const maxBody = 4 << 20

// Client ходит в API статистики ЕСИ.
type Client struct {
	baseURL string
	tokens  *tokenSource
	http    *http.Client
}

// New создаёт клиент по настройкам.
func New(cfg *config.Config) *Client {
	hc := &http.Client{Timeout: cfg.SystemTimeout}
	return &Client{
		baseURL: cfg.ESIAURL + strings.TrimRight(cfg.ESIAAPIPath, "/"),
		tokens:  newTokenSource(hc, cfg.ESIATokenURL, cfg.ESIAClientID, cfg.ESIAClientSecret, cfg.ESIAScope),
		http:    hc,
	}
}

// User — человек в системе. У API статистики ЕСИ поиска по ПИН нет: тип нужен только проверке входа
// (internal/auth) для USER_MODE=linked, который для ЕСИ запрещён настройками.
type User struct {
	ID      string `json:"id"`
	OrgID   string `json:"org_id"`
	OrgName string `json:"org_name,omitempty"`
	Active  bool   `json:"active"`
}

// UserByPIN — поиска человека в API статистики ЕСИ нет. Вызывается только при USER_MODE=linked,
// который config.Validate не пропускает.
func (c *Client) UserByPIN(context.Context, string) (*User, error) {
	return nil, ErrNotFound
}

// get отправляет GET и разбирает JSON-ответ в out. На 401 токен сбрасывается и запрос повторяется
// один раз: ЕСИ могла отозвать токен раньше expires_in (перезапуск, смена ключей).
func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	err := c.getOnce(ctx, path, query, out)
	if errors.Is(err, errUnauthorized) {
		c.tokens.reset()
		err = c.getOnce(ctx, path, query, out)
	}
	return err
}

var errUnauthorized = errors.New("ЕСИ не приняла токен (401)")

func (c *Client) getOnce(ctx context.Context, path string, query url.Values, out any) error {
	token, err := c.tokens.token(ctx)
	if err != nil {
		return err
	}
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("ЕСИ недоступна: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return errUnauthorized
	case http.StatusBadRequest:
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&e)
		if e.Error != "" {
			return fmt.Errorf("%w: %s", ErrBadRequest, e.Error)
		}
		return ErrBadRequest
	case http.StatusNotFound:
		return ErrNotFound
	default:
		// 403 — у клиента нет scope statistics_api/IdentityServerApi или scope отключён в админке ЕСИ.
		// Тело ошибки не возвращаем: в нём могут быть внутренние подробности системы.
		return fmt.Errorf("ЕСИ ответила %d на GET %s", resp.StatusCode, path)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		return fmt.Errorf("разбор ответа GET %s: %w", path, err)
	}
	return nil
}
