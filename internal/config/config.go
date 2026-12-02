// Package config читает настройки сервера из переменных окружения.
//
// Все переменные перечислены в README и в .env.example. Отдельной библиотеки нет:
// os.Getenv и значения по умолчанию.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.uber.org/fx"
)

// Module даёт *Config остальным модулям.
var Module = fx.Module("config", fx.Provide(Load))

// UserMode — нужен ли человек в вашей системе, чтобы работать с инструментами.
type UserMode string

const (
	// UserOpen — открытая система (как api-vacancy): данные одинаковы для всех, кому открыта роль.
	// Человека в системе искать не нужно, ПИН используется только для журнала.
	UserOpen UserMode = "open"
	// UserLinked — закрытая система (как api-nrk): человек должен быть в системе. Его находят по ПИН
	// (sub в JWT), и от него зависит, что видно (например, только записи его организации).
	// Нет человека — как «роль не допущена»: пустые списки и 403 на вызовы.
	UserLinked UserMode = "linked"
)

// AnyRole в ALLOWED_ROLES — пускать любую роль Kyzmat AI.
const AnyRole = "*"

// Config — все настройки сервера.
type Config struct {
	// Addr — где слушать MCP и /healthz, /readyz. Например ":8080".
	Addr string
	// MetricsAddr — где отдавать /metrics, например ":9090". Пусто — метрики не отдаются.
	MetricsAddr string
	// Path — путь MCP-эндпоинта. Этот адрес вписывают в консоли платформы.
	Path string

	// PlatformKey — служебный ключ сервера из консоли платформы. Платформа присылает его в каждом
	// запросе заголовком X-Platform-Key (вместе с JWT человека), а без человека — в Authorization
	// (только чтобы узнать список инструментов).
	PlatformKey string

	// KyzmatURL — адрес Kyzmat AI, например https://ai.kyzmat.kg. Отсюда — открытые ключи JWT
	// ({KyzmatURL}/.well-known/jwks.json) и список ролей ({KyzmatURL}/api/v1/integration/roles).
	KyzmatURL string
	// JWKSURL — открытые ключи JWT, если не по адресу выше.
	JWKSURL string
	// Issuer — ожидаемый iss в JWT.
	Issuer string
	// IntegrationKey — ключ вашей системы в Kyzmat AI (kzi_…): по нему сервер получает список ролей.
	// Необязателен: без него сервер просто не проверяет ALLOWED_ROLES по списку при запуске.
	IntegrationKey string

	// AllowedRoles — id ролей Kyzmat AI, которым открыты инструменты ("*" — любой роли).
	AllowedRoles []string
	// UserMode — open или linked (см. выше).
	UserMode UserMode

	// ESIAURL — адрес ЕСИ без пути, например https://esi.example.kg. От него — API статистики
	// ({ESIAURL}{ESIAAPIPath}) и выдача токена ({ESIAURL}/connect/token).
	ESIAURL string
	// ESIAAPIPath — путь API статистики, по умолчанию /Grafana/api/v1.
	ESIAAPIPath string
	// ESIATokenURL — адрес выдачи токена OAuth 2.0, если не {ESIAURL}/connect/token.
	ESIATokenURL string
	// ESIAClientID, ESIAClientSecret — OAuth-клиент ЕСИ (grant type client_credentials), заводит
	// администратор ЕСИ. JWT Kyzmat AI ЕСИ не знает: сервер ходит в неё своим клиентом.
	ESIAClientID     string
	ESIAClientSecret string
	// ESIAScope — scope'ы токена через пробел.
	ESIAScope string
	// SystemTimeout — сколько ждать ответа ЕСИ.
	SystemTimeout time.Duration

	// LogLevel — debug, info, warn или error.
	LogLevel string
	// ShutdownTimeout — сколько ждать завершения текущих запросов при остановке.
	ShutdownTimeout time.Duration
}

var roleID = regexp.MustCompile(`^[0-9]{1,18}$`)

