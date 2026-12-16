# research-techdebt.md — отложенное

> Всё, что решили не делать сразу: находки go-audit, go-style, /simplify и гайда spf13 `go`; отложенные части
> сделанных пунктов плана; открытые пункты исследований `dbx`, брокера, раскладки по подам и OpenTelemetry.
> Здесь — где, что и почему отложено; разбираем отдельно. У находки гайда — ссылка на его пункт; ссылки на spf13
> закреплены на коммите `9ac6eca`. Отчёты — `~/.go-style/reports/github.com/assanoff/skit/`.
> «П. N» — пункт плана research-mods.md (закрытые — его §3). Исследования, на которые ссылаются записи
> (research-otel, -dbx, -outbox, -pod-split, -funcs, -idempotency, -partition, -settings), и прежняя полная версия
> плана — в архиве `~/code/personal/skit-research/2026-11-26-research/`.

## До 1.0.0

Записи ниже, которые после v1 не сделать без поломки. Разобрать перед этапом B.

- **Меняют API:**
  - имя пакета `otel/setup` (вариант — `otelsetup`);
  - `Get`-префиксы: `rest.GetWriter`, `translation.Translatable.GetTranslationKey`,
    `translation.Store.GetTranslations`/`GetTranslationsBatch`;
  - `rest.JSON` и `rest.JSONStatus` возвращают интерфейс;
  - нулевое значение паникует: `queue.Mux`, `queue.Registry`, `eventbus`, `rest/router`;
  - `ForceFlush` у `setup.Telemetry` или иной путь для тестов;
  - типы sqlx в контракте `dbx` (раздел «dbx»).
- **Умолчания и безопасность:**
  - HTTP-серверы без `ReadTimeout` и `WriteTimeout` по умолчанию;
  - ответ 401 раскрывает причину отказа токена;
  - `client.address` из `X-Forwarded-For` без списка доверенных прокси.

## Конвенции проекта против guide

Это правила, которые проект выбрал сам. Пересматривать их — одним решением на весь репозиторий, не по месту.

| находка | инструмент, правило | где | почему отложено |
|---|---|---|---|
| assertion library в тестах | go-style `use-package-testing` (must) | все `_test.go` | проект пишет тесты на `matryer/is` |
| `is := is.New(t)` затеняет пакет | go-style `shadowing/std-package-vars` | все `_test.go` | так принято с `matryer/is` |
| `map[K]V{}` вместо `make` | go-style uber `initializing-maps` | тесты `logger`, `otel/setup` (в том числе `gauged` в `metrics_test.go`); `grpcserver/trace.go` | литерал короче, `make` без размера ничего не даёт |
| пробелы в именах подтестов | go-style `subtest-names` | `otel/otlp`, `otel/setup` | имена читаются в отчёте `go test` |
| непроверенное приведение типа в тестах | go-style effective [Interface conversions][effective-conversions], `forcetypeassert` | `metrics/http_test.go` (`durations`) | golangci проекта не применяет `forcetypeassert` к тестам: паника в тесте — уже провал теста. Здесь `HistogramVec` всегда отдаёт гистограмму, проверка не сработала бы никогда |
| длина строки больше 99 символов | go-style uber `line-length` | `grpcgateway/trace_test.go`, `httpclient/trace_test.go` и др. | противоречит Google (лимита нет; сигнатура функции — в одну строку, `funcfmt`): не исправлять. Своё правило проекта — только однострочные функции ≤ 80 |
| protobuf-импорты не отдельной группой | go-style `import-grouping` | `grpcserver/trace_test.go` и др. | в проекте такой группы нет; менять — вместе с конфигом goimports |
| инициализаторы `deps` — глобальные переменные | go-style `globals-forms` | `internal/app/deps/*` в шаблоне, skit-x, vertical | паттерн `[]app.Initializer`; данные, а не состояние |
| `Config` вместо функциональных опций | spf13 [Functional Options][spf13-options] | 27 конструкторов (`httplog`, `httpclient`, `auth`, `httpserver` и др.); из п. 12 — `worker.GroupConfig`, `worker.PoolConfig`, `cron.Config`, `i18n.Config` | правило research-mods §1.2 п. 2: в `Config` — то, что задают вызывающие; опции — для необязательного, что клиент собирает сам. Гайд говорит о «many optional parameters», здесь поле одно-два, и его задают все |
| раскладка сгенерированного сервиса: `core/<x>`, `core/<x>/<x>db`, `api/<x>`, `internal/app/<вид>/<имя>` | spf13 [Package Organization][spf13-flat], [Domain Packages][spf13-domain], [`internal/`][spf13-internal] | `cmd/skit/add.go`, `templates/full` | раскладка шаблонов — решение проекта (handler convention); пересматривать целиком, не по месту |
| go-cmp вместо `DeepEqual` | spf13 [`cmp` over DeepEqual][spf13-cmpdiff] | `auditlog/compact_*_test.go`, `dbx/jsonslice_test.go` (`reflect.DeepEqual` ×5) | проект на `matryer/is`; эти пять `DeepEqual` перевести на `is.Equal` или `slices.Equal` |
| моки через moq | spf13 [Testing Patterns][spf13-testing] | `auditlog/internal/mocks`, `auth/internal/mocks`; `//go:generate moq` в шаблоне `core.go.tmpl` | моки — на moq, там, где тесту нужна подмена интерфейса (решено 2026-11-04); хранилище в памяти — как `translationtest.Store`, `audittest.Store` |
| провайдеры `dim` паникуют | spf13 [Errors are Values][spf13-errvalues] | `dim/dim.go`, `dim/resource.go`; `internal/prom.MustRegister` | `Provider[T]` возвращает `T`: ошибка инициализации — паника по дизайну `dim`. `prom.MustRegister` паникует на конфликте имён метрик, как `prometheus.MustRegister`: срабатывает при сборке сервиса, до `app.Run` |
| маршрутизатор на `routegroup` | spf13 [Middleware Is Just a Function][spf13-middleware] | `rest/router` | двухслойные middleware (`Use`/`UseApp`) на `routegroup` — решение проекта |
| инструменты через `go run pkg@version` | spf13 [Tool Dependencies][spf13-tools] | `Makefile`; строки `//go:generate` moq в `auditlog`, `auth` | гейты закреплены в `Makefile`, moq — версией `v0.8.1`; ставить нечего |
| функции `dbx` принимают соединение | spf13 [Domain Object as Entry Point][spf13-entry] | `dbx/*.go` | конвенция pg-store и «tx не в контексте»: соединение или tx передаётся явно. Логгер есть только у `WithinTran` (п. 9) |
| интерфейсы рядом с реализацией | spf13 [Interfaces are Discovered][spf13-ifdiscover], [Define Interfaces Where They Are Used][spf13-ifwhere] | `broker.Publisher`, `auditlog.Recorder`, `lock.Locker` | контракты SDK (research-mods §1.2 п. 3) |
| глобальное состояние: `closer`, `app.InitDeps`, валидатор `errs` | spf13 [Domain Object as Entry Point][spf13-entry] | `closer/closer.go:37`, `app/app.go:31`, `validate/validate.go:13` | сборка через `dim`/`closer`; решить вместе с глобальным `slog` (раздел «Решения по коду») |
| value-ресивер у обёрток | go-audit gostyle `recvtype` | обёртки `slog.Handler` (`otel/setup/diag.go`, тестовые), `setup.suppressible`, `httpclient.spanAttrs`, `httpclient.recordingTransport`, `kafka_test.countHandler`, тестовые сервисы `echo` и `outcomes` в `grpcserver`, тестовые `failing` и `timeoutError` в `httpclient`, `queue.kindMetrics` (три интерфейсных поля, лежит в `route` по значению) | обёртка из одного-двух полей копируется дёшево; `slog` и `sdktrace` так и делают; тестовый двойник — пустая или крошечная структура |

