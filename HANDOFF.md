# HANDOFF — AshTik Manager

Точка передачи контекста между сессиями разработки. Обновляется по мере продвижения.
Последнее обновление: 2026-11-27 (сессия 6, лабораторный парк RouterOS 7.16).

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
| monitoring (метрики, трафик, health, ICMP/TCP-задержка, поллер, кэш) | готово, health и задержка проверены на железе |
| jobs (персистентная очередь и исполнитель) | готово |
| backups (binary, export, snapshots, diff, restore) | готово, создание и скачивание проверены на трёх устройствах |
| updates (политики, очередь, preflight, установка, RouterBOOT) | готово |
| notifications (центр, SMTP, Telegram, Webhook) | готово |
| server (REST, WebSocket, статика, безопасность) | готово |
| web UI (Vue 3, RU/EN, темы, все страницы) | typecheck + build + 27 тестов чисто |
| Docker / compose / Makefile / .env.example | готово, образ собран и запущен |
| CI (GitHub Actions), release workflow | готово |
| Документация (README, ARCHITECTURE, ROADMAP, SECURITY, CONTRIBUTING, CHANGELOG, docs/) | готово |
| Тесты фронтенда (vitest), интеграционные и WebSocket-тесты | готово |
| Финальная проверка безопасности | готово, см. `docs/security-review.md` |
| SNMP-опрос интерфейсов | проект готов: `docs/snmp-interfaces.md`, код не начат |
| Сценарные тесты из ТЗ | готово, см. `docs/testing.md` (130 тестов Go + 27 vitest) |
| Найденные дефекты | исправлены, см. две таблицы ниже |
| Проверка на физическом MikroTik | частично: лабораторный парк из трёх ROS 7.16 пройден |
| ARM64-образ, публикация | **за владельцем** |

## Проверки, которые уже проходят

