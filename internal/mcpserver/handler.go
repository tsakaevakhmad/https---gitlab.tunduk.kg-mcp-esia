package mcpserver

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/auth"
	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/config"
)

// Handler — HTTP-обработчик MCP-эндпоинта (по умолчанию /mcp) вместе с проверкой входа.
type Handler struct {
	Path string
	http.Handler
}

// NewHandler отдаёт сервер по Streamable HTTP.
//
// Stateless: сервер не хранит сессий в памяти, поэтому любой экземпляр за балансировщиком
// ответит на любой запрос, а перезапуск не рвёт работу агентов.
// JSONResponse: ответ — обычный JSON, а не поток SSE; платформа понимает оба.
func NewHandler(cfg *config.Config, servers *Servers, guard *auth.Guard) *Handler {
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		if c := auth.FromTokenInfo(sdkauth.TokenInfoFromContext(r.Context())); c.Denied != "" {
			return servers.Closed
		}
		return servers.Full
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})

	return &Handler{Path: cfg.Path, Handler: guard.Wrap(denyCalls(h))}
}

// calls — методы MCP, которые что-то делают или отдают данные. Списки (tools/list и т. п.) и initialize
// недопущенным отвечают как обычно, только пусто.
var calls = map[string]bool{
	"tools/call":          true,
	"resources/read":      true,
	"resources/subscribe": true,
	"prompts/get":         true,
	"completion/complete": true,
}

// maxRPC — сколько тела читать, чтобы узнать метод. Больше — пусть разбирает SDK.
const maxRPC = 8 << 20

// denyCalls: недопущенному (роль не та, человека нет в системе) любой вызов — HTTP 403.
// Через платформу до этого не доходит (списки пустые — модель ничего не вызывает); это защита от
// прямых запросов. Важно: 403 на вызове платформа понимает как «токен не принят» и прерывает ответ
// агента целиком, поэтому на списках 403 не отдаём.
func denyCalls(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := auth.FromTokenInfo(sdkauth.TokenInfoFromContext(r.Context()))
		if c.Denied == "" || r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxRPC))
		if err != nil {
			http.Error(w, "не удалось прочитать запрос", http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var msg struct {
			Method string `json:"method"`
		}
		if json.Unmarshal(body, &msg) == nil && calls[msg.Method] {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "forbidden", "reason": c.Denied})
			return
		}
		next.ServeHTTP(w, r)
	})
}
