# MCP ЕСИ — статистика пользователей ЕСИ для агентов Kyzmat AI

MCP-сервер, через который агенты **Kyzmat AI** отвечают на вопросы о пользователях ЕСИ (единой системы
идентификации): сколько их, кто они по полу и возрасту, как растут регистрации, сколько подключено систем.
Данные — из API статистики ЕСИ (`/Grafana/api/v1`), только обезличенные счётчики.

Собран из шаблона `mcp-template` — как устроены JWT Kyzmat AI, ключ платформы и роли: [GUIDE.md](GUIDE.md).

## Инструменты

| Инструмент | API ЕСИ | Что отдаёт |
|---|---|---|
| `whoami` | — | ФИО и роль спрашивающего (инструмент профиля) |
| `users_count` | `GET /Users/Count` | всего пользователей и зарегистрировано за период |
| `users_by_gender` | `GET /Users/ByGender` | по полу: male, female, unknown + сумма |
| `users_by_age_group` | `GET /Users/ByAgeGroup` | по возрасту (на сегодня) + сумма |
| `users_by_registration_date` | `GET /Users/ByRegistrationDate` | регистрации по `day`/`month`/`year`; не больше 120 точек (последние), `total` — за весь период |
| `clients_count` | `GET /Clients/Count` | OAuth-клиенты, созданные за период |

У всех, кроме `whoami`, — необязательный период `from`/`to` (`ГГГГ-ММ-ДД` или `ГГГГ-ММ-ДДTЧЧ:ММ:СС`, включительно);
даты проверяются до запроса в ЕСИ. Ещё ресурс `esia://guide` и промпт `summary` (сводка за период).

В ЕСИ сервер ходит своим OAuth-клиентом (`client_credentials`): токен с `/connect/token` кэшируется до истечения
(минус 60 с), на 401 — берётся новый и запрос повторяется один раз.

Каждый запрос проверяется по порядку:

| # | Что | Не прошло |
|---|---|---|
| 1 | `X-Platform-Key` = `PLATFORM_KEY` — запрос пришёл через платформу | **401** |
| 2 | JWT Kyzmat AI в `Authorization`: подпись RS256 по JWKS, `iss`, `exp` | **401** (ключи недоступны — 500) |
| 3 | роль (`role` в JWT) — в `ALLOWED_ROLES` | пустые списки, вызовы — **403** |

Внутри: go-sdk MCP v1.8.0, golang-jwt v5, uber fx (у каждого пакета свой `fx.Module`), slog, Prometheus.

## Что где лежит

```
cmd/server/main.go        точка входа; `server roles` — роли Kyzmat AI
internal/app              сборка приложения из модулей
internal/config           настройки из переменных окружения
internal/kyzmat           проверка JWT по JWKS Kyzmat AI, список ролей (API интеграции)
internal/kyzmattest       поддельный Kyzmat AI для тестов: свой ключ, JWKS, выпуск JWT
internal/auth             порядок проверок: ключ платформы → JWT → роль → человек (Caller)
internal/system           клиент API статистики ЕСИ: токен client_credentials, эндпоинты /Grafana/api/v1
internal/mcpserver        два MCP-сервера (полный и пустой для недопущенных), 403 на вызовы, метрики
internal/tools            whoami, users_*, clients_count, ресурс esia://guide, промпт summary
internal/httpserver       основной порт: /mcp, /healthz, /readyz; запуск и остановка
internal/metrics          /metrics на отдельном порту
```

## Запуск

Go на машине не нужен: `./go.sh` запускает Go в Docker.

```bash
./go.sh test -race ./...   # тесты
./go.sh vet ./...

cp .env.example .env       # заполните
docker build -t esia-mcp .
docker run --rm --env-file .env -p 8080:8080 -p 9090:9090 esia-mcp
docker run --rm --env-file .env esia-mcp roles    # роли Kyzmat AI — из них выбрать ALLOWED_ROLES
```

### Docker Compose