## Ограничения инструментов

| находка | инструмент | где | почему отложено |
|---|---|---|---|
| возможный nil после `is.NoErr` и `is.Equal` | go-audit nilaway | тесты `otel/setup`, `otel/otlp`, `logger`, `middleware`, `grpcserver`, `queue` (`claimed[0]` после проверки длины) и др. | nilaway не знает, что `is.NoErr` и `is.Equal` останавливают тест |
| `_ = tel.Shutdown()` и `_ = Handle(...)` | go-audit gostyle `handlerrors` | тесты `otel/setup`, `otel/otlp`, `logger`, `middleware`, `grpcserver`, `dbx` (`_ = db.Close()`), `httpclient` (`_ = resp.Body.Close()`) | очистка после теста или ожидаемая ошибка недоступного коллектора |
| ctx не первым параметром | go-audit gostyle `contexts`, revive | `grpcserver/trace_test.go` (`ping`), `grpcserver/metrics_test.go` (обработчик в `outcome`) | сигнатуру задаёт `grpc.MethodDesc.Handler`; `ping` помечен nolint, литерал функции revive не проверяет |
| `context.Background()` в `t.Cleanup` | go-style `contexts/tests` | `grpcserver/trace_test.go` | к очистке `t.Context()` уже отменён |
| `panic` в тестах восстановления паники | go-audit gostyle `dontpanic` | `cron/cron_test.go`, `logger/logger_test.go`, `metrics/http_test.go`, `grpcserver/metrics_test.go`, `rest/mid/metrics_test.go`, `worker/loop_test.go`, `broker/internal/consume` | тест проверяет `recover` или подсчёт паники, поэтому обязан паниковать |
| повтор имени пакета в `cron.WithOnPanic` | go-audit gostyle `repetition` | `cron/cron.go` | эвристика нашла «on» внутри «cron»; повтора нет |
| `resp.StatusCode` без проверки на nil | go-audit nilaway | `httpclient/metrics.go` (`outcome`) | по контракту `http.RoundTripper` при `err == nil` ответ не nil; nilaway контрактов интерфейсов не знает |
| функция `get` в тесте | go-audit gostyle `getters` | `httpclient/metrics_test.go` | она шлёт HTTP GET — исключение, которое правило само называет; эвристика смотрит только на префикс |
| текст `t.Errorf` с заглавной буквы | go-audit gostyle `errorstrings` | `auditlog/auditbus/auditbus_test.go` | эвристика приняла сообщение теста за строку ошибки. Сообщение начинается с имени функции, как требует Google [Identify the function][google-identify] |
| интерфейс `statsReader` не по имени метода | go-audit gostyle `ifacenames` ([Interface names][effective-ifacenames]) | `queue/backlog.go` | имя уже существительное на `-er` (Stats + Reader); правило допускает «similar modification», `Statser` читается хуже. Эвристика ждёт имя метода с `-er` |
| gosec не запускается | go-audit gosec | — | «cannot read go1.27.2 packages: update gosec»; обновить gosec |

## Решения по коду, к которым вернуться

