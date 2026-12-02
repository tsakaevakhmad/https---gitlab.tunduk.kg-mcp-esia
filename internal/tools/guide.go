package tools

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Ресурсы и промпты — для MCP-клиентов, которые их читают (Claude Desktop, IDE и т. п.).
// Агенты платформы сейчас работают только с инструментами (tools/list, tools/call): справку, которую
// должна видеть модель агента, делайте инструментом. Правило доступа то же: недопущенным — пустые
// списки, вызовы — 403.

const guideURI = "esia://guide"

const guideText = `ЕСИ — единая система идентификации. Сервер отдаёт только обезличенную статистику (счётчики),
персональных данных нет.

Период (from, to) — по дате регистрации пользователя (у OAuth-клиентов — по дате создания), границы включительные.
Формат: ГГГГ-ММ-ДД или ГГГГ-ММ-ДДTЧЧ:ММ:СС; to без времени — весь день.

users_count               — всего пользователей и зарегистрировано за период
users_by_gender           — по полу: male, female, unknown
users_by_age_group        — по возрасту на сегодня: <18, 18-24, 25-34, 35-44, 45-54, 55-64, 65+, unknown
users_by_registration_date — регистрации по дням/месяцам/годам; интервалы без регистраций пропущены
clients_count             — OAuth-клиенты (подключённые системы), созданные за период`

func (t *Tools) registerGuide(s *mcp.Server) {
	s.AddResource(&mcp.Resource{
		URI:         guideURI,
		Name:        "guide",
		Title:       "Справка по статистике ЕСИ",
		Description: "Что за показатели и как задавать период.",
		MIMEType:    "text/plain",
	}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{
			{URI: guideURI, MIMEType: "text/plain", Text: guideText},
		}}, nil
	})

	s.AddPrompt(&mcp.Prompt{
		Name:        "summary",
		Title:       "Сводка по пользователям ЕСИ",
		Description: "Сводка статистики пользователей ЕСИ за период.",
		Arguments: []*mcp.PromptArgument{
			{Name: "from", Description: "начало периода, ГГГГ-ММ-ДД", Required: true},
			{Name: "to", Description: "конец периода, ГГГГ-ММ-ДД", Required: true},
		},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		from, to := req.Params.Arguments["from"], req.Params.Arguments["to"]
		return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{
			Role: "user",
			Content: &mcp.TextContent{Text: "Сделай сводку по пользователям ЕСИ за период с " + from + " по " + to + ": " +
				"сколько всего и сколько зарегистрировалось (users_count), разбивка по полу и возрасту за период " +
				"(users_by_gender, users_by_age_group), динамика регистраций по месяцам (users_by_registration_date). " +
				"Коротко, с цифрами и долями в процентах."},
		}}}, nil
	})
}
