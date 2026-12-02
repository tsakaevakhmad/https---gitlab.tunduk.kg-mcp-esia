// Package tools — инструменты, ресурсы и промпты сервера ЕСИ: whoami (профиль), статистика
// пользователей (users_count, users_by_gender, users_by_age_group, users_by_registration_date),
// clients_count, ресурс esia://guide и промпт summary.
//
// Новый инструмент: метод с сигнатурой
//
//	func(ctx, *mcp.CallToolRequest, ВходнаяСтруктура) (*mcp.CallToolResult, ВыходнаяСтруктура, error)
//
// и строка mcp.AddTool в Register. Схему аргументов go-sdk строит сам по полям структуры
// (теги json и jsonschema — описание поля для модели).
//
// Кому что видно, решать здесь не нужно: недопущенные (роль, нет в системе) получают пустой сервер,
// а до инструментов доходят только допущенные. Здесь — только «что именно ему показать»
// (статистика ЕСИ обезличена — одна и та же для всех допущенных ролей).
package tools

import (
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/fx"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/mcpserver"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/system"
)

// Module добавляет инструменты на MCP-сервер.
var Module = fx.Module("tools",
	fx.Provide(mcpserver.AsToolset(New)),
)

// Tools — инструменты, работающие с системой.
type Tools struct {
	system *system.Client
	log    *slog.Logger
}

// New создаёт набор инструментов.
func New(c *system.Client, log *slog.Logger) *Tools {
	return &Tools{system: c, log: log}
}

// Register добавляет всё на сервер (реализует mcpserver.Toolset).
func (t *Tools) Register(s *mcp.Server) {
	t.registerProfile(s)
	t.registerStats(s)
	t.registerGuide(s)
}