// Load читает окружение и проверяет, что настройки согласованы.
func Load() (*Config, error) {
	cfg := &Config{
		Addr:             env("ADDR", ":8080"),
		MetricsAddr:      env("METRICS_ADDR", ":9090"),
		Path:             env("MCP_PATH", "/mcp"),
		PlatformKey:      os.Getenv("PLATFORM_KEY"),
		KyzmatURL:        strings.TrimRight(os.Getenv("KYZMAT_URL"), "/"),
		JWKSURL:          os.Getenv("KYZMAT_JWKS_URL"),
		Issuer:           env("KYZMAT_ISSUER", "kyzmat-ai"),
		IntegrationKey:   os.Getenv("KYZMAT_INTEGRATION_KEY"),
		AllowedRoles:     list(os.Getenv("ALLOWED_ROLES")),
		UserMode:         UserMode(env("USER_MODE", string(UserOpen))),
		ESIAURL:          strings.TrimRight(os.Getenv("ESIA_URL"), "/"),
		ESIAAPIPath:      env("ESIA_API_PATH", "/Grafana/api/v1"),
		ESIATokenURL:     os.Getenv("ESIA_TOKEN_URL"),
		ESIAClientID:     os.Getenv("ESIA_CLIENT_ID"),
		ESIAClientSecret: os.Getenv("ESIA_CLIENT_SECRET"),
		ESIAScope:        env("ESIA_SCOPE", "statistics_api IdentityServerApi"),
		LogLevel:         env("LOG_LEVEL", "info"),
		SystemTimeout:    15 * time.Second,
		ShutdownTimeout:  20 * time.Second,
	}
	if cfg.ESIATokenURL == "" && cfg.ESIAURL != "" {
		cfg.ESIATokenURL = cfg.ESIAURL + "/connect/token"
	}
	if cfg.JWKSURL == "" && cfg.KyzmatURL != "" {
		cfg.JWKSURL = cfg.KyzmatURL + "/.well-known/jwks.json"
	}

	var err error
	if cfg.SystemTimeout, err = duration("ESIA_TIMEOUT", cfg.SystemTimeout); err != nil {
		return nil, err
	}
	if cfg.ShutdownTimeout, err = duration("SHUTDOWN_TIMEOUT", cfg.ShutdownTimeout); err != nil {
		return nil, err
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// Validate ловит ошибки настройки при запуске, а не на первом запросе.
func (c *Config) Validate() error {
	if len(c.PlatformKey) < 32 {
		return errors.New("PLATFORM_KEY: нужен служебный ключ сервера из консоли платформы, не короче 32 символов " +
			"(сгенерировать: openssl rand -hex 32)")
	}
	if c.JWKSURL == "" {
		return errors.New("KYZMAT_URL не задан: адрес Kyzmat AI, оттуда берутся открытые ключи JWT")
	}
	if u, err := url.Parse(c.JWKSURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("KYZMAT_JWKS_URL=%q: нужен адрес http(s)", c.JWKSURL)
	}
	if c.Issuer == "" {
		return errors.New("KYZMAT_ISSUER пуст")
	}
	if len(c.AllowedRoles) == 0 {
		return errors.New("ALLOWED_ROLES пуст: перечислите id ролей Kyzmat AI через запятую (список: команда roles) или * — любой роли")
	}
	for _, id := range c.AllowedRoles {
		if id != AnyRole && !roleID.MatchString(id) {
			return fmt.Errorf("ALLOWED_ROLES: %q — id роли это число (или *)", id)
		}
	}
	if slices.Contains(c.AllowedRoles, AnyRole) && len(c.AllowedRoles) > 1 {
		return errors.New("ALLOWED_ROLES: * — уже любая роль, другие id рядом не нужны")
	}
	switch c.UserMode {
	case UserOpen:
	case UserLinked:
		// Статистика ЕСИ обезличена и одинакова для всех: искать человека по ПИН негде и незачем.
		return errors.New("USER_MODE=linked: у API статистики ЕСИ нет поиска человека по ПИН, нужен USER_MODE=open")
	default:
		return fmt.Errorf("USER_MODE=%q: ожидается open", c.UserMode)
	}
	if err := httpURL("ESIA_URL", c.ESIAURL); err != nil {
		return err
	}
	if err := httpURL("ESIA_TOKEN_URL", c.ESIATokenURL); err != nil {
		return err
	}
	if !strings.HasPrefix(c.ESIAAPIPath, "/") {
		return fmt.Errorf("ESIA_API_PATH=%q: путь должен начинаться с /", c.ESIAAPIPath)
	}
	if c.ESIAClientID == "" || c.ESIAClientSecret == "" {
		return errors.New("ESIA_CLIENT_ID и ESIA_CLIENT_SECRET: OAuth-клиент ЕСИ (client_credentials) из админки ЕСИ")
	}
	if strings.TrimSpace(c.ESIAScope) == "" {
		return errors.New("ESIA_SCOPE пуст: нужны statistics_api IdentityServerApi")
	}
	return nil
}

func httpURL(key, v string) error {
	if v == "" {
		return fmt.Errorf("%s не задан: адрес ЕСИ, например https://esi.example.kg", key)
	}
	if u, err := url.Parse(v); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("%s=%q: нужен адрес http(s)", key, v)
	}
	return nil
}

// RoleAllowed — открыты ли инструменты роли с этим id.
func (c *Config) RoleAllowed(id string) bool {
	return slices.Contains(c.AllowedRoles, AnyRole) || (id != "" && slices.Contains(c.AllowedRoles, id))
}

func list(v string) []string {
	var out []string
	for item := range strings.SplitSeq(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func duration(key string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s=%q: ожидается длительность вида 15s: %w", key, v, err)
	}
	return d, nil
}
