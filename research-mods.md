# research-mods.md — план skit до 1.0

> Живой план: правила API, открытые пункты и список закрытых. Отложенное — research-techdebt.md, раскладка
> модулей — research-modules.md. Исследования по закрытым пунктам и прежняя полная версия плана (решения,
> замеры, подробности подшагов) — в архиве `~/code/personal/skit-research/2026-11-26-research/`.

---

## 1. Правила API

Фиксируются в `CONTRIBUTING.md` на этапе B (§2). Правило «функции или интерфейсы» уже там.

### 1.1. `internal/`

- В `internal/` уходит то, что нужно только самому SDK: моки, обёртки, общие хелперы пакетов.
- Каталог `internal/` лежит в ближайшем общем родителе всех потребителей:
  - потребители — один пакет и его подпакеты → `<пакет>/internal/` (`auditlog/internal/mocks`
    видят `auditlog`, `auditbus`, `auditrest`);
  - потребители — несвязанные пакеты верхнего уровня → корневой `internal/` (`internal/httpw`
    для `middleware`, `httplog`, `metrics`).
- Двойники для тестов пользователя — не `internal/`, а тестовый пакет `<имя>test`
  (`translation/translationtest`, `auditlog/audittest`).

### 1.2. Правила add-only

1. **Никогда не удалять и не менять сигнатуру экспортированного.** Только добавлять.
   Устаревшее помечать `// Deprecated: use X instead.` и оставлять навсегда.
2. **`Config` вместо позиционных параметров.** `New(log, db, Config{…})` расширяется без
   слома — новое поле структуры; `New(a, b, c)` — нет. Как выбирать:
   * обязательная зависимость (log, db, conn) — позиционный параметр;
   * настройка, которую задают вызывающие: обязательное значение, значение из env/флагов с
     дефолтом (`cmp.Or`) — поле `Config`;
   * необязательная зависимость (nil = дефолт: `TracerProvider`, `Metrics`) — поле `Config`,
     если он у конструктора есть, иначе опция (`queue.WithMetrics`);
   * необязательное, что вызывающий собирает для себя (обработчик, стратегия:
     `queue.WithFallback`, `rabbitmq.WithRoutingKey`, `cron.WithOnPanic`), и сборка из
     кусков, где порядок важен и куски повторяются (`server.New(…, WithServer(…),
     WithWorkers())`, `router.New(mids...)`, `dim`) — функциональные опции или вариадик.

   Пустой `Config{}` в месте вызова — признак неверного выбора: такие настройки — опции.
   Мёртвые настройки удаляются, а не переносятся. В бизнес-коде нет низкоуровневых настроек:
   store шаблона — реализация на Postgres без выбора диалекта.

   Имя: `pkg.Config` и `pkg.New`, когда тип в пакете один (Effective Go: `ring.New`; Google
   Style Decisions: Package vs. exported symbol name); в пакете с несколькими конструкторами —
   `<Тип>Config` (`worker.GroupConfig`, `worker.LoopConfig`).
3. **Экспортированные интерфейсы — маленькие и окончательные.** Добавление метода в
   публичный интерфейс — breaking change для всех, кто его реализует (`worker.Runnable` — 3
   метода, `lock.Locker`, `broker.Publisher`).
4. **Структурная совместимость дороже номинальной.** `httpserver`, `grpcserver`,
   `debugsrv`, `cron`, `poller`, `grpcgateway` реализуют `worker.Runnable`, не импортируя
   `worker`. Применять осознанно: пакет реализует интерфейс, не завися от пакета, где он
   объявлен.
5. **Осторожно с публичными структурами.** Добавление поля ломает unkeyed-литералы.
   Структуру, которую заполняет пользователь (`pg.Config`, `broker.Message`), —
   документировать «только keyed» или добавить неэкспортируемое нулевое поле.
6. **Не экспортировать чужие типы в сигнатурах, если можно иначе:** мажор чужого модуля
   станет нашим мажором. `dbx.DB`, `dbx.Tx`, `dbx.Querier` убрали sqlx из сигнатур
   транзакций (п. 9); `DB` встраивает `*sqlx.DB`, `Querier` — `sqlx.ExtContext`: решить до v1
   (research-techdebt.md, «dbx»). Допустимые в API v1 сторонние типы — research-modules.md §8.

### 1.3. Alias-слой: как переносить пакеты, не ломая пользователей

Go-алиасы типов прозрачны — старое и новое имя это **один и тот же тип**, никакой конверсии и
никаких двух копий:

