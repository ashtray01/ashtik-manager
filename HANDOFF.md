# HANDOFF — AshTik Manager

Точка передачи контекста между сессиями разработки. Обновляется по мере продвижения.
Последнее обновление: 2026-11-26 (сессия 3, продолжение после OOM).

## Что это

Self-hosted приложение для централизованного управления MikroTik RouterOS 7 по SSH:
мониторинг, резервное копирование, обновления, уведомления. Модульный монолит на Go +
SQLite + встроенный Vue 3 SPA. Единственный администратор, Argon2id, серверные сессии.

## Состояние на текущий момент

| Область | Статус |
|---|---|
| Каркас, зависимости, сборка | готово |
| config, crypto (AES-256-GCM keyring), database + миграции | готово |
| auth (argon2id, сессии, CSRF, rate limit) | готово |
| routeros (SSH-транспорт, парсеры, версии, mock) | готово |
| scheduler (окна обслуживания, IANA TZ) | готово |
| devices (CRUD, группы, теги, CSV, зависимости) | готово |
| monitoring (метрики, трафик, ping, поллер, кэш) | готово |
| jobs (персистентная очередь и исполнитель) | готово |
| backups (binary, export, snapshots, diff, restore) | готово |
| updates (политики, очередь, preflight, установка, RouterBOOT) | готово |
| notifications (центр, SMTP, Telegram, Webhook) | готово |
| server (REST, WebSocket, статика, безопасность) | готово |
| web UI (Vue 3, RU/EN, темы, все страницы) | typecheck + build чисто |
| Docker / compose / Makefile / .env.example | **не сделано** |
| CI (GitHub Actions), release workflow | **не сделано** |
| Документация (README, ARCHITECTURE, ROADMAP, SECURITY, CONTRIBUTING, CHANGELOG) | **не сделано** |
| E2E-тесты, node unit-тесты фронтенда | **не сделано** |

## Проверки, которые уже проходят

```bash
GOFLAGS=-p=1 go test ./...            # все пакеты ok
cd web && npx vue-tsc --noEmit        # 0 ошибок
cd web && npm run build               # dist в webassets/dist
go build -o /tmp/ashtik ./cmd/ashtik  # бинарник со встроенным SPA
```

Ручной smoke-тест (выполнен): `/healthz` 200, `/api/setup/status` → required,
`POST /api/setup` с одноразовым токеном → 201 + сессия, повторный setup → 409,
`/api/dashboard` 200, POST без CSRF → 403, без cookie → 401, неверный пароль → 401,
WS без cookie → 401, SPA и deep-link отдаются, `/etc/passwd` через `--path-as-is` → 404.

## Ограничения окружения (важно)

- Хост рассчитан на 4 ГБ RAM, ранее OOM-killer убивал сборку. Использовать
  `GOFLAGS=-p=2` (или `-p=1`) и `NODE_OPTIONS=--max-old-space-size=2560`.
  Не запускать `go test ./...` и `npm run build` одновременно.
- Node/npm/Go ставятся локально в контейнер разработки, в репозитории их нет.
- Docker доступен, но образ ещё не собирался.

## Следующие шаги (в порядке приоритета)

1. Dockerfile (multi-stage, non-root, distroless/scratch-like), compose.yaml,
   Makefile, .env.example.
2. Проверка работы контейнера: setup → логин → dashboard, сохранение данных в volume.
3. Документация: README.md, README.ru.md, ARCHITECTURE.md, ROADMAP.md,
   SECURITY.md, CONTRIBUTING.md, CHANGELOG.md, docs/ (установка, обновление,
   аварийное восстановление, эксплуатация по HTTP).
4. CI: go test/vet/lint/govulncheck, web lint/typecheck/test/build,
   docker build, secret scan; release workflow в GHCR по тегу.
5. Фронтенд: unit-тесты (vitest) для format/traffic/store, базовый E2E.
6. Финальная проверка безопасности и чек-лист beta-релиза.

## Ключевые архитектурные решения

- **Транспорт SSH** — интерфейс `routeros.Transport`; бизнес-логика тестируется на
  `routeros/mock` с реалистичными фикстурами. Host key проверяется всегда
  (`known_hosts`-подобное хранение отпечатка в БД), `ssh.InsecureIgnoreHostKey` не
  используется; при смене ключа устройство уходит в `host_key_changed` и операции
  блокируются до ручного подтверждения.
- **Секреты** — AES-256-GCM, мастер-ключ в отдельном файле/переменной, nonce на
  значение, ротация ключа CLI-командой `ashtik crypto rotate-key`.
- **Метрики** — SQLite WAL, пакетная запись, агрегация при выборке, ретенция 30 дней,
  пропуски передаются как пропуски (NULL), счётчики интерфейсов → скорости по
  фактическому интервалу с защитой от сброса счётчиков.
- **Обновления** — строго последовательная очередь (1 задание на парк), приоритет
  меньшее число = раньше, пауза очереди при ошибке, состояние в SQLite и
  восстановление после перезапуска, «не повторять опасную операцию, если неизвестно,
  была ли она отправлена».
- **WebSocket** — авторизация по cookie, проверка Origin, heartbeat, ограничение
  очереди медленных клиентов, единый серверный кэш метрик (SSH не открывается на
  каждую вкладку).

## Полезные команды

```bash
# dev-запуск с локальными каталогами
ASHTIK_DATA_DIR=/tmp/at/data ASHTIK_SECRETS_DIR=/tmp/at/secrets \
ASHTIK_BACKUPS_DIR=/tmp/at/backups ASHTIK_ADDR=127.0.0.1:18080 \
ASHTIK_ICMP=false /tmp/ashtik serve

# одноразовый setup-токен (если файл потерян)
/tmp/ashtik admin setup-token --data-dir /tmp/at/data

# сброс пароля администратора
/tmp/ashtik admin reset-password --username admin --data-dir /tmp/at/data
```
