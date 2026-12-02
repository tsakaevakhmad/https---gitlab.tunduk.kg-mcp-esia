package system

import (
	"context"
	"net/url"
)

// Period — необязательный период по дате регистрации (у клиентов — по дате создания).
// Формат границ: 2026-11-01 или 2026-11-01T08:00:00; границы включительные, пусто — без границы.
type Period struct {
	From string
	To   string
}

func (p Period) query() url.Values {
	q := url.Values{}
	if p.From != "" {
		q.Set("from", p.From)
	}
	if p.To != "" {
		q.Set("to", p.To)
	}
	return q
}

// UsersCount — ответ GET /Users/Count.
type UsersCount struct {
	Total int64 `json:"total" jsonschema:"всего пользователей в ЕСИ (период не влияет)"`
	Count int64 `json:"count" jsonschema:"зарегистрировано за период"`
}

// GenderCount — элемент GET /Users/ByGender.
type GenderCount struct {
	Gender string `json:"gender" jsonschema:"male, female или unknown"`
	Count  int64  `json:"count"`
}

// AgeGroupCount — элемент GET /Users/ByAgeGroup.
type AgeGroupCount struct {
	Group string `json:"group" jsonschema:"<18, 18-24, 25-34, 35-44, 45-54, 55-64, 65+ или unknown"`
	Count int64  `json:"count"`
}

// DateCount — элемент GET /Users/ByRegistrationDate.
type DateCount struct {
	Date  string `json:"date" jsonschema:"начало интервала, ГГГГ-ММ-ДД"`
	Count int64  `json:"count"`
}

// UsersCount — GET /Users/Count?from&to.
func (c *Client) UsersCount(ctx context.Context, p Period) (*UsersCount, error) {
	var out UsersCount
	if err := c.get(ctx, "/Users/Count", p.query(), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UsersByGender — GET /Users/ByGender?from&to.
func (c *Client) UsersByGender(ctx context.Context, p Period) ([]GenderCount, error) {
	var out []GenderCount
	if err := c.get(ctx, "/Users/ByGender", p.query(), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// UsersByAgeGroup — GET /Users/ByAgeGroup?from&to. Возраст — на сегодняшнюю дату.
func (c *Client) UsersByAgeGroup(ctx context.Context, p Period) ([]AgeGroupCount, error) {
	var out []AgeGroupCount
	if err := c.get(ctx, "/Users/ByAgeGroup", p.query(), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// UsersByRegistrationDate — GET /Users/ByRegistrationDate?interval&from&to.
// interval: day, month или year. Интервалы без регистраций ЕСИ не возвращает.
func (c *Client) UsersByRegistrationDate(ctx context.Context, interval string, p Period) ([]DateCount, error) {
	q := p.query()
	q.Set("interval", interval)
	var out []DateCount
	if err := c.get(ctx, "/Users/ByRegistrationDate", q, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ClientsCount — GET /Clients/Count?from&to: OAuth-клиенты, созданные за период.
func (c *Client) ClientsCount(ctx context.Context, p Period) (int64, error) {
	var out struct {
		Count int64 `json:"count"`
	}
	if err := c.get(ctx, "/Clients/Count", p.query(), &out); err != nil {
		return 0, err
	}
	return out.Count, nil
}