| находка | инструмент, правило | где | что сделать |
|---|---|---|---|
| имя пакета `setup` неинформативно | go-style `package-names/uninformative` | `otel/setup` | на месте вызова не видно, что это OTel; вариант — `otelsetup`. Решить до 1.0.0 |
| ошибка и логируется, и возвращается | go-style; spf13 [Structured Logging][spf13-slog] | `eventbus`, `closer`, `dim`, `worker` (19 мест; `dbx` уходит из списка с запросным слоем без логгера, п. 9 research-mods) | было до T2, разобрать по пакетам |
| глобальный `slog` | go-style; spf13 [Structured Logging][spf13-slog] | `closer`, `dim` (18 мест) | исключены из sloglint: логгера в параметрах нет. Решить вместе с глобальным состоянием `closer` и `dim` (раздел «Конвенции») |
| `context.Background()` в инициализаторе | go-style `contexts/background` | `initTelemetry` (шаблон, skit-x, vertical) | у `app.Initializer` нет ctx: `func(*D) (dim.CleanupFunc, error)`. Решить вместе с глобальным `slog` |
| много параметров функции | go-style `funcargs` | функции T2, отчёт `20261017-150452-style-all` | сгруппировать в структуру, если параметров станет больше |
| тестовый gRPC-сервис `echo`/`ping` продублирован | — | `grpcserver/trace_test.go`, `grpcgateway/trace_test.go` | вынести в `grpctest` (расширение API пакета), если понадобится третьему пакету. Там же `dial` из `grpcserver/trace_test.go` повторяет `grpctest.New`: нужен параметр логгера в `grpctest` |
| `error.type` ставится только на REST-спан | /simplify | `grpcserver/interceptors.go` (`errorMapUnary`, `errorMapStream`) | otelgrpc пишет `error.type` только в метрики. Вызвать `otel.SetError` там, где `*errs.Error` становится статусом, для серверных кодов — как `rest/mid.Errors` |
| `Test_Advert` vertical падает без `-short` | `go test ./tests`; п. 30.3 (2026-11-05) | `vertical/service/tests/harness_test.go:33`, `advert_test.go:35` | `startup` вызывает `t.Setenv("OTEL_TRACES_EXPORTER", …)`, а тест уже `t.Parallel()` (с `c576b90`, T3) — паника `testing`; `make test` с `-short` это скрывает. Без `t.Parallel()` все 6 подтестов проходят. Убрать `t.Parallel()` или `Setenv` (шаблон `rest-test` его не делает) |
| `partition`: базовая версия | п. 31 research-mods (2026-11-05) | `partition` | по запросу: таймзона границ кроме UTC; периоды неделя и год; диапазоны по числовому id; `DETACH` без `DROP` (архив); проверка перед удалением (например, нет неотправленных событий); `DETACH CONCURRENTLY`; своя метрика `skit_partition_until_timestamp_seconds` |
| `settings`: базовая версия | п. 32 research-mods (2026-11-05) | `settings` | по запросу: версия документа и `ErrConflict` при одновременной правке (сейчас побеждает последний `Save`); мгновенная доставка изменения на реплики (`LISTEN/NOTIFY`); `Save` в транзакции вызывающего; метрики перечитываний — у `poller` их нет, алерта «настройки давно не перечитывались» тоже; настройки на пользователя или тенанта (много ключей — загрузочный кеш, а не `poller`) |
| метод QUERY (RFC 10008) | п. 33 research-mods (2026-11-05) | `middleware/cors.go`, `middleware/trace.go`, skit-x | по поводу: Go с `http.MethodQuery` — заменить им `methodQuery` в `middleware/cors.go`; otelhttp перестанет сводить QUERY к `_OTHER` — добавить QUERY в `middleware.Method` (в semconv v1.39–v1.43 QUERY — `development`; список методов otelhttp v0.72 жёсткий, `OTEL_INSTRUMENTATION_HTTP_KNOWN_METHODS` не читает, задачи в contrib нет; перезаписывать атрибут спана otelhttp из `Trace` не стали: сэмплер видит `_OTHER`, `method_original` остаётся равным методу); swag примет QUERY (v2.0.0-rc6 отвечает `invalid method`) — QUERY-поиск виджетов в skit-x. При первом QUERY-клиенте на Go 1.27: транспорт сам не повторяет QUERY после обрыва соединения без `Idempotency-Key` (`httpclient.Config.IdempotencyHeader`), редирект 301/302 превращает его в GET без тела; Go 1.28 исправляет оба (issue 81671 и 80488) |
| `gen-check` не проверяет end-to-end тесты sample | п. 30.2 research-mods (2026-11-05) | `scripts/gen-check.sh` | `add rest` печатает миграцию таблицы и разводку маршрутов (вставляются руками), скрипт выбрасывает вывод и гоняет `make check` с `-short`. Без них `Test_<Entity>` падают: нет таблицы, затем 404 на `list-200`. Вставлять напечатанное в sample и гонять `tests/` с docker — или признать проверку ручной |
| `TestPGClaimAndRelease` нестабилен под нагрузкой | интеграционные тесты, п. 30.1 research-mods (2026-11-05) | `queue/pgqueue_test.go` | задачи ставятся с `Delay` 30/20/10 мс подряд, `run_at` — от часов Go: если между двумя `Schedule` проходит больше 10 мс (параллельно шли тесты Kafka и RabbitMQ), порядок `[1 3 2]`. Отдельно и пакетом проходит. Развести задержки шире (секунды) или ставить `run_at` явно |
| логгер с `WithGroup` пересобирает каждую запись | /simplify | `logger/tracehandler.go` | около 10 аллокаций на запись даже без спана. Держать готовый `next.WithGroup(..).WithAttrs(..)` и сворачивать группы только при валидном span context. Сам SDK `WithGroup` не вызывает |
| otelhttp считает метрики для noop-провайдера | /simplify | `middleware/trace.go`, `httpclient/trace.go` | otelhttp v0.72 на каждый запрос строит атрибуты метрик (4 аллокации, ~0,9 КБ) без проверки `Enabled`, опции отключить нет. Проверить при обновлении otelhttp |
| ресивер `q` у `queue.PG` | go-audit gostyle `recvnames` ([Receiver names][google-recvnames]) | `queue/pgqueue.go` (8 методов, новый — `Stats`) | `q` (queue) не сокращение `PG`; переименовать разом во всём файле (`pg` или `p`), не по одному методу |
| `ToValidUTF8` в `target_info` без теста и без комментария | go-style [maintainability/tests][google-maintainability], [clarity-rationale][google-rationale] | `otel/setup/metrics.go:33` (`targetLabels`) | только он спасает старт от паники: `k=%FF` в `OTEL_RESOURCE_ATTRIBUTES` даёт невалидный UTF-8, Prometheus такое значение метки отвергает, `MustRegister` паникует. Тест: `"\xff"` → `"\uFFFD"`; комментарий с этой причиной |
| инвариант непустого ключа в `labelName` не записан | go-style [clarity-purpose][google-purpose] | `otel/setup/metrics.go:54` | `name[0]` паникует на пустом ключе; пустых не бывает — Resource отбрасывает невалидные атрибуты. Сказать это в документации |
| нули `skit_otel_exported_spans_total` и его отсутствие без экспортёра не проверены | go-style [maintainability/tests][google-maintainability] | `otel/setup/metrics_test.go` (`TestExportedSpans`) | сравнение до первого спана (обе серии по 0) и тест `Metrics` без `Exporter` — серии нет |
| пустой литерал вместо `make` с известным размером | go-style uber [initializing-maps][uber-maps] | `otel/setup/metrics.go:30` (`targetLabels`) | `make(prometheus.Labels, res.Len())`: число атрибутов известно заранее. revive не видит литерал через именованный тип `prometheus.Labels` |
| `errExport` между типом и его методами | go-style uber [function-grouping-and-ordering][uber-grouping] | `otel/setup/metrics_test.go:95` | перенести наверх файла |
| нет `db.query.summary`, спан назван именем базы | — | `dbx/pg/trace.go` | базовая версия 6.4. Хелперы запросов п. 9 — без аргумента `name` (2026-10-31): `QueryTracer` pgx видит только ctx и текст запроса. Summary — разбором (`SELECT widgets`) внутри трейсера с кешем по тексту запроса, ограниченным по размеру; сигнатуры не меняются |
| списки `IN` и `VALUES` в `db.query.text` не свёрнуты | — | `dbx/pg/trace.go` | `BulkInsert` и `In` с разной длиной дают разные тексты. Свернуть `($1, $2, …)` вместе с summary |
| текст запроса без аргументов пишется как есть | semconv `db.query.text` | `dbx/pg/trace.go` | в таком тексте могут быть вклеенные литералы; semconv просит их санитизировать. Сейчас правило в `dbx/doc.go`: значения — аргументами |
| нет спана открытия соединения | — | `dbx/pg/trace.go` | `pgx.ConnectTracer` (`TraceConnectStart`/`TraceConnectEnd`, ~20 строк). pgx вызывает его и через database/sql (`stdlib` → `pgx.ConnectConfig`), спан попадает в трейс запроса, которому понадобилось новое соединение. Видно, как часто пул открывает соединения (дефект пула, research-dbx.md §8 п. 2). На шлифовке `dbx` |
| e2e skit-x на провайдере без `otel/setup` | — | `skit-x/internal/tests/widget_outbox_e2e_test.go` | сэмплер не знает `Suppress`: запросы тиков очереди событий тоже пишутся спанами. Проверки цепочки это не ломает; подавление проверяют тесты `outbox` и `worker`. Перейти на `setup.New` с экспортёром в памяти |
| `client.address` из `X-Forwarded-For` без списка доверенных прокси | — | `httplog/middleware.go` (`clientIP`), `middleware.Trace` (otelhttp) | клиент может подставить любой адрес в заголовок. Нужен список доверенных прокси, общий для access-лога и спана; сделать на шлифовке `httplog` и `middleware` |
| профиль `observability` только в skit-x | — | `cmd/skit/templates/full/docker-compose.yml.tmpl` | базовая версия T7: стенд обкатывается на skit-x. Перенести профиль в шаблон на шлифовке, вместе с `gen-check` |
| Sentry ничего не получает | — | `provider/sentry` (пример инициализатора в `doc.go`) | базовая версия п. 4: инициализатор поднимает SDK и сбрасывает буфер при остановке, но ошибки туда не отправляются. Записи уровня ERROR — через хук `logger.Config.Events` (его подсказывает `buildLogger` шаблона), паники — из recover; сделать на шлифовке |
| на стенде нет логов в Grafana | — | профиль `observability` skit-x | приложение на хосте пишет логи в терминал; лог → трейс — поиском `trace_id` в Jaeger. Loki и переходы лог ↔ трейс в Grafana — на шлифовке |
| циклы `queue` и backlog опрашивают базу на каждой реплике | /simplify; разбор `queue` как общего примитива (2026-10-31) | `queue/workers.go`, `queue/backlog.go` | холостой опрос без отступа: раз в `Poll` на каждую очередь × `Concurrency` × реплики (3 очереди × 1 × 3 реплики при 2 с — 4,5 запроса/с). Отступ уже есть — `worker.LoopConfig.MaxIdleInterval`, `queue.Workers` его не включает; цена — задержка первой задачи после простоя. Backlog — `count(*)` по своей очереди с каждой реплики раз в 30 с |
| опрос вместо LISTEN/NOTIFY | разбор `queue` как общего примитива (2026-10-31) | `queue` | задержка до `Poll` (2 с) и холостые запросы. `NOTIFY` на вставку будит циклы своей очереди, опрос остаётся страховкой. Цена: отдельное соединение под `LISTEN` на процесс (pgbouncer в режиме transaction его не держит), `NOTIFY` на каждую вставку в транзакции производителя — на масштабе заметен. Обсудить, если задержки до `Poll` станет мало |
| логи go-rabbitmq идут в stdlib `log` | /simplify | `broker/rabbitmq/rabbitmq.go` (`Dial`) | мимо `slog` и корреляции. Мост в `slog` — с логгером в `Dial`, когда у него появится работа |
| заголовки события — `map[string]string` от записи до отправки | /simplify | `outbox/envelope.go` | конверт задачи внутренний (п. 21.3) — правка внутри пакета. Неразборный конверт уходит в dead letters (`queue.Permanent`) и пачку не клинит; так и оставить |
| выборка `queue` и ловушка `ORDER BY … LIMIT` (приём watermill) | разбор watermill-sql v4, `SelectQuery` в `pkg/sql/schema_adapter_postgresql.go`; замер «аренда + DELETE пачкой» (2026-10-31) | `queue/pgqueue.go` (`claim`); события — задачи `queue` с п. 21.3 | **Ловушка:** при `ORDER BY … LIMIT` Postgres идёт по индексу в порядке сортировки и отбрасывает строки фильтром после чтения. У watermill выборка шла 185 мс (`Index Scan`, 241 157 строк отброшено фильтром). **Приём watermill:** ту же выборку обернули в подзапрос `SELECT * FROM (…) ORDER BY … LIMIT` — план `Bitmap Heap Scan` с top-N сортировкой, 0,8 мс. Подзапрос у них не раскрывается, потому что внутри `WITH`; простой подзапрос планировщик может раскрыть, и план не изменится — проверять планом. **Таблицу `outbox_events` (до п. 21.4) не задевало:** замер на 864 тыс. `sent` + 200 тыс. `pending` — `status` и `next_attempt_at` в условии индекса, фильтра нет, 126 буферов, 0,36 мс. **`queue` задевает:** арендованные задачи остаются в диапазоне индекса (`done_at IS NULL`, `run_at <= now`), условие аренды `(lease_id IS NULL OR leased_at < :cutoff)` — фильтр. Замер такой схемы: 300 живых аренд в голове индекса — 8,3 мс (общий план 0,8 мс), 50 тыс. — около 30 мс. С п. 21.1 остаток остановленной пачки возвращается `Release`, живых аренд — порядка реплики × пачка. Частичный индекс — только с литералом в условии (`WHERE done_at IS NULL`): с параметром (`status = $1`) общий план уходит в `Seq Scan` и сортировку на диске, 169 мс. **Замер п. 21.2.1 (2026-10-31, Postgres 17, 1 млн задач другой очереди, 200 тыс. готовых событий, 100 тыс. dead):** `Index Scan` по `queue_tasks_ready_idx`, чужая очередь и dead-строки в выборку не попадают; живые аренды в голове — фильтр: 0 — 0,19 мс, 300 — 0,35–0,42 мс, 5 тыс. — 3–4 мс, 50 тыс. — 16–22 мс (общий и частный план — одинаково). Живых аренд — не больше реплики × `Concurrency` × `Batch` (сотни), остаток остановленной пачки возвращается. Приём watermill здесь не помогает: он меняет план на `Bitmap Heap Scan` с сортировкой всех готовых задач очереди, что дороже при длинном хвосте — **не применяем (решено 2026-10-31)**. **Когда вернуться:** если живых аренд станут тысячи (большой `Batch` × `Concurrency` × реплики) — снять план снова; решение принимаем вместе. Заметку не удалять |
| `queue` только на Postgres | разбор InMem и SQLite после п. 21.2.1 (2026-10-31); исследование «аренда + DELETE пачкой» (2026-10-31) | `queue` (хранилище), `dbx/sqlite` | `queue` и `outbox` всегда работали только на Postgres; независимость от СУБД — главное достоинство слоя БД SDK. Схема с арендой переносима: в исследовании аренды она работала на SQLite 3.53 и MySQL 8.4. В SQLite один писатель — `SKIP LOCKED` не нужен, выборка — `UPDATE … WHERE id IN (SELECT … ORDER BY run_at, id LIMIT n) RETURNING`; `RETURNING` (с 3.35), частичные индексы и `ON CONFLICT` по частичному индексу есть; отметка пачки одним запросом — около 0,4 мс против 7–9 мс построчно (modernc, WAL); на `SQLITE_BUSY` после `busy_timeout` отметка может не пройти — строка вернётся по аренде. Цена: второе хранилище за внутренним интерфейсом `queue` (выборка, отметки, возврат, уборщик, backlog, постановка в транзакции `Bind`) и свои тесты, по образцу `dbx/pg` и `dbx/sqlite`. Сделать отдельным пунктом плана |
| нет `InMem` у `queue` | п. 21.2.1 (удалён 2026-10-31) | `queue` | удалён: вторая реализация аренды, повторов и дублей, которую надо держать в согласии с Postgres; вне тестов пакета не использовался; обработчик (`JobFunc`) тестируется как обычная функция, интеграция — на `dbtest`. В транзакции базы `InMem` участвовать не может, так что постановку вместе с бизнес-записью (`Bind`, п. 21.2.2) он не даёт. Вернуться, если понадобится запуск без базы — примеры без инфраструктуры, локальный прогон; тогда — за тем же внутренним интерфейсом хранилища, что и SQLite |
| `queue` удаляет каждую задачу своим `DELETE` | исследование «аренда + DELETE пачкой» (2026-10-31); разбор нагрузки на базу после п. 21.2.1 | `queue/pgqueue.go` (`markDone`), `queue/workers.go` (`consumer`), `worker.Processor` | каждый `DELETE` — свой коммит и сброс WAL: при 10 задачах/с и пачке ~20 — около 632 запросов в минуту на реплику (выборка 30, удаление 600, backlog 2). Удаление пачкой — один `DELETE … WHERE lease_id = :lease AND id = ANY(:done)` в конце пачки: 62 запроса в минуту (−90%), при пачке 100 — 0,02 запроса на задачу против 1,01 (−98%); WAL на задачу почти тот же. Удалять только по id с проверкой аренды: по одной `lease_id` индекса нет — `Seq Scan`, 41,5 мс на 200 тыс. строк против 0,7 мс; индекс на `lease_id` не добавлять — выборка перестанет быть HOT. **Цена:** при падении между обработкой и удалением повторяется вся пачка (до `Batch` задач), а не одна задача; удаление должно пройти до конца аренды (`BatchTimeout` это уже ограничивает); число удалённых строк меньше числа задач — потерянная аренда. `ANY` — только Postgres, хранилищу SQLite — разворачивать `IN`. Нужна отметка пачкой в `worker.Processor` (приёмник с удалением пачки) или своя отметка внутри `queue`. Делать, если запросы отметок станут заметной нагрузкой на базу |
| publish в RabbitMQ без `mandatory` | /simplify | `broker/rabbitmq/publisher.go` | сообщение без совпавшей привязки теряется молча, broker подтверждает. `mandatory` или alternate exchange; до тех пор — абзац «Routing key» в `rabbitmq/doc.go` |
| `n == 0` → «не найдено» ложно срабатывает на MySQL | разбор «не найдено» в `dbx` (2026-10-31) | store: шаблон `rest/db.go.tmpl`, skit-x, vertical | go-sql-driver/mysql по умолчанию считает изменённые строки, а не найденные: `UPDATE` теми же значениями даёт 0 и ложный 404. Пресет MySQL (Q3 research-dbx) ставит `clientFoundRows=true` |
| задача без `Registry` в транзакции | п. 9.3, п. 21.2.2 research-mods (2026-10-31) | `queue/scheduler.go` | `Scheduler.Schedule(ctx, v)` берёт очередь и вид из `Registry`; задача с `Key`, `Delay` или очередью, известной только при вызове, ставится только на пул (`PG.Schedule(ctx, Params)`), в транзакцию домена — нет. Топик события задаёт `outbox.Handler` при сборке, своего топика у события нет. Когда понадобится — `Scheduler` принимает `queue.Params` как есть |
| `dedup` только в памяти и Redis | п. 15 research-mods (2026-11-01) | `dedup` | хранилище Postgres — подпакетом по образцу `auditpg`: схема через `internal/pgschema.Ensure`, ключ — хеш в `uuid`, удаление истёкших — методом, который приложение запускает по расписанию. Когда понадобится сервису без Redis на нескольких репликах |
| дубль `dedup` не ждёт первого | п. 15 research-mods (2026-11-01) | `dedup` (`Do`) | сейчас сразу `ErrInProgress`, решает вызывающий. Ожидание — singleflight в процессе (локальные дубли без запросов к хранилищу) и опрос хранилища для дублей с других реплик; ошибка ctx лидера не должна доставаться ожидающим |
| нет продления аренды `dedup` | п. 15 research-mods (2026-11-01) | `dedup` | `fn` ограничен арендой (`WithLease`). Продление — `extend` в хранилищах и таймер на вызов; делать, если появится работа без верхней границы времени |
| у `dedup` нет метрик | п. 15 research-mods (2026-11-01) | `dedup` | обёрнутые вызовы и так считают свои метрики (HTTP, консьюмеры, `queue`, `cron`). Если понадобится — счётчик по `result` (executed, replayed, failed, not_recorded) с заранее связанными детьми, реестр — опцией |
| фиксированный префикс ключей Redis у `dedup` | п. 15 research-mods (2026-11-01) | `dedup` (Redis) | префикс — `dedup:`, как ключи `lock` без префикса; сервисы на общем Redis разделяет ключ или своя база Redis. Опция префикса — если сервисы начнут делить Redis |
| хранилище памяти `dedup` без предела размера | п. 15 research-mods (2026-11-01) | `dedup` (память) | при TTL 24h растёт с потоком; предел числа записей с вытеснением истёкших — если хранилище памяти пойдёт в прод на одну реплику |
| `dedup` в шаблоне `skit new` | п. 15 research-mods (2026-11-01) | шаблон `full` | после обкатки на skit-x: `Deps.Dedup` и обёртки ручек и консьюмеров |
| клиент получает причину отказа токена | пример `auth`, п. 8.2.2 research-mods (2026-11-03) | `auth/middleware.go`, `auth/restmid.go` (`errs.Wrapf(errs.Unauthenticated, err, "invalid token")`) | на неверный токен — 401 с `detail` вида `invalid token: auth: jwt: token is malformed: …`: клиент узнаёт, чем плох токен (формат, подпись, срок). `MaskInternal` скрывает только 5xx. Клиенту — `invalid token`, причина — в лог сервиса; сделать на шлифовке `auth` |
| закрытый `closer` молча отбрасывает `Add` | пример `app`, п. 8.2.3 research-mods (2026-11-03) | `closer/closer.go` (`add`: при `closed` — `slog.Warn("attempt to add handler after close")` и выход) | после `Close`/`CloseSync` глобальный closer закрыт навсегда: новый `Add` не регистрирует cleanup, ресурс не освобождается, вызывающий об этом не узнаёт (только предупреждение в логе). В тестах `app.Run` и `app.RunCommand` закрывают глобальный closer на весь тестовый бинарник: cleanups последующих `app.InitDeps` теряются. Разобрать |
| `ChangedFields` в случайном порядке, у первой версии — не её поля | примеры `auditlog`/`auditrest`, п. 8.2.5 research-mods (2026-11-03) | `auditlog/auditlog.go` (`QueryDiffAllVersionByModelID`: обход `map` от `compareJSON`; `ver1` собирается из диффа v1→v2) | порядок полей в `/changes` меняется от вызова к вызову, если их у версии несколько; у первой версии в списке только поля, изменённые во второй, со старым значением в `NewValue`. Разобрать: порядок по ключу, что показывать у первой версии |
| у `setup.Telemetry` нет `ForceFlush` | примеры `otel`/`otel/setup`, п. 8.2.6 research-mods (2026-11-04) | `otel/setup/setup.go` (`Telemetry`: `TracerProvider()` отдаёт интерфейс, свои тесты зовут неэкспортируемое `tel.tp.ForceFlush`) | тест, читающий спаны до `Shutdown`, приводит `TracerProvider()` к `*sdktrace.TracerProvider`; `Shutdown` же гасит экспортёр, а `tracetest.InMemoryExporter` при этом забывает спаны (примеры обходят обёрткой `keepSpans`). Разобрать: `ForceFlush` у `Telemetry` или иной путь для тестов |
| `otel.SetError` пишет в статус спана путь функции | пример `otel`, п. 8.2.6 research-mods (2026-11-04) | `otel/tracer.go` (`SetError`: `span.SetStatus(codes.Error, err.Error())`); `errs/errs.go` (`Error.Error()`: `funcName: code: message`) | у `*errs.Error` описание статуса спана — `github.com/…/pkg.Func: not_found: …`: в трейсы уходит путь функции. Разобрать: описание без `funcName` (например `Message`) или как есть |

