package kyzmat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"go.uber.org/fx"

	"git.infocom.lan/kyzmat-ai/centrality/mcp-esia/internal/config"
)

// Role — роль Kyzmat AI. ID — тот же, что claim role в JWT (там числом).
type Role struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Roles — API интеграции Kyzmat AI: GET {KYZMAT_URL}/api/v1/integration/roles с ключом вашей системы
// (Authorization: Bearer kzi_…). Ключ выдаёт администратор Kyzmat AI, у каждой системы свой.
type Roles struct {
	url  string
	key  string
	http *http.Client
}

// ErrNoIntegrationKey — KYZMAT_INTEGRATION_KEY или KYZMAT_URL не задан.
var ErrNoIntegrationKey = errors.New("нужны KYZMAT_URL и KYZMAT_INTEGRATION_KEY")

func NewRoles(cfg *config.Config) *Roles {
	r := &Roles{key: cfg.IntegrationKey, http: &http.Client{Timeout: 10 * time.Second}}
	if cfg.KyzmatURL != "" {
		r.url = cfg.KyzmatURL + "/api/v1/integration/roles"
	}
	return r
}

// List — все роли Kyzmat AI по порядку id.
func (r *Roles) List(ctx context.Context) ([]Role, error) {
	if r.url == "" || r.key == "" {
		return nil, ErrNoIntegrationKey
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.key)
	resp, err := r.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("сервис Kyzmat AI недоступен: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, errors.New("сервис Kyzmat AI не принял KYZMAT_INTEGRATION_KEY")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("сервис Kyzmat AI ответил %d", resp.StatusCode)
	}
	var out struct {
		Roles []Role `json:"roles"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("список ролей: %w", err)
	}
	return out.Roles, nil
}

// checkRoles при запуске сверяет ALLOWED_ROLES со списком ролей Kyzmat AI и пишет в журнал, каким
// ролям открыт сервер. Не блокирует запуск: без ключа интеграции или при недоступном Kyzmat AI — только запись.
func checkRoles(lc fx.Lifecycle, cfg *config.Config, roles *Roles, log *slog.Logger) {
	lc.Append(fx.Hook{OnStart: func(context.Context) error {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			list, err := roles.List(ctx)
			if errors.Is(err, ErrNoIntegrationKey) {
				log.Info("KYZMAT_INTEGRATION_KEY не задан: ALLOWED_ROLES не сверяются со списком ролей")
				return
			}
			if err != nil {
				log.Warn("список ролей Kyzmat AI не получен, ALLOWED_ROLES не сверены", slog.Any("error", err))
				return
			}
			known := map[string]string{}
			for _, r := range list {
				known[r.ID] = r.Name
			}
			for _, id := range cfg.AllowedRoles {
				switch name, ok := known[id]; {
				case id == config.AnyRole:
					log.Info("сервер открыт любой роли Kyzmat AI", slog.Int("roles", len(list)))
				case ok:
					log.Info("роль допущена", slog.String("id", id), slog.String("name", name))
				default:
					log.Warn("в ALLOWED_ROLES роль, которой нет в Kyzmat AI", slog.String("id", id))
				}
			}
		}()
		return nil
	}})
}
