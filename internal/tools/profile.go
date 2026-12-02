package tools

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/auth"
)

func (t *Tools) registerProfile(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{
		Name:  "whoami",
		Title: "Кто спрашивает",
		Description: "Кто задаёт вопрос: ФИО и роль в Kyzmat AI. " +
			"Вызывай, когда в вопросе есть «я», «мой» и нужно знать, кто это. " +
			"Аргументов нет. Не вызывай для поиска других людей.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, t.whoami)
}

type whoamiInput struct{}

type whoamiOutput struct {
	Name         string `json:"name" jsonschema:"ФИО"`
	Role         string `json:"role" jsonschema:"роль в Kyzmat AI"`
	Organization string `json:"organization,omitempty" jsonschema:"организация в системе; пусто — система открытая"`
}

// whoami отдаёт то, что проверка входа уже знает (JWT и найденный по ПИН человек): в систему не ходим.
// ПИН модели не отдаём: он ей не нужен, а ответ попадает в контекст и журнал платформы.
func (t *Tools) whoami(_ context.Context, req *mcp.CallToolRequest, _ whoamiInput) (*mcp.CallToolResult, whoamiOutput, error) {
	c := auth.CallerOf(req)
	if c.PIN == "" {
		return nil, whoamiOutput{}, errors.New("вызов без сотрудника: профиль неизвестен")
	}
	out := whoamiOutput{Name: c.Name, Role: c.RoleName}
	if c.User != nil {
		out.Organization = c.User.OrgName
	}
	return nil, out, nil
}