```bash
cp .env.example .env                       # заполнить; порт хоста — MCP_PORT (по умолчанию 8080)
docker compose up -d --build
curl -f http://localhost:8080/readyz
docker compose logs -f
docker compose run --rm esia-mcp roles     # роли Kyzmat AI
docker compose down
```

### Настройки

| Переменная | По умолчанию | Что это |
|---|---|---|
| `PLATFORM_KEY` | — (обязательна, ≥ 32 символов) | служебный ключ сервера из консоли платформы; приходит в `X-Platform-Key` |
| `KYZMAT_URL` | — (обязательна) | адрес Kyzmat AI: JWKS и API интеграции |
| `KYZMAT_JWKS_URL` | `{KYZMAT_URL}/.well-known/jwks.json` | открытые ключи JWT |
| `KYZMAT_ISSUER` | `kyzmat-ai` | ожидаемый `iss` |
| `KYZMAT_INTEGRATION_KEY` | — | ключ вашей системы в Kyzmat AI (`kzi_…`) — для списка ролей |
| `ALLOWED_ROLES` | — (обязательна) | id ролей через запятую или `*` |
| `ESIA_URL` | — (обязательна) | домен ЕСИ, например `https://esi.example.kg` |
| `ESIA_CLIENT_ID` | — (обязательна) | OAuth-клиент ЕСИ (`client_credentials`) |
| `ESIA_CLIENT_SECRET` | — (обязательна) | его секрет |
| `ESIA_SCOPE` | `statistics_api IdentityServerApi` | scope'ы токена |
| `ESIA_API_PATH` | `/Grafana/api/v1` | путь API статистики |
| `ESIA_TOKEN_URL` | `{ESIA_URL}/connect/token` | выдача токена |
| `ESIA_TIMEOUT` | `15s` | сколько ждать ЕСИ |
| `USER_MODE` | `open` | только `open`: статистика обезличена, человека в ЕСИ не ищем |
| `ADDR` | `:8080` | MCP и пробы |
| `MCP_PATH` | `/mcp` | путь MCP-эндпоинта |
| `METRICS_ADDR` | `:9090` | `/metrics`; пусто — не отдавать |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `SHUTDOWN_TIMEOUT` | `20s` | сколько ждать текущие запросы при остановке |

Пробы: `/healthz` — процесс жив; `/readyz` — запущен и не останавливается.
Метрики инструментов: `mcp_tool_calls_total{tool,status}`, `mcp_tool_call_duration_seconds`.

## Как подключить к платформе

В консоли платформы: **MCP-серверы → добавить** — адрес (`http://esia-mcp:8080/mcp`), вход **токеном сотрудника**,
**служебный ключ** = `PLATFORM_KEY`. Дальше — разрешить инструменты агенту Kyzmat AI и указать `whoami` как
инструмент профиля. Подробно — [GUIDE.md, раздел 7](GUIDE.md#7-подключение).

## Проверка руками

```bash
H=(-H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -H 'MCP-Protocol-Version: 2025-06-18')
curl -s localhost:8080/mcp "${H[@]}" -H "Authorization: Bearer $JWT" -H "X-Platform-Key: $PLATFORM_KEY" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

Готовые запросы (свой JWT, чужая роль, без ключа платформы) — в коллекции Endpoint `centrality/api`, ветка `endpoint`, папка «MCP-сервер партнёра».

## Тесты

- `internal/system/client_test.go` — токен ЕСИ: кэш, истечение, повтор на 401; 400 и 403 ЕСИ.
- `internal/app/app_test.go` — приложение целиком с поддельной ЕСИ: допущенная роль видит и вызывает инструменты
  (период уходит в ЕСИ, токен получен один раз, неверные даты/interval — ошибка без запроса), чужая роль — пустые
  списки и 403, платформа без человека — только список, 401 без ключа платформы и с чужим JWT.
- `internal/kyzmat/jwt_test.go`, `internal/auth/middleware_test.go` — проверка JWT и входа (из шаблона).