## Гайд spf13 `go`: что исправить

Прогон 2026-10-18 по всему SDK и по диффу п. 12. Конфликты с решениями проекта — в первой таблице.

| находка | пункт гайда | где | что сделать |
|---|---|---|---|
| **must** · HTTP-серверы без `ReadTimeout` и `WriteTimeout` | [Production Servers: Always Set Timeouts][spf13-timeouts] | `httpserver/httpserver.go:74` (по умолчанию без лимита), `debugsrv/debugsrv.go:56`, шаблоны `main.go.tmpl:42`, `full/internal/app/server/options.go.tmpl:62` | дефолты в `httpserver` (отрицательное значение — выключить, как у других таймаутов) и значения в шаблонах; `WriteTimeout` выбрать с учётом стриминга |
| **must** · горутина без пути остановки | [Never Start a Goroutine Without Knowing How It Stops][spf13-gostop] | `closer/closer.go:54` (`NewWithWait`) | принимать ctx или `signal.NotifyContext` |
| **must** · тесты ждут по настенным часам | [`testing/synctest`][spf13-synctest] | `cron/cron_test.go:34`, `cron/cron_test.go:61` (запас ~200 мс) | `synctest.Test`, как `worker/pool_test.go` |
| **must** · ручной разворот среза | [Standard Library][spf13-stdlib] | `closer/closer.go:103` | `slices.Backward`, как `worker/group.go` |
| should · `context.Background()` вместо `t.Context()` | [Modern `testing` Additions][spf13-testing-modern] | 278 мест (2026-11-26; было 181): `worker/processor_test.go:63`, `auditlog/auditlog_test.go:24`, шаблоны тестов | `t.Context()`; `context.Background()` — только в `t.Cleanup` |
| should · if-дефолты вместо `cmp.Or` | [`cmp` package][spf13-cmp] | 51 место: `dbtest/postgres.go:37`, `broker/rabbitmq/consumer.go:70`, `grpcserver/grpcserver.go:97` | `cmp.Or(cfg.X, defaultX)` — и правило проекта |
| should · `wg.Add`/`Done` и `go func(x T){…}(x)` | [Bounded Concurrency][spf13-bounded] | 7 мест: `worker/group.go:62`, `broker/kafka/consumer.go:121`, `closer/closer.go:159`, `auditlog/async.go:158` | `wg.Go`, переменная цикла захватывается напрямую |
| should · `worker.Pool` на своём семафоре | [Bounded Concurrency][spf13-bounded] | `worker/pool.go:41` | спорно: `errgroup.SetLimit` не ждёт ctx в `Submit` и не отменяет одну задачу. Решить, оставить ли с объяснением в комментарии |
| should · статичный пул воркеров `AsyncRecorder` | [Concurrency Patterns][spf13-concurrency] | `auditlog/async.go:157` | если причина — порядок записей по модели, написать это в комментарии типа; иначе `errgroup.SetLimit` |
| should · генератор пишет в ФС напрямую | [Filesystem Abstraction][spf13-afero] | `cmd/skit/scaffold.go:116`, `:211` и ещё 12 мест | интерфейс файловой системы и in-memory реализация в тестах |
| consider · `Get`-префиксы | [Clear is Better than Clever][spf13-clear] | `rest.GetWriter`, `translation.Translatable.GetTranslationKey`, `translation.Store.GetTranslations`/`GetTranslationsBatch` | переименовать до 1.0.0 |
| consider · нулевое значение паникует | [Make the Zero Value Useful][spf13-zero] | `queue/mux.go:30`, `queue/registry.go`, `eventbus/bus.go:15`, `rest/router/router.go:20` | ленивая инициализация map под мьютексом |
| consider · конструкторы возвращают интерфейс | [Accept Interfaces, Return Structs][spf13-accept] | `rest/rest.go:175` (`JSON`), `rest/rest.go:180` (`JSONStatus`) | вернуть конкретный тип (`rest.NewResult` уже отдаёт `Result[T]`) |
| consider · тесты генератора на `strings.Contains` | [Golden Files and the `testdata` Directory][spf13-golden] | `cmd/skit/add_test.go` (54 проверки), `cmd/skit/scaffold_test.go:28` | golden-файлы в `cmd/skit/testdata` с флагом `-update` |
| consider · `worker.Group` пишет сбои на Info | [Structured Logging][spf13-slog] | `worker/group.go:67`, `:85`, `:125` | Error — сбой, Warn — таймаут |