```go
// oldpkg/oldpkg.go — остаётся навсегда как тонкий фасад
//
// Deprecated: moved to github.com/assanoff/skit/newpkg. This package is a
// compatibility shim and will be kept for the lifetime of v1.
package oldpkg

import "github.com/assanoff/skit/newpkg"

type Thing = newpkg.Thing // alias, не новый тип

func New(n int) Thing { return newpkg.New(n) }
```

Так после 1.0.0 пакеты переносятся, не ломая никого. Алиас работает для типов и через
обёртки для функций; для констант и переменных — `const X = newpkg.X` / `var X = list.X`.

### 1.4. Когда сломать всё-таки придётся: версионирование на уровне пакета

Прежде чем уводить skit в `/v2`, есть более дешёвый ход — новый **пакет** внутри того же
модуля, как `math/rand/v2` в stdlib:

```
rest/          v1 API — живёт вечно
restv2/        новый API
rest/adapt/    адаптеры restv2.HandlerFunc ↔ rest.HandlerFunc
```

Пользователи мигрируют по пакетам, обе версии сосуществуют в одном бинаре, адаптеры между
ними пишутся (оба пакета в одном модуле — нет «двух копий типа»). Имя без слэша — `restv2`, а
не `rest/v2`: путь с `/vN` резолвер модулей трактует как мажорный суффикс модуля. `skit/v2` —
последнее средство, для полной смены философии.

### 1.5. CI-гейт

- `gorelease` на v1+ падает на несовместимых изменениях (`RELEASING.md`).
- Каждое новое экспортированное имя — с doc-комментарием: `godoclint` (`require-doc`) в
  `make check`.
- Отчёт `apidiff` в PR — этап B.

### 1.6. Соглашения пакетов SDK

- **Тестовые хелперы** — пакет `<имя>test` (как `httptest`), зависимость отдаётся в типах
  skit. Форма:

  ```go
  func NewPostgres(ctx context.Context, tb testing.TB, cfg Config) *Postgres // t.Cleanup
  func StartPostgres(ctx context.Context, cfg Config) (*Postgres, error)    // для TestMain
  func (p *Postgres) Close(ctx context.Context) error
  ```
- **Примеры** — `example_test.go` рядом с кодом, `package <имя>_test`, имена по конвенции
  `go test` (`Example`, `ExampleNew`, `ExampleScheduler_Add`):
  - без инфраструктуры и на хранилищах в памяти — с `// Output:`;
  - с Postgres, брокерами, ClickHouse и для хелперов на `*testing.T` — без `// Output:`
    (компилируются, не запускаются);
  - сценарии из нескольких пакетов — `examples/<сценарий>/`: `main.go` и `README.md`.
- **Метрики:**
  - у конструктора с метриками — поле `Metrics prometheus.Registerer` в `Config` (nil —
    метрики выключены); у `queue.Workers` — опция `WithMetrics`, у HTTP-сервера — обёртка
    `m.Middleware()`;
  - наборы collectors не экспортируются, пакет строит их сам и регистрирует через
    `internal/prom.MustRegister` (register-or-get);
  - имена SDK — `skit_<подсистема>_<имя>_<единица>`, бизнес — `<сервис>_<подсистема>_…`;
    время — в секундах, счётчики — `_total`; бакеты — по semconv (HTTP, gRPC, брокер,
    очередь, воркеры, cron: `.005 … 10`; БД: `.001 … 10`); длительность — с exemplar
    `trace_id`, если спан сэмплирован;
  - лейблы — только из закрытых наборов (метод HTTP или `_OTHER`, шаблон маршрута, код
    ответа, имена из кода и конфига); id, email и тексты ошибок в лейблы не попадают.
- **Правила проекта в скриптах:** `scripts/lint-rules.sh` — без `else` и однострочная функция
  не длиннее 80 колонок (копия в шаблоне `full` совпадает байт в байт, тест
  `TestLintRulesScriptMatchesSDK`); `scripts/lint-docs.sh` — `doc.go` в каждом пакете.

---

## 2. План

### Этап A — открытые пункты

34. **Раскладка модулей** (research-modules.md, исследование 2026-11-05…07).
    - Один модуль (решено 2026-11-07).
    - Контейнеры тестов (`dbtest`, `brokertest`, тест `chx`) — через команду `docker`;
      testcontainers уходит из go.mod, даже из тестов: 130 → 92 строки, проверено на
      копии.
    - Политика минимальных версий зависимостей.
    - `chx` остаётся.
    - Открыт Q2 — `provider/sentry`.
    - Подшаги 34.1–34.5 — research-modules.md §9.
