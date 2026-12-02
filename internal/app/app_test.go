package app

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/fx"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/config"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/kyzmattest"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/mcpserver"
)

// Сквозной тест: собираем приложение целиком (без запуска портов), ставим перед ним httptest
// и говорим с ним так же, как агент платформы (keremet-agents, app/mcp_client.py):
// initialize → notifications/initialized → tools/list → tools/call → DELETE,
// с JWT Kyzmat AI в Authorization и ключом платформы в X-Platform-Key.

const (
	platformKey = "platform-key-0123456789abcdef0123456789"
	pin         = "21234567890123"
)

// fakeESIA — ЕСИ: /connect/token выдаёт токен клиенту mcp/secret, статистика — только с ним.
// tokens считает выданные токены: токен должен кэшироваться, а не запрашиваться на каждый вызов.
func fakeESIA(t *testing.T, tokens *atomic.Int32) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /connect/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("grant_type") != "client_credentials" || r.PostForm.Get("client_id") != "mcp" ||
			r.PostForm.Get("client_secret") != "secret" || r.PostForm.Get("scope") != "statistics_api IdentityServerApi" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		tokens.Add(1)
		_, _ = io.WriteString(w, `{"access_token":"esia-token","expires_in":3600,"token_type":"Bearer"}`)
	})
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer esia-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /Grafana/api/v1/Users/Count", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("from") == "2026-11-01" && r.URL.Query().Get("to") == "2026-11-30" {
			_, _ = io.WriteString(w, `{"total":371014,"count":1250}`)
			return
		}
		_, _ = io.WriteString(w, `{"total":371014,"count":371014}`)
	}))
	mux.HandleFunc("GET /Grafana/api/v1/Users/ByGender", auth(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"gender":"male","count":184906},{"gender":"female","count":186108},{"gender":"unknown","count":0}]`)
	}))
	mux.HandleFunc("GET /Grafana/api/v1/Users/ByRegistrationDate", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("interval") != "day" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"interval must be one of: day, month, year"}`)
			return
		}
		_, _ = io.WriteString(w, `[{"date":"2026-11-03","count":41},{"date":"2026-11-04","count":37}]`)
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// startMCP собирает приложение (роли 5 и 6 допущены) и отдаёт адрес MCP-эндпоинта, Kyzmat AI
// и счётчик выданных ЕСИ токенов.
func startMCP(t *testing.T) (string, *kyzmattest.Kyzmat, *atomic.Int32) {
	t.Helper()
	k := kyzmattest.New(t)
	tokens := &atomic.Int32{}
	esia := fakeESIA(t, tokens)
	cfg := &config.Config{
		Path:             "/mcp",
		PlatformKey:      platformKey,
		JWKSURL:          k.JWKSURL(),
		Issuer:           kyzmattest.Issuer,
		AllowedRoles:     []string{"5", "6"},
		UserMode:         config.UserOpen,
		ESIAURL:          esia.URL,
		ESIAAPIPath:      "/Grafana/api/v1",
		ESIATokenURL:     esia.URL + "/connect/token",
		ESIAClientID:     "mcp",
		ESIAClientSecret: "secret",
		ESIAScope:        "statistics_api IdentityServerApi",
		SystemTimeout:    5 * time.Second,
		LogLevel:         "info",
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}

	var h *mcpserver.Handler
	app := fx.New(
		Module,
		fx.Replace(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))),
		fx.NopLogger,
		fx.Populate(&h),
	)
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL + "/mcp", k, tokens
}

// client повторяет заголовки платформы.
type client struct {
	t       *testing.T
	url     string
	token   string
	key     string // X-Platform-Key
	session string
	nextID  int
}

