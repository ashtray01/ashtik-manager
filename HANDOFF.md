# HANDOFF — AshTik Manager

Точка передачи контекста между сессиями разработки. Обновляется по мере продвижения.
Последнее обновление: 2026-11-26 (сессия 5, продолжение после OOM).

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
| web UI (Vue 3, RU/EN, темы, все страницы) | typecheck + build + 19 тестов чисто |
| Docker / compose / Makefile / .env.example | готово, образ собран и запущен |
| CI (GitHub Actions), release workflow | готово |
| Документация (README, ARCHITECTURE, ROADMAP, SECURITY, CONTRIBUTING, CHANGELOG, docs/) | готово |
| Тесты фронтенда (vitest), интеграционные и WebSocket-тесты | готово |
| Финальная проверка безопасности | готово, см. `docs/security-review.md` |
| Сценарные тесты из ТЗ | готово, см. `docs/testing.md` (119 тестов Go + 19 vitest) |
| Найденные тестами дефекты | исправлены (result бэкапа, счётчики неисправных интерфейсов, HMAC webhook) |
| Проверка на физическом MikroTik, ARM64, публикация | **за владельцем** |

## Проверки, которые уже проходят

```bash
GOFLAGS=-p=2 go test ./...                    # 12 пакетов ok
GOFLAGS=-p=2 go test -race ./...              # без гонок
cd web && npm run typecheck                   # 0 ошибок
cd web && npm run test                        # 19 тестов, 3 файла
cd web && npm run build                       # dist в webassets/dist
make vulncheck                                # No vulnerabilities found
make secrets                                  # секретов нет
```

Ручной smoke-тест (выполнен): `/healthz` 200, `/api/setup/status` → required,
`POST /api/setup` с одноразовым токеном → 201 + сессия, повторный setup → 409,
`/api/dashboard` 200, POST без CSRF → 403, без cookie → 401, неверный пароль → 401,
WS без cookie → 401, SPA и deep-link отдаются, `/etc/passwd` через `--path-as-is` → 404.

## Ограничения окружения (важно)

- Хост рассчитан на 4 ГБ RAM, ранее OOM-killer убивал сборку. Использовать
  `GOFLAGS=-p=2` (или `-p=1`) и `NODE_OPTIONS=--max-old-space-size=2560`.
  Не запускать `go test ./...` и `npm run build` одновременно.
  `govulncheck` в source-режиме не помещается в память — использовать
  `make vulncheck` (binary-режим).
- Node/npm/Go ставятся локально в контейнер разработки, в репозитории их нет.
- Docker доступен, образ собирается (`make docker`).

## Найдено тестами и исправлено

Дефекты, которые прошли бы в релиз без сценарных тестов:

| Симптом | Причина | Исправление |
|---|---|---|
| Успешный бэкап не виден в занятом месте, в политике хранения и на дашборде | `insertBackup` пишет колонку `result` явно, поэтому DEFAULT 'success' не применялся и записывалась пустая строка | выставляется `result.Result = "success"` |
| Интерфейс без счётчиков обнуляет список интерфейсов за опрос | `nil` попадал в NOT NULL колонки, транзакция откатывалась | `intOrZero` для счётчиков |
| Webhook из интерфейса уходит без подписи | UI сохранял `secret`, подписывающий код читает `hmac_secret` | UI пишет `hmac_secret`, валидатор переносит старый `secret` |

## Следующие шаги (в порядке приоритета)

1. Прогнать приложение на реальном MikroTik RouterOS 7 в порядке возрастания
   риска: проверка host key → информация об устройстве → метрики интерфейсов →
   проверка обновлений → backup и скачивание → RouterBOOT → restore → reboot.
   Расхождения парсеров фиксировать в `docs/routeros-notes.md` и в фикстурах.
2. Проверить образ на arm64 и включить платформу в release workflow.
3. Дополнить фикстуры результатами с реального оборудования.
4. Публикация репозитория и тега v0.1.0-beta.1 — только с разрешения владельца.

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
# dev-запуск с локальными каталогами (конфигурация только через env)
ASHTIK_DATA_DIR=/tmp/at/data ASHTIK_SECRETS_DIR=/tmp/at/secrets \
ASHTIK_BACKUPS_DIR=/tmp/at/backups ASHTIK_ADDR=127.0.0.1:18080 \
ASHTIK_ICMP=false ./bin/ashtik serve

# одноразовый setup-токен (если файл потерян)
ASHTIK_DATA_DIR=/tmp/at/data ./bin/ashtik admin setup-token

# сброс пароля администратора (пароль спросят на терминале)
ASHTIK_DATA_DIR=/tmp/at/data ./bin/ashtik admin reset-password --username admin

# бэкап живой SQLite (корректно учитывает WAL)
ASHTIK_DATA_DIR=/tmp/at/data ./bin/ashtik db backup --out /tmp/at/ashtik.db

# плановая ротация мастер-ключа (файл с новым 32-байтным ключом)
ASHTIK_DATA_DIR=/tmp/at/data ASHTIK_SECRETS_DIR=/tmp/at/secrets \
  ./bin/ashtik crypto rotate-key --new-key-file /tmp/new-master.key

# контейнер
make docker && docker compose up -d && docker compose logs -f
```

## Definition of done для beta

Все пункты из раздела «Критерии готовности» ТЗ закрыты кодом и тестами, кроме
проверки на физическом оборудовании и публикации — они за владельцем.
Остаточные риски перечислены в `docs/security-review.md`, ограничения — в
`ROADMAP.md` и `CHANGELOG.md`.