## dbx

Из research-dbx.md §9 (P0 и P1 сделаны в п. 25, 9 и 23). Ограничения транзакций, на которые опираются записи, —
в `dbx/doc.go`.

### Добавить по потребности

| находка | источник | где | что сделать |
|---|---|---|---|
| нет `JSON[T]` для JSON-объектов | research-dbx §9 P2 п. 14 | `dbx` | прототип работал (без повторной проверки) |
| `CopyFrom` | §9 P2 п. 15 | `dbx/pg` | через `conn.Raw`: ×2,1 на 5000 строк. Принимает `*DB`: внутри транзакции не компилируется |
| `BulkInsert` по именам | §9 P2 п. 16 | `dbx` | раскрытие слайса в sqlx, пачки ≤ 1000 параметров (число — через `sqlx.Named` по первой строке); prepare на вызов: −23 % на SQLite, −3 % на PG. В doc: атомарность — внутри `WithinTran` |
| лишняя аллокация на строку списка | §9 P2 п. 17 | `QueryList`, `NamedQueryList` | скан прямо в элемент среза: −1 аллокация на строку |
| MySQL | §9 P2 п. 18, вопрос Q3 | `dbx` | `Classifier` (1062 — дубликат, 1213 — повтор) и рецепт DSN (`clientFoundRows=true`, строка «`n == 0`» выше). Q3: пример в doc сейчас или сразу `dbx/mysql` — при первом потребителе |
| трейсинг драйверов кроме pgx | вопрос Q2 (research-dbx §6.3) | `dbx` | XSAM/otelsql или свои спаны в хелперах; решать вместе с MySQL |