// call отправляет JSON-RPC и возвращает HTTP-статус и поле result (или error) ответа.
func (c *client) call(method string, params any, notify bool) (int, map[string]any) {
	c.t.Helper()
	body := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		body["params"] = params
	}
	if !notify {
		c.nextID++
		body["id"] = c.nextID
	}
	b, _ := json.Marshal(body)

	req, _ := http.NewRequest(http.MethodPost, c.url, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+c.token)
	if c.key != "" {
		req.Header.Set("X-Platform-Key", c.key)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if s := resp.Header.Get("Mcp-Session-Id"); s != "" {
		c.session = s
	}

	raw, _ := io.ReadAll(resp.Body)
	if notify || resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil
	}

	var msg struct {
		Result map[string]any `json:"result"`
		Error  map[string]any `json:"error"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		c.t.Fatalf("%s: ответ не JSON: %s", method, raw)
	}
	if msg.Error != nil {
		c.t.Fatalf("%s: ошибка JSON-RPC %v", method, msg.Error)
	}
	return resp.StatusCode, msg.Result
}

func (c *client) initialize() {
	c.t.Helper()
	status, res := c.call("initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test", "version": "1"},
	}, false)
	if status != http.StatusOK || res["protocolVersion"] != "2025-06-18" {
		c.t.Fatalf("initialize: статус %d, результат %v", status, res)
	}
	if status, _ := c.call("notifications/initialized", nil, true); status >= 300 {
		c.t.Fatalf("notifications/initialized: статус %d", status)
	}
}

// toolText — текст ответа инструмента и признак isError, как их читает платформа.
func toolText(res map[string]any) (string, bool) {
	var parts []string
	content, _ := res["content"].([]any)
	for _, c := range content {
		if m, _ := c.(map[string]any); m["type"] == "text" {
			parts = append(parts, m["text"].(string))
		}
	}
	isErr, _ := res["isError"].(bool)
	return strings.Join(parts, "\n"), isErr
}

// names — имена из списка (tools, resources, prompts).
func names(res map[string]any, key string) []string {
	var out []string
	items, _ := res[key].([]any)
	for _, it := range items {
		m := it.(map[string]any)
		name, _ := m["name"].(string)
		out = append(out, name)
	}
	return out
}

func TestAllowedRole(t *testing.T) {
	url, k, tokens := startMCP(t)
	c := &client{t: t, url: url, token: k.Token(t, pin, 5), key: platformKey}
	c.initialize()

	_, list := c.call("tools/list", map[string]any{}, false)
	want := "clients_count,users_by_age_group,users_by_gender,users_by_registration_date,users_count,whoami"
	if got := strings.Join(names(list, "tools"), ","); got != want {
		t.Fatalf("tools/list: %s", got)
	}
	if list["cacheScope"] != "private" {
		t.Fatalf("список зависит от роли — кэш только private: %v", list["cacheScope"])
	}
	_, res := c.call("tools/call", map[string]any{"name": "whoami", "arguments": map[string]any{}}, false)
	if text, isErr := toolText(res); isErr || !strings.Contains(text, "Асанов Асан") || strings.Contains(text, pin) {
		t.Fatalf("whoami: %q (isError=%v)", text, isErr)
	}

	// Период передаётся в ЕСИ.
	_, res = c.call("tools/call", map[string]any{"name": "users_count",
		"arguments": map[string]any{"from": "2026-11-01", "to": "2026-11-30"}}, false)
	if text, isErr := toolText(res); isErr || !strings.Contains(text, `"count":1250`) || !strings.Contains(text, `"total":371014`) {
		t.Fatalf("users_count: %q (isError=%v)", text, isErr)
	}
	_, res = c.call("tools/call", map[string]any{"name": "users_by_gender", "arguments": map[string]any{}}, false)
	if text, isErr := toolText(res); isErr || !strings.Contains(text, `"total":371014`) {
		t.Fatalf("users_by_gender: %q (isError=%v)", text, isErr)
	}
	_, res = c.call("tools/call", map[string]any{"name": "users_by_registration_date",
		"arguments": map[string]any{"interval": "day", "from": "2026-11-01", "to": "2026-11-30"}}, false)
	if text, isErr := toolText(res); isErr || !strings.Contains(text, "2026-11-03") || !strings.Contains(text, `"total":78`) {
		t.Fatalf("users_by_registration_date: %q (isError=%v)", text, isErr)
	}
	// Неверные аргументы — понятная модели ошибка, в ЕСИ не ходим.
	for name, args := range map[string]map[string]any{
		"users_count":                {"from": "01.11.2026"},
		"users_by_registration_date": {"interval": "week"},
		"clients_count":              {"from": "2026-12-01", "to": "2026-11-01"},
	} {
		_, res = c.call("tools/call", map[string]any{"name": name, "arguments": args}, false)
		if text, isErr := toolText(res); !isErr || text == "" {
			t.Fatalf("%s %v: ждали ошибку, получили %q", name, args, text)
		}
	}
	// Токен ЕСИ получен один раз на все вызовы.
	if n := tokens.Load(); n != 1 {
		t.Fatalf("токенов ЕСИ выдано %d, ждали 1", n)
	}
	_, res = c.call("resources/read", map[string]any{"uri": "esia://guide"}, false)
	if contents, _ := res["contents"].([]any); len(contents) != 1 {
		t.Fatalf("resources/read: %v", res)
	}

	// Платформа закрывает сессию DELETE-ом; сервер без сессий не должен на этом падать.
	req, _ := http.NewRequest(http.MethodDelete, c.url, nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Platform-Key", platformKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 500 {
		t.Fatalf("DELETE: статус %d", resp.StatusCode)
	}
}

// closedFor проверяет «не допущен»: initialize и списки отвечают, но пусто; любой вызов — 403.
func closedFor(t *testing.T, c *client) {
	t.Helper()
	c.initialize()
	for method, key := range map[string]string{"tools/list": "tools", "resources/list": "resources", "prompts/list": "prompts"} {
		status, res := c.call(method, map[string]any{}, false)
		if status != http.StatusOK || len(names(res, key)) != 0 {
			t.Fatalf("%s: статус %d, %v — ждали пустой список", method, status, res)
		}
	}
	for method, params := range map[string]any{
		"tools/call":     map[string]any{"name": "whoami", "arguments": map[string]any{}},
		"resources/read": map[string]any{"uri": "esia://guide"},
		"prompts/get":    map[string]any{"name": "summary", "arguments": map[string]any{"from": "2026-11-01", "to": "2026-11-30"}},
	} {
		if status, _ := c.call(method, params, false); status != http.StatusForbidden {
			t.Fatalf("%s: статус %d, ждали 403", method, status)
		}
	}
}

func TestRoleNotAllowed(t *testing.T) {
	url, k, _ := startMCP(t)
	closedFor(t, &client{t: t, url: url, token: k.Token(t, pin, 3), key: platformKey})
}

func TestPlatformWithoutUserOnlyLists(t *testing.T) {
	url, _, _ := startMCP(t)
	c := &client{t: t, url: url, token: platformKey}
	c.initialize()
	_, list := c.call("tools/list", map[string]any{}, false)
	if len(names(list, "tools")) != 6 {
		t.Fatalf("платформа без человека должна видеть список: %v", list)
	}
	_, res := c.call("tools/call", map[string]any{"name": "whoami", "arguments": map[string]any{}}, false)
	if _, isErr := toolText(res); !isErr {
		t.Fatal("без человека инструменты не вызываются")
	}
}

func TestRejected(t *testing.T) {
	url, k, _ := startMCP(t)
	other := kyzmattest.New(t)
	for name, c := range map[string]*client{
		"JWT без ключа платформы":    {t: t, url: url, token: k.Token(t, pin, 5)},
		"неверный ключ платформы":    {t: t, url: url, token: k.Token(t, pin, 5), key: "wrong"},
		"JWT, подписанный не Kyzmat": {t: t, url: url, token: other.Token(t, pin, 5), key: platformKey},
		"мусор вместо JWT":           {t: t, url: url, token: "wrong", key: platformKey},
	} {
		status, _ := c.call("initialize", map[string]any{
			"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
			"clientInfo": map[string]any{"name": "test", "version": "1"},
		}, false)
		if status != http.StatusUnauthorized {
			t.Fatalf("%s: ожидали 401 (по нему платформа понимает «токен не принят»), получили %d", name, status)
		}
	}
}
