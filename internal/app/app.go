// Package app собирает приложение из модулей. Новый модуль подключается здесь одной строкой.
package app

import (
	"go.uber.org/fx"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/auth"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/config"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/httpserver"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/kyzmat"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/logger"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/mcpserver"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/metrics"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/system"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/tools"
)

// Module — приложение целиком.
var Module = fx.Options(
	// Основа.
	config.Module,
	logger.Module,
	logger.WithFxLogger,
	metrics.Module,

	// Kyzmat AI (ключи JWT, роли), система и вход.
	kyzmat.Module,
	system.Module,
	auth.Module,

	// MCP и инструменты.
	mcpserver.Module,
	tools.Module,

	// HTTP: MCP-эндпоинт и пробы.
	httpserver.Module,
)