### До шлифовки v1

| находка | где | что сделать |
|---|---|---|
| **типы sqlx в контракте** | `dbx` (`DB` встраивает `*sqlx.DB`, `Querier` — `sqlx.ExtContext`; `Tx` уже без встраивания) | решить до v1, остаются ли типы sqlx частью контракта: иначе мажор sqlx станет мажором skit (research-mods §1.2 п. 6) |
| нет стриминга | `dbx` | `Iter[T]` → `iter.Seq2[T, error]` |
| нет `TxOptions` | `dbx.WithinTran` | пока — `SET TRANSACTION` первой командой |
| `QueryOne` не проверяет, что строка одна | `QueryOne`, `NamedQueryOne` | `ErrTooManyRows` |
| вход в транзакцию — не savepoint | `(*Tx).within` | SAVEPOINT при входе, без смены API: вошедший `WithinTran` атомарен сам; цена — +2 запроса на вход. До того правило: ошибку вошедшего вызова всегда возвращать (`dbx/doc.go`) |
| нет хука после коммита | `*dbx.Tx` | эффекты после записи (кэш, метрики, eventbus) у Core над транзакцией срабатывают до внешнего коммита и повторяются при повторе |
| вторая транзакция на пуле внутри fn | анализатор (go/analysis) | обращение к получателю `c` внутри fn у `WithinTran*` открывает транзакцию на пуле: на Postgres она ждёт блокировку внешней до дедлайна ctx и держит два соединения |
| нет `lock_timeout` | пресет `dbx/pg` | вызов пула внутри транзакции падает по таймауту, а не висит до дедлайна ctx |
| нет `SendBatch`, `Listen`, `Array[T]` | `dbx/pg` | — |
| пакеты SDK только для PG не защищены при компиляции | `queue`, `partition`, `settings` | защита на этапе компиляции |
| один `MaxParams` на все СУБД | `dbx` | свой на СУБД: крупные пачки на SQLite −23…−28 % |
| горячие пути SQLite | `dbx` | рецепт `NamedStmt` в doc (−51 %); нужен `PrepareNamedContext` у `Tx` (сейчас только методы `ExtContext`) |
| шаблоны только для PG | `cmd/skit/templates` | `FETCH NEXT` → `LIMIT/OFFSET`; `CAST AS uuid` и `ILIKE` убрать или пометить шаблоны «только PG» |
| `DEFAULT` и время из Go в колонке keyset | doc `dbx/sqlite` | правило для SQLite: не смешивать |
| pgx 5.11.0 медленнее через database/sql | `go.mod` | держать pgx на 5.10.0 до релиза с #2677: в 5.11.0 чтение в 4–7 раз медленнее (100 строк: 185 → 760 мкс) |
| заикание `ErrDB…` | `dbx` | по желанию |

