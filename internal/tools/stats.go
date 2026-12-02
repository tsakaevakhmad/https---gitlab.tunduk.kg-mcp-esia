package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/system"
)

// maxPoints держит ответ небольшим: платформа обрезает результат инструмента примерно до 6000
// символов. Точек больше — отдаём последние и подсказываем укрупнить интервал или сузить период.
const maxPoints = 120

const periodHelp = "Период — необязательные from и to (ГГГГ-ММ-ДД или ГГГГ-ММ-ДДTЧЧ:ММ:СС), границы включительные; " +
	"to без времени — весь этот день. Без периода — за всё время."

func (t *Tools) registerStats(s *mcp.Server) {
	ro := &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true}

	mcp.AddTool(s, &mcp.Tool{
		Name:  "users_count",
		Title: "Количество пользователей ЕСИ",
		Description: "Сколько всего пользователей в ЕСИ и сколько из них зарегистрировалось за период. " +
			"Вызывай на вопросы «сколько пользователей», «сколько зарегистрировалось в ноябре». " + periodHelp + " " +
			"Ответ: {total — всего в системе (период не влияет), count — зарегистрировано за период}.",
		Annotations: ro,
	}, t.usersCount)

	mcp.AddTool(s, &mcp.Tool{
		Name:  "users_by_gender",
		Title: "Пользователи ЕСИ по полу",
		Description: "Разбивка пользователей ЕСИ по полу: male, female, unknown. " + periodHelp + " " +
			"Ответ: список {gender, count} и total — сумма.",
		Annotations: ro,
	}, t.usersByGender)

	mcp.AddTool(s, &mcp.Tool{
		Name:  "users_by_age_group",
		Title: "Пользователи ЕСИ по возрасту",
		Description: "Разбивка пользователей ЕСИ по возрастным группам: <18, 18-24, 25-34, 35-44, 45-54, 55-64, 65+, " +
			"unknown (дата рождения не заполнена). Возраст — на сегодня. " + periodHelp + " " +
			"Ответ: список {group, count} и total — сумма.",
		Annotations: ro,
	}, t.usersByAgeGroup)

	mcp.AddTool(s, &mcp.Tool{
		Name:  "users_by_registration_date",
		Title: "Регистрации в ЕСИ по датам",
		Description: "Динамика регистраций в ЕСИ: сколько пользователей зарегистрировалось по дням, месяцам или годам. " +
			"Вызывай на вопросы о динамике, росте, пиках регистраций. interval: day, month (по умолчанию) или year; " +
			"для day обязательно задавай короткий период (до 3 месяцев). " + periodHelp + " " +
			"Ответ: points — {date (начало интервала), count} от старых к новым; интервалы без регистраций пропущены " +
			"(это ноль, а не нехватка данных); total — сумма за период.",
		Annotations: ro,
	}, t.usersByRegistrationDate)

	mcp.AddTool(s, &mcp.Tool{
		Name:  "clients_count",
		Title: "Количество OAuth-клиентов ЕСИ",
		Description: "Сколько OAuth-клиентов (подключённых систем) создано в ЕСИ за период по дате создания клиента. " +
			periodHelp + " Ответ: {count}.",
		Annotations: ro,
	}, t.clientsCount)
}

// periodInput — общие аргументы периода.
type periodInput struct {
	From string `json:"from,omitempty" jsonschema:"начало периода включительно: ГГГГ-ММ-ДД или ГГГГ-ММ-ДДTЧЧ:ММ:СС; пусто — с самого начала"`
	To   string `json:"to,omitempty" jsonschema:"конец периода включительно: ГГГГ-ММ-ДД (весь день) или ГГГГ-ММ-ДДTЧЧ:ММ:СС; пусто — по сей момент"`
}

var dateLayouts = []string{"2006-01-02", "2006-01-02T15:04:05", "2006-01-02T15:04"}

func parseDate(name, v string) (time.Time, error) {
	for _, l := range dateLayouts {
		if d, err := time.Parse(l, v); err == nil {
			return d, nil
		}
	}
	return time.Time{}, fmt.Errorf("%s=%q: нужна дата ГГГГ-ММ-ДД или ГГГГ-ММ-ДДTЧЧ:ММ:СС", name, v)
}

// period проверяет даты до запроса в ЕСИ: модели понятнее ошибка с подсказкой, чем 400 системы.
func (in periodInput) period() (system.Period, error) {
	p := system.Period{From: strings.TrimSpace(in.From), To: strings.TrimSpace(in.To)}
	var from, to time.Time
	var err error
	if p.From != "" {
		if from, err = parseDate("from", p.From); err != nil {
			return p, err
		}
	}
	if p.To != "" {
		if to, err = parseDate("to", p.To); err != nil {
			return p, err
		}
	}
	if p.From != "" && p.To != "" && to.Before(from) {
		return p, fmt.Errorf("from (%s) позже to (%s): поменяй их местами", p.From, p.To)
	}
	return p, nil
}

