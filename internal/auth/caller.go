package auth

import (
	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/system"
)

// callerKey — ключ, под которым Caller лежит в TokenInfo.Extra.
const callerKey = "caller"

// Caller — кто вызывает сервер.
type Caller struct {
	// PIN, Name, RoleID, RoleName — из JWT Kyzmat AI (sub, name, role, role_name).
	PIN      string
	Name     string
	RoleID   string
	RoleName string
	// User — человек в вашей системе (USER_MODE=linked). nil в открытой системе.
	User *system.User
	// Discovery — платформа без человека (служебный ключ в Authorization): видит список инструментов,
	// чтобы админ мог разрешить их агентам, но вызывать ничего не может.
	Discovery bool
	// Denied — почему закрыто (роль не допущена, человека нет в системе). Непусто — списки
	// инструментов, ресурсов и промптов пустые, вызовы — HTTP 403.
	Denied string
}

// Allowed — человек допущен к инструментам.
func (c Caller) Allowed() bool { return !c.Discovery && c.Denied == "" && c.PIN != "" }

// CallerOf достаёт Caller из запроса MCP.
func CallerOf(req mcp.Request) Caller {
	extra := req.GetExtra()
	if extra == nil || extra.TokenInfo == nil {
		return Caller{}
	}
	return FromTokenInfo(extra.TokenInfo)
}

// FromTokenInfo — Caller из TokenInfo (его кладёт в контекст HTTP-запроса проверка входа).
func FromTokenInfo(info *sdkauth.TokenInfo) Caller {
	if info == nil {
		return Caller{}
	}
	c, _ := info.Extra[callerKey].(Caller)
	return c
}

// tokenInfo упаковывает Caller так, как его передаёт go-sdk: middleware кладёт TokenInfo
// в контекст HTTP-запроса, а SDK — в req.Extra.TokenInfo каждого вызова.
func tokenInfo(c Caller) *sdkauth.TokenInfo {
	return &sdkauth.TokenInfo{UserID: c.PIN, Extra: map[string]any{callerKey: c}}
}

// RequestAs собирает вызов инструмента от имени c. Для тестов инструментов.
func RequestAs(c Caller) *mcp.CallToolRequest {
	return &mcp.CallToolRequest{Extra: &mcp.RequestExtra{TokenInfo: tokenInfo(c)}}
}