## Брокер и события

Из research-outbox.md §7 и §9.4 (P0 и P1 сделаны в п. 20–24; доставка событий — очередь `queue`, п. 21).

| находка | где | что сделать |
|---|---|---|
| события публикуются по одному | `broker`, `outbox.Handler`, `queue` | необязательный `broker.BatchPublisher`: Kafka — 100 событий за 1,2 мс против 258 мс по одному; RabbitMQ — подтверждения конвейером. Нужен пакетный обработчик у `queue` (вместе с удалением пачкой, раздел «Решения по коду») |
| нет binary mode CloudEvents | `broker/kafka`, `broker/rabbitmq` | атрибуты в заголовках по привязкам транспортов: Kafka `ce_`, AMQP `cloudEvents:` |
| консьюмер разбирает `Data` сам | `broker` | хелпер разбора `Data` по `ContentType` |
| одна таблица на все очереди | `queue_tasks` | раздувание и autovacuum, долгие транзакции бьют по всем очередям сразу; не замерялось — смотреть при росте числа очередей |
| нет следа отправленных событий | очередь событий | задача удаляется после публикации: «ушло ли событие» — по трассе и консьюмеру |

## Раскладка по подам

Из research-pod-split.md §7. Первые шесть записей ждут решения в исходном сервисе: своих решений в skit раньше
него не предлагать, потом решить, как переносить. На 2026-11-26 пять из них в коде открыты, 404/405 не
перепроверено.