// fail переводит ошибку ЕСИ в текст для модели: без адресов, ключей и внутренних подробностей.
func (t *Tools) fail(ctx context.Context, tool string, err error) error {
	if errors.Is(err, system.ErrBadRequest) {
		return fmt.Errorf("ЕСИ не приняла параметры: %w", err)
	}
	t.log.WarnContext(ctx, tool+": ошибка ЕСИ", slog.Any("error", err))
	return errors.New("ЕСИ сейчас недоступна, попробуй позже")
}

func (t *Tools) usersCount(ctx context.Context, _ *mcp.CallToolRequest, in periodInput) (*mcp.CallToolResult, system.UsersCount, error) {
	p, err := in.period()
	if err != nil {
		return nil, system.UsersCount{}, err
	}
	out, err := t.system.UsersCount(ctx, p)
	if err != nil {
		return nil, system.UsersCount{}, t.fail(ctx, "users_count", err)
	}
	return nil, *out, nil
}

type genderOutput struct {
	Items []system.GenderCount `json:"items"`
	Total int64                `json:"total" jsonschema:"сумма по всем группам"`
}

func (t *Tools) usersByGender(ctx context.Context, _ *mcp.CallToolRequest, in periodInput) (*mcp.CallToolResult, genderOutput, error) {
	p, err := in.period()
	if err != nil {
		return nil, genderOutput{}, err
	}
	items, err := t.system.UsersByGender(ctx, p)
	if err != nil {
		return nil, genderOutput{}, t.fail(ctx, "users_by_gender", err)
	}
	out := genderOutput{Items: items}
	if out.Items == nil {
		out.Items = []system.GenderCount{}
	}
	for _, it := range items {
		out.Total += it.Count
	}
	return nil, out, nil
}

type ageOutput struct {
	Items []system.AgeGroupCount `json:"items"`
	Total int64                  `json:"total" jsonschema:"сумма по всем группам"`
}

func (t *Tools) usersByAgeGroup(ctx context.Context, _ *mcp.CallToolRequest, in periodInput) (*mcp.CallToolResult, ageOutput, error) {
	p, err := in.period()
	if err != nil {
		return nil, ageOutput{}, err
	}
	items, err := t.system.UsersByAgeGroup(ctx, p)
	if err != nil {
		return nil, ageOutput{}, t.fail(ctx, "users_by_age_group", err)
	}
	out := ageOutput{Items: items}
	if out.Items == nil {
		out.Items = []system.AgeGroupCount{}
	}
	for _, it := range items {
		out.Total += it.Count
	}
	return nil, out, nil
}

type registrationInput struct {
	Interval string `json:"interval,omitempty" jsonschema:"шаг: day, month или year; по умолчанию month"`
	From     string `json:"from,omitempty" jsonschema:"начало периода включительно: ГГГГ-ММ-ДД или ГГГГ-ММ-ДДTЧЧ:ММ:СС; пусто — с самого начала"`
	To       string `json:"to,omitempty" jsonschema:"конец периода включительно: ГГГГ-ММ-ДД (весь день) или ГГГГ-ММ-ДДTЧЧ:ММ:СС; пусто — по сей момент"`
}

type registrationOutput struct {
	Interval string             `json:"interval"`
	Points   []system.DateCount `json:"points"`
	Total    int64              `json:"total" jsonschema:"сумма регистраций за весь период (включая непоказанные точки)"`
	Note     string             `json:"note,omitempty"`
}

func (t *Tools) usersByRegistrationDate(ctx context.Context, _ *mcp.CallToolRequest, in registrationInput) (*mcp.CallToolResult, registrationOutput, error) {
	interval := strings.ToLower(strings.TrimSpace(in.Interval))
	if interval == "" {
		interval = "month"
	}
	if interval != "day" && interval != "month" && interval != "year" {
		return nil, registrationOutput{}, fmt.Errorf("interval=%q: допустимо day, month или year", in.Interval)
	}
	p, err := periodInput{From: in.From, To: in.To}.period()
	if err != nil {
		return nil, registrationOutput{}, err
	}
	points, err := t.system.UsersByRegistrationDate(ctx, interval, p)
	if err != nil {
		return nil, registrationOutput{}, t.fail(ctx, "users_by_registration_date", err)
	}

	out := registrationOutput{Interval: interval, Points: points}
	for _, pt := range points {
		out.Total += pt.Count
	}
	switch {
	case len(points) == 0:
		out.Points = []system.DateCount{}
		out.Note = "За период регистраций нет."
	case len(points) > maxPoints:
		out.Points = points[len(points)-maxPoints:]
		out.Note = fmt.Sprintf("Интервалов %d, показаны последние %d (с %s); total — за весь период. "+
			"Для полной картины возьми интервал крупнее или период короче.", len(points), maxPoints, out.Points[0].Date)
	}
	return nil, out, nil
}

type clientsOutput struct {
	Count int64 `json:"count" jsonschema:"OAuth-клиентов создано за период"`
}

func (t *Tools) clientsCount(ctx context.Context, _ *mcp.CallToolRequest, in periodInput) (*mcp.CallToolResult, clientsOutput, error) {
	p, err := in.period()
	if err != nil {
		return nil, clientsOutput{}, err
	}
	n, err := t.system.ClientsCount(ctx, p)
	if err != nil {
		return nil, clientsOutput{}, t.fail(ctx, "clients_count", err)
	}
	return nil, clientsOutput{Count: n}, nil
}
