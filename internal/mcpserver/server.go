// Package mcpserver собирает MCP-сервер из наборов инструментов и отдаёт его по Streamable HTTP.
//
// Новый набор инструментов подключается в своём модуле одной строкой:
//
//	fx.Provide(mcpserver.AsToolset(NewItemTools))
package mcpserver

import (
	"context"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/fx"
)

// Module даёт *Servers и *Handler.
var Module = fx.Module("mcpserver",
	fx.Provide(New, NewHandler),
)

// Название и версия сервера видны платформе при подключении (initialize).
const (
	serverName    = "esia-mcp"
	serverTitle   = "Статистика ЕСИ"
	serverVersion = "0.1.0"
)

// instructions — общая подсказка модели про сервер целиком. Коротко: что за система
// и что важно знать до вызова любого инструмента.
const instructions = `Статистика пользователей ЕСИ (единой системы идентификации): только обезличенные счётчики,
персональных данных нет. Период (from, to) — по дате регистрации, границы включительные, даты ГГГГ-ММ-ДД.
«За ноябрь 2026» — from=2026-11-01, to=2026-11-30. Цифры бери только из ответов инструментов, не выдумывай.`

// Toolset — группа связанных инструментов (ресурсов, промптов), которая сама добавляет себя на сервер.
type Toolset interface {
	Register(s *mcp.Server)
}

// AsToolset кладёт результат конструктора в группу "mcp_tools", откуда New забирает все наборы.
func AsToolset(constructor any) any {
	return fx.Annotate(constructor, fx.As(new(Toolset)), fx.ResultTags(`group:"mcp_tools"`))
}

// Params — зависимости сервера.
type Params struct {
	fx.In

	Logger     *slog.Logger
	Registerer prometheus.Registerer
	Toolsets   []Toolset `group:"mcp_tools"`
}

// Servers — два MCP-сервера: Full со всеми инструментами и Closed без них — для тех, кому закрыто
// (роль не допущена, человека нет в системе). Какой отвечает — решает Handler по Caller запроса.
type Servers struct {
	Full   *mcp.Server
	Closed *mcp.Server
}

// capabilities объявлены явно: у закрытого сервера тоже есть tools/resources/prompts — просто пустые
// списки, а не «метод не поддерживается» (иначе платформа сочла бы сервер сломанным).
var capabilities = &mcp.ServerCapabilities{
	Tools:     &mcp.ToolCapabilities{},
	Resources: &mcp.ResourceCapabilities{},
	Prompts:   &mcp.PromptCapabilities{},
}

// New создаёт оба сервера.
func New(p Params) (*Servers, error) {
	impl := &mcp.Implementation{Name: serverName, Title: serverTitle, Version: serverVersion}
	opts := &mcp.ServerOptions{Instructions: instructions, Logger: p.Logger, Capabilities: capabilities,
		// Списки зависят от роли и человека: кэшировать их можно только для этого человека и не дольше ответа.
		// По умолчанию SDK пишет cacheScope "public" — промежуточный кэш отдал бы чужой роли чужой список.
		SetCacheable: func(_ context.Context, _ mcp.Request, c *mcp.Cacheable) {
			c.CacheScope, c.TTLMs = "private", 0
		}}

	full := mcp.NewServer(impl, opts)
	for _, ts := range p.Toolsets {
		ts.Register(full)
	}
	calls, err := newCallObserver(p.Registerer, p.Logger)
	if err != nil {
		return nil, err
	}
	// Порядок: сначала отсекаем вызовы без человека, потом считаем то, что дошло до инструментов.
	full.AddReceivingMiddleware(blockDiscoveryCalls, calls.middleware)

	return &Servers{Full: full, Closed: mcp.NewServer(impl, opts)}, nil
}