| находка | где | что сделать |
|---|---|---|
| миграции без session-lock | `migrate.New` | `goose.NewProvider` без `goose.WithSessionLocker`: реплики, которые катят `migrate up` при старте, гоняются (гонка миграций на стенде) |
| нет паузы перед закрытием listener | `httpserver.Stop` | `Shutdown` сразу закрывает listener, а Service ещё шлёт трафик: запросы теряются на выкатке |
| процесс без воркеров подключается к брокеру | шаблон `full`, `deps/broker.go.tmpl` | при включённом брокере каждый процесс, включая реплики `http`, сразу делает `rabbitmq.Dial` и `NewPublisher`. Хранилище событий от брокера уже не зависит (очередь на Postgres) — половина исходного пункта снята |
| 404 и 405 под префиксом API мимо цепочки `Install` | `rest/router`, шаблон `full` | неизвестный путь или метод отвечает mux сам: нет access-лога, метрик, трейса; ошибку вызывающего видно только в логах ingress (на 2026-11-26 не перепроверено) |
| readiness проверяет только Postgres | шаблон `full` (`readiness`) | consumer-под без брокера или с упавшими консьюмерами остаётся Ready. Liveness — только процесс, это правильно |
| `WithWorkers` смешивает | шаблон `full` | воркеры очереди событий безопасны на N репликах, cron — синглтон (`--lock` закрывает только cron с замком): доставку событий не масштабировать отдельно от cron |
| сэмплер не `ParentBased` | `otel/setup` | решение: доля сервиса не зависит от вызывающих (`traceidratio`). Если трейсы рвутся на практике — выровнять доли по цепочке вызовов или перейти на `ParentBased(TraceIDRatioBased)` и принять долю вызывающего |
| бизнес-спаны внутри core | идея | декоратор над интерфейсом домена, включаемый при сборке; цена — обёртка на каждый интерфейс |

## OpenTelemetry

| находка | где | что сделать |
|---|---|---|
| нет OTLP-логов и OTLP push метрик | research-otel T9 | по требованию. `otel/otlplog`: `sdk/log` + `otlploggrpc` + `otelslog`, `logger.Tee`, закрытие TP, затем LP. `otel/otlpmetric`: `bridges/prometheus` (client_golang ≥ v1.24.1). Тест на `sdk/log` с in-memory экспортёром: TraceID записи из `ctx`, атрибутов `trace_id` и `service.*` нет, DEBUG не уходит при INFO |

[spf13-options]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#functional-options-for-complex-initialization
[spf13-flat]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#package-organization-flat-by-default
[spf13-domain]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#3-domain-packages-for-service-applications
[spf13-internal]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#2-the-proper-use-of-internal
[spf13-cmpdiff]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#6-cmp-over-deepequal
[spf13-testing]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#testing-patterns
[spf13-errvalues]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#1-errors-are-values
[spf13-middleware]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#middleware-is-just-a-function
[spf13-tools]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#tool-dependencies-in-gomod-go-124
[spf13-entry]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#domain-object-as-entry-point
[spf13-ifdiscover]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#1-interfaces-are-discovered-not-designed-upfront
[spf13-ifwhere]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#2-define-interfaces-where-they-are-used
[spf13-accept]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#3-accept-interfaces-return-structs
[spf13-timeouts]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#production-servers-always-set-timeouts
[spf13-gostop]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#3-never-start-a-goroutine-without-knowing-how-it-stops
[spf13-synctest]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#8-testingsynctest-for-concurrent-code-go-125
[spf13-slices]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#slices-package-go-121
[spf13-stdlib]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#standard-library-use-the-new-packages
[spf13-slog]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#structured-logging-with-logslog-go-121
[spf13-testing-modern]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#7-modern-testing-additions-go-124
[spf13-cmp]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#cmp-package-go-121
[spf13-bounded]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#2-bounded-concurrency
[spf13-concurrency]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#concurrency-patterns
[spf13-afero]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#5-filesystem-abstraction-the-afero-pattern
[spf13-errjoin]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#errorsjoin-go-120
[spf13-clear]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#1-clear-is-better-than-clever
[spf13-zero]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#2-make-the-zero-value-useful
[spf13-golden]: https://github.com/spf13/go-skills/blob/9ac6eca43161163bb21621a520a57df50d5ad464/go/SKILL.md#4-golden-files-and-the-testdata-directory
[google-maintainability]: https://google.github.io/styleguide/go/guide#maintainability
[effective-conversions]: https://go.dev/doc/effective_go#interface_conversions
[google-identify]: https://google.github.io/styleguide/go/decisions#identify-the-function
[effective-ifacenames]: https://go.dev/doc/effective_go#interface-names
[google-recvnames]: https://google.github.io/styleguide/go/decisions#receiver-names
[google-rationale]: https://google.github.io/styleguide/go/guide#clarity-rationale
[google-purpose]: https://google.github.io/styleguide/go/guide#clarity-purpose
[uber-maps]: https://github.com/uber-go/guide/blob/master/style.md#initializing-maps
[uber-grouping]: https://github.com/uber-go/guide/blob/master/style.md#function-grouping-and-ordering