35. **Расширяемость: что пользователь может подменить** (research-extensibility.md, начат
    2026-12-16).
    - Брокер, ошибки, база, `auditlog`, опции серверов, лишние зависимости.
    - Пункты 35.1–35.10 разбираем по одному; те, что ломают API, — до этапа B.
    - Сделан 35.1: обработчик `broker` возвращает `error`, повторы без лимита, dead-letter функцией.
    - Сделан 35.2: TLS для Kafka и RabbitMQ, логин Kafka (PLAIN, SCRAM), vhost RabbitMQ.
    - Сделан 35.3: `errs.Policy` — одни правила ошибок для REST и gRPC, текст 5xx скрыт по умолчанию.
    - Сделан 35.4: `db.Join` — `dbx` входит в транзакцию пула, которую открыл не он.

### Этап B — заморозка API (перед 1.0.0)

Отложен (2026-11-05): разработка активная — сначала новые пакеты и решение о модулях. Перед
ним — список «До 1.0.0» в research-techdebt.md.

1. Зафиксировать правила §1 в `CONTRIBUTING.md`.
2. `apidiff`-отчёт в PR.
3. Записать политику совместимости в `README.md`: что гарантируем, что нет, что
   помечено experimental (вместе с research-modules.md §8 п. 8).

---

## 3. Закрытые пункты

Подробности подшагов и решений — в прежней версии плана в архиве; «исследование» — файл там же.

| п. | что | сделано | исследование |
|---:|---|---|---|
| 0 | Линтер и проверки, `make check` | 2026-10-11 | — |
| 1 | Логгер на `*slog.Logger`, корреляция с трейсом | 2026-10-17 | research-otel |
| 2 | `otel` → `otel`, `otel/setup`, `otel/otlp`; сэмплер; серверные спаны | 2026-10-17 | research-otel, research-pod-split |
| 3 | `validate` + `errs.FieldErrors` | 2026-10-20 | — |
| 4 | `provider` по подпакетам | 2026-10-20 | — |
| 5 | `query` → `rest` | 2026-10-20 | — |
| 6 | `auditlog/auditpg` и `translation/translationpg` | 2026-10-20 | — |
| 7 | `dbtest` на `testing.TB`, вариант для `TestMain` | 2026-10-20 | — |
| 8 | `doc.go` и `Example*` во всех пакетах, `examples/` | 2026-11-04 | — |
| 9 | Транзакции в store, слой `dbx` | 2026-10-31 | research-dbx |
| 10 | `chx`, `poller` до продакшн-уровня | 2026-10-20 | — |
| 11 | Сэмплер — в п. 2 | 2026-10-17 | research-otel |
| 12 | `Config` у конструкторов с настройками | 2026-10-18 | — |
| 13 | `internal/` и тестовые пакеты | 2026-10-20 | — |
| 14 | Метрики: одно окно `metrics.New()` | 2026-10-18 | research-otel |
| 15 | Идемпотентность, пакет `dedup` | 2026-11-01 | research-idempotency |
| 16 | Трейсинг пакетов SDK | 2026-10-18 | research-otel |
| 17 | Справочник коллектора и стенд | 2026-10-18 | research-otel |
| 18 | Пакет `buildinfo` | 2026-11-03 | — |
| 19 | Необязательные зависимости по пустому ключу | 2026-10-20 | — |
| 20 | Ключ события выводит транспорт | 2026-10-29 | research-outbox |
| 21 | `outbox` поверх `queue` | 2026-11-01 | research-outbox |
| 22 | Консьюмеры в адаптерах, `broker.Envelope` | 2026-11-01 | research-outbox |
| 23 | Хелперы схемы — `internal/pgschema` | 2026-11-01 | research-dbx |
| 24 | outbox и адаптеры брокера: исправления | 2026-10-28 | research-outbox |
| 25 | `dbx`: исправления без смены API | 2026-10-27 | research-dbx |
| 26 | `httpclient`: один ключ идемпотентности на все попытки | 2026-11-02 | — |
| 27 | Шаблон `skit add cron --lock` | 2026-11-02 | — |
| 28 | `mid.ETag` и `rest.NoResponse` | 2026-11-02 | — |
| 29 | Функции вместо интерфейсов | 2026-11-02 | research-funcs |
| 30 | `encoding/json/v2` | 2026-11-05 | — |
| 31 | Пакет `partition` | 2026-11-05 | research-partition |
| 32 | Пакет `settings` | 2026-11-05 | research-settings |
| 33 | Метод QUERY: CURL и CORS | 2026-11-05 | — |