```bash
GOFLAGS=-p=2 go test ./...                    # 130 тестов, все пакеты ok
GOFLAGS=-p=2 go test -race ./...              # без гонок
go vet ./...                                  # без замечаний
cd web && npm run typecheck                   # 0 ошибок
cd web && npm run lint                        # без замечаний
cd web && npm run test                        # 27 тестов, 5 файлов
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

## Сессия 6 — исправления по итогам лабораторного парка

Проверено на kit-main, kit-azina и kit-perm (RouterOS 7.16): резервные копии и
`.rsc` создаются и скачиваются, health отдаёт температуру (52/61/64 °C), задержка
пишется (0.1/1.96/52 мс, потери 0), счётчики интерфейсов приходят в гигабайтах
вместе с типом, MAC и MTU. На wap-1-floor (RouterOS 7.24.7) проверен разбор
`contents=` в `/file print detail`: существующий `.rsc` находится по правильному
имени.

| Симптом | Причина | Исправление |
|---|---|---|
| `create text export: command timed out` на area17 (hAP ac lite, mipsbe) | `/export` занимает ~18 с, а общий таймаут команд — 15 с | бэкап и экспорт идут с отдельным таймаутом 3 минуты (`ExecWithTimeout`) |
| `text export file: wait-file: file did not appear` на wap (ROS 7.24), хотя файлы есть | `/file print detail` в 7.24 отдаёт `contents=` с полным текстом `.rsc`; строка `set name=<identity>` из него перезаписывала имя файла, и `FileStat` его не находил | блок `contents=` не парсится, повторяющиеся ключи сохраняют первое значение |
| `binary backup size mismatch: device 73011, downloaded 73014` | `/file print` печатает размер в округлённых единицах (`71.3KiB`), а сравнивался точный размер загрузки | размер из списка используется только для «файл появился и перестал расти»; точная проверка — `Stat()` SFTP после передачи |
| `text export file: wait-file: file did not appear` | `/export file=… show-sensitive=no`; в ROS 7 `show-sensitive` — флаг без значения, команда отклоняется, но роутер пишет ошибку только в свой лог и возвращает 0 | `/export file=<name>` (секреты скрыты по умолчанию) |
| Температура не читается | `/system health print` в 7.16+ — таблица `NAME/VALUE/TYPE`; парсер понимал только `key: value` и сохранял заголовок как датчик | `ParseHealth` для обоих форматов, единица из TYPE |
| `ping_rtt` отсутствует | в контейнере `x/net/icmp` создаёт сокет, но `sendto` падает с `EINVAL` | на Linux ICMP отправляется прямым syscall (unprivileged datagram), при недоступности/блокировке — TCP-рукопожатие с SSH-портом |
| RX/TX в байтах вместо гигабайт | RouterOS печатает числа с пробелами (`rx-byte=262 074 258 592`), парсер брал первое число | склейка групп по три цифры; плюс объединение `print detail` (type/MAC/MTU) и `stats-detail` (счётчики) по имени |
| В подсказке графика «58875 год» | в ECharts время в миллисекундах, `formatDate/formatTime` ждут секунды | `formatChartTimestamp`, тест на единицы |
| Графики «рывками» | `notMerge` пересобирал график на каждом рендере, история не обновлялась между ручными обновлениями | обновление слиянием, стабильные computed-серии, тихая перезагрузка раз в 30 с |
| IPv4/IPv6 наезжают друг на друга | у grid-детей `min-width: auto`, таблицы без контейнера прокрутки | `min-width: 0`, `.table-wrap`, панели адресов на всю ширину |
| Нельзя создать филиал/тег из формы устройства | — | inline-создание в `DeviceForm.vue`, списки перезагружаются событием `meta-changed` |

## Особенности RouterOS, подтверждённые на железе

- `/export show-sensitive` — флаг; `=no` даёт `expected end of command`, ошибка уходит
  только в лог устройства, канал SSH завершается успешно.
- `/file print` печатает округлённые размеры (`71.3KiB`), сравнивать их с длиной
  загрузки нельзя; точный размер — из SFTP.
- Большие целые печатаются с пробелами каждые три цифры; парсер склеивает группы.
- `/interface print detail` — метаданные без счётчиков; `/interface print
  stats-detail` — только счётчики; нужны оба.
- `/system health print` в 7.16+ — таблица `NAME VALUE TYPE`.
- `speed` (скорость линка) в этих выводах отсутствует; её даёт только
  `/interface ethernet monitor`, пока не реализовано.
- Скриптовые ошибки RouterOS не отражаются в коде возврата SSH.

## Следующие шаги (в порядке приоритета)

1. Реализовать SNMP-опрос интерфейсов по `docs/snmp-interfaces.md`: схема и API,
   шифрование community, клиент, ветка в поллере, тесты. Это самая крупная
   незакрытая функциональность.
2. Добавить скорость линка через `/interface ethernet monitor` (сейчас в таблице
   интерфейсов «—»): отдельный опрос и разбор таблицы monitor.
3. Пройти оставшуюся матрицу на оборудовании: restore на лабораторном устройстве,
   обновление RouterOS и RouterBOOT, поведение при обрыве SSH.
4. Собрать и проверить arm64-образ, включить платформу в release workflow.
5. Публикация репозитория и тега v0.1.0-beta.1 — только с разрешения владельца.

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
- **Задержка** — измеряется с хоста AshTik: unprivileged ICMP datagram через
  syscall на Linux, при недоступности ICMP или блокировке echo — TCP-рукопожатие
  с SSH-портом.
- **Интерфейсы** — два представления RouterOS (`print detail` и `stats-detail`)
  сливаются по имени, числа с пробельными разделителями склеиваются.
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
полной матрицы проверок на оборудовании (restore, RouterBOOT, обновление), ARM64 и
публикации — они за владельцем. Остаточные риски перечислены в
`docs/security-review.md`, ограничения — в `ROADMAP.md` и `CHANGELOG.md`.
