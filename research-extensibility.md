# research-extensibility.md — что пользователь skit может подменить

План п. 35 research-mods.md, начат 2026-12-16. Вопрос владельца: skit даёт реализацию по умолчанию, чтобы
сервис сразу работал; насколько легко заменить её своей — брокер, базу, очередь, формат и обработку
ошибок, хранение аудита — и где пакеты жёстко зависят друг от друга.

**Как работаем.** Идём по пунктам §3 по порядку. Каждый сначала разбираем подробно и отвечаем на его
вопросы, потом делаем. Предложения ниже — исходная точка разбора, а не решения.

**Статусы:** открыт → решён → сделан.

| п. | что | ломает API | статус |
|---|---|---|---|
| 35.1 | `broker`: вердикт обработчика, потеря сообщений на Kafka | да | сделан |
| 35.2 | `broker`: подключение и свои адаптеры | нет | сделан |
| 35.3 | Одни правила ошибок для REST и gRPC | да | сделан |
| 35.4 | `dbx`: чужая транзакция | нет | сделан |
| 35.5 | `auditlog`: хранилище и тело записи | частично | сделан: дефекты; остальное — §4 и отложено |
| 35.6 | Опции `grpcserver` и `httpserver` | да | сделан |
| 35.7 | Лишние зависимости между пакетами | да | сделан |
| 35.8 | Мелкие точки расширения | нет | сделан |
| 35.9 | Генератор: выбор брокера в `skit new --full` | нет | сделан |
| 35.10 | Формат ошибок Google (AIP-193) для REST | да | отложен: рассмотреть перед релизом |
| 35.11 | `grpcvalidate`: сообщения потоковых методов | нет | на будущее |
| 35.12 | `dedup`: Redis в подпакет | да | на будущее |
| 35.13 | `auth` для gRPC | нет | на будущее |
| 35.14 | Шаблон и skit-x: свой closer, очистка при сбое `InitDeps` | нет | сделан |

До v1 ломать API можно (`v0.x`), после — только добавлять (research-mods.md §1.2). Поэтому пункты с «да» и
«частично» нужно закрыть до этапа B.

---

## 1. Правила

1. **Реализация по умолчанию работает сразу.** Замена — необязательный шаг.
2. **Сначала функция, потом интерфейс.** Правило уже записано в `CONTRIBUTING.md`, «Functions or
   interfaces»: функция — для одного действия с умолчанием, структура из функций — для набора действий,
   интерфейс — для объекта с состоянием.
3. **Интерфейс — только там, где есть вторая реализация** или она нужна сейчас.
4. **Бизнес-код не видит реализацию.** Выбор брокера, базы и очереди — в сборке сервиса.
5. **Одинаковый код — одинаковое поведение.** Если адаптеры ведут себя по-разному, это либо настройка,
   либо явная строка в доке.

## 2. Что уже хорошо

Этого не трогаем и берём за образец:

- `broker.Publisher`, `broker.Handler`, `broker.Envelope`: бизнес-код не знает транспорта;
- `dbx.Classifier`: ошибки любой СУБД разбирает функция;
- `worker.Steps[T]`: источник задач — структура из функций;
- `queue.JobFunc`, `queue.Encoder`, `kafka.WithPartitionKey`, `rabbitmq.WithRoutingKey`,
  `health.Checker`, `rest.MidFunc`;
- `grpcgateway.Config.MuxOptions` и `DialOptions`: прямой доступ к опциям библиотеки;
- формат ответов и ошибок REST: `rest/doc.go`, «Your own format of responses and errors»;
- 14 пакетов без внешних модулей, среди них `errs`, `broker`, `rest`, `retry`.

---

## 3. Пункты

### 35.1. `broker`: вердикт обработчика и потеря сообщений на Kafka

**Сделан 2026-12-16**, выйдет в v0.20.0: ломает API.

**Что было.** Kafka после 5 повторов через 1 с коммитила запись: сбой базы дольше 5 с терял сообщения.
RabbitMQ возвращал сообщение в очередь сразу и без паузы. Причина отказа не попадала ни в лог, ни в спан.

**Решения.**
- `type Handler func(ctx context.Context, m Message) error`. nil — обработано; `broker.Permanent(err)` —
  повтор не поможет; любая другая ошибка и паника — повторить. `broker.Action` убран.
- Повторы одинаковы в обоих адаптерах: на месте, пауза от 1 до 30 с, **без лимита** (решение владельца:
  остановка заметна и чинится, потерянное сообщение — нет). Настройка — опция `WithBackoff`, как у `queue`.
- Безнадёжные сообщения забирает функция `broker.DeadLetterFunc` (опция `WithDeadLetter`); готовая —
  `broker.DeadLetterTo(pub, topic)`, кладёт причину в заголовок. Сбой функции — повтор, `Permanent` от
  неё — отказ.
- Без функции: RabbitMQ отклоняет сообщение, его забирает dead-letter exchange. Настраивается политикой на
  сервере, в `ConsumerConfig` не добавляли. Kafka коммитит запись с ERROR в логе.
- RabbitMQ: сообщение держим не дольше 15 минут, потом возвращаем в очередь. Сервер закрывает канал через
  30 минут без подтверждения (`consumer_timeout`, проверено на 3.13).

**Проверено.** Настоящие Kafka и RabbitMQ: долгий сбой, dead-letter, остановка посреди повторов. Отдельно —
сбой длиннее лимита RabbitMQ (лимит 5 с, сбой 25 с): обработаны все 12 сообщений, одно из них 4 раза.

**Осталось как ограничение.**
- Счётчик попыток в RabbitMQ после возврата в очередь начинается заново.
- Таймаута на одну попытку нет: зависший обработчик держит сообщение. Записано в 35.8.

### 35.2. `broker`: подключение и свои адаптеры

**Сделан 2026-12-16**, API не ломает.

**Что было.** `kafka.Config` знал только `Brokers`, `rabbitmq.Config` — только `amqp://` и vhost по
умолчанию. К брокеру с TLS или к Kafka с логином было не подключиться.

**Решения.**
- TLS — поле `TLS *tls.Config` в обоих конфигах. nil — без шифрования, пустой `tls.Config` доверяет
  системным CA. Свой CA и клиентский сертификат — поля самого `tls.Config`.
- Логин Kafka — поле `SASL` со своим типом и тремя функциями: `kafka.Plain`, `kafka.SCRAMSHA256`,
  `kafka.SCRAMSHA512`. Типов kafka-go в API нет (research-modules.md §8), пароль при печати конфига не
  виден. Новый механизм (OAUTHBEARER, AWS IAM) — ещё одна функция.
- `rabbitmq.Config.VHost`. С TLS порт по умолчанию 5671.
- SCRAM добавил в `go.mod` три непрямые зависимости: `xdg-go/scram`, `pbkdf2`, `stringprep`.
- Ядро консьюмера (`broker/internal/consume`) остаётся закрытым до первого адаптера не из skit.

**Найдено по дороге.** Консьюмер Kafka молча переставал читать, если брокер трижды подряд закрывал
соединение: kafka-go отдаёт `io.EOF`, а мы принимали его за свою остановку. Так ведёт себя брокер за
балансировщиком при перезапуске и брокер с TLS, если TLS в конфиге забыт. Исправлено: читаем, пока консьюмер
не остановлен, ошибка идёт в лог.

**Проверено.** Настоящие Kafka (TLS и все три логина) и RabbitMQ (TLS, vhost с символами, которые в URL
нужно экранировать); неверный пароль, неизвестный CA, соединение без TLS, несуществующий vhost.

**Осталось.**
- Публикация в Kafka всегда просит брокер создать топик (`AllowAutoTopicCreation`), выключить нельзя.
  Записано в 35.8.
- RabbitMQ: вход по клиентскому сертификату (SASL EXTERNAL) — по потребности.
- `skit new --full` не даёт настроек TLS и vhost — в 35.9 только комментарий в шаблоне, полей нет.

### 35.3. Одни правила ошибок для REST и gRPC

**Сделан 2026-12-16**, ломает `mid.Config`. Закрывает research-errors.md §4.1–4.4 и отвечает на его Q5.

**Что было.** REST узнавал только `*errs.Error`: свой тип ошибки со статусом 500 уходил клиенту с текстом,
без записи в лог, а метрика считала его `ok`. gRPC отдавал клиенту текст внутренней ошибки вместе с адресом
базы, терял поля и нигде не писал причину. Отмена запроса клиентом считалась сбоем сервера.

**Решения.**
- `errs.Policy` — одно значение для `mid.Config.Errors` и `grpcserver.Config.Errors`. Пустое работает сразу.
  Поля: `Convert` (свой код для своей ошибки; nil — решает `errs.From`), `Translate`, `ShowInternal`.
- Два шага: `From` приводит ошибку, `Public` скрывает и переводит. Между ними транспорт пишет в лог, поэтому
  в логе есть причина, а у клиента её нет.
- Текст 5xx скрыт по умолчанию в обоих транспортах. У готового gRPC-статуса тоже скрывается только текст, код и
  детали остаются: иначе клиенту ушёл бы текст ошибки соседнего сервиса.
- `WithHTTPStatus` — свой HTTP-статус, необязательно; gRPC отвечает кодом.
- Свой тип ошибки в REST: 4xx уходит как есть, 5xx скрывается и пишется в лог.
- `context.Canceled` → `Canceled`, `context.DeadlineExceeded` → `DeadlineExceeded`.
- gRPC: поля ошибок, в том числе protovalidate, уходят деталью `google.rpc.BadRequest`.
- `mid.LocalizeErrors` и `mid.MaskInternal` убраны: всё делает `mid.Errors`. `rest/mid` больше не импортирует
  `i18n`; перевод подключает `Translator.ErrorFunc`.

**Найдено по дороге.** Шлюз в отдельном процессе отвечал 500 на ошибку с деталями: не знал их типов. Теперь
`grpcgateway` их подключает. Тестом не закрыто: тесты пакета сами тянут эти типы через `grpcserver`,
проверено отдельной программой.

**Осталось.**
- Паника в gRPC отвечает постоянным текстом, без перевода: если упадёт сам перевод, ловить его уже некому.
- Формат ответа REST не менялся — 35.10.

### 35.4. `dbx`: чужая транзакция

**Сделан 2026-12-17** по skill `feature`, API не ломает. Ветка `dbx-join` от `master`, без e2e: у skit
своего набора нет, skit-x подключим позже. Этот раздел — журнал фичи.

**Что было.** `*dbx.Tx` создавал только `WithinTran`. Транзакцию того же пула, открытую не `dbx`, нельзя было
отдать `queue.Bind`, `auditpg` или `translationpg`.

**Решения.**
- Сервисы работают через `dbx`; gorm, sqlc и чистый `database/sql` не используем и не поддерживаем.
- Добавлен метод `db.Join(sqlTx) *dbx.Tx`. Имя драйвера, правила именованных параметров и распознавание
  ошибок он берёт у пула, повторять их не нужно. `*Tx` хранит свой пул, а не копию его настроек.
- `WithinTran` открывает транзакцию по-прежнему, через sqlx, и она наследует от пула режим `Unsafe`. Пробовал
  собирать её через `Join`, но `code-review` показал, что режим тогда теряется; тест
  `TestWithinTranKeepsUnsafe`. У `Join` режим строгий: sqlx не даёт прочитать его у пула.
- Не добавлены `PrepareContext` и `QueryRowContext` у `*Tx`: они нужны только коду sqlc и gorm.
- Закончить такую транзакцию может только её владелец: у `*Tx` нет `Commit` и `Rollback`, `WithinTran` над
  ней входит в неё. Поэтому и после дедлока её повторяет владелец; ошибка распознаётся как `ErrDBRetryable`.
- Нативный pgx (`pgx.Tx`, sqlc в режиме `pgx/v5`) не поддерживается: `dbx` построен на `database/sql`, а
  `pgx.Tx` не превращается в `*sql.Tx`.

**Проверено.**
- Тесты на SQLite (`dbx/join_sqlite_test.go`): записи коммитятся и откатываются вместе с владельцем;
  `WithinTran` входит и ничего не заканчивает; именованные параметры, сканирование в структуру, «не найдено»
  и дубликат — как у пула. Пример `ExampleDB_Join`.
- На Postgres (`queue/scheduler_test.go`): задача `queue.Bind` в транзакции, вошедшей через `Join`,
  исчезает с откатом владельца и остаётся с его коммитом.
- Тесты ловят поломки: без правил сканирования, с распознаванием ошибок чужого пула, с записью мимо
  переданной транзакции — каждая роняет тест.
- Тесты `queue`, `outbox`, `auditpg`, `translationpg` и `partition` на Postgres прошли с новым `*Tx`.
- Проверки фазы 7: `simplify` — пять упрощений применены; `code-review` xhigh — одна находка, исправлена
  (см. `Unsafe` выше); `go-audit` — 0 находок в коде, 5 в тестах — шум (защищённый индекс, намеренно
  игнорируемый `Rollback`, имя примера, которого требует Go).

### 35.5. `auditlog`: хранилище и тело записи

Проверено 2026-12-16 программой на `audittest.Store` и чтением кода.

**Хранилище подменяется, но с оговорками.**
- `auditlog.NewCore` принимает `Store` (`auditlog/auditlog.go:67`). `AsyncRecorder`, `auditqueue` и
  `auditrest` работают через `*Core`, то есть с любым хранилищем.
- Занятую версию хранилище обязано вернуть как `dbx.ErrDBDuplicatedEntry` (`auditlog/auditlog.go:265`).
  Проверено: со своей ошибкой `Create` не повторяет запись и падает. Хранилище на Mongo импортирует `dbx`.
- В `Store` семь методов, три из них (`Versions`, `DeleteVersions`, `OverThreshold`) нужны только для
  `Compact`.
- `AuditLog.ID` — `int`: UUID и ObjectID не помещаются.
- `auditpg`: имя таблицы `audit_log` зашито (`auditlog/auditpg/store.go:191`), своих колонок нет.

**Тело записи: в месте вызова — любое, в одном месте — поддержки нет.**

| задача | как сейчас | итог |
|---|---|---|
| Свой состав тела в одном вызове | `NewAuditLog.Payload` — любое значение | работает |
| Убрать секреты везде, обёрткой над `Recorder` | проверено: одна версия | работает, но прямой `Core.Create` идёт мимо |
| Убрать секреты везде, обёрткой над `Store` | проверено: сравнение идёт с телом до обёртки | **ловушка:** каждый вызов пишет новую версию |
| Добавить `request_id`, арендатора, IP | только внутрь тела | проверено: новый `request_id` — новая версия без изменений модели |
| Не считать поле изменением | зашиты `updated_at` и `updated_by` (`auditlog/compare.go:46`) | `updatedAt` уже даёт новую версию |
| Тело не JSON-объект | проверено на массиве | первая запись проходит, вторая — ошибка |

**Дефекты.** Исправить при любом решении:
1. **Исправлено 2026-12-16.** Терялось изменение большого числа: сравнение и оба диффа читали числа как
   `float64`, и смену `9007199254740992` на `9007199254740993` `Create` считал «без изменений». Теперь
   числа сравниваются точно (`auditlog/numbers.go`), тесты — `auditlog/numbers_test.go` и подтест
   `numbers` в `auditpg`. Уже потерянные версии не восстановить.
2. **Исправлено 2026-12-17.** Тело не объект (массив, строка, число): первая запись проходила, вторая падала
   на сравнении, и модель больше не записать. Теперь `Create` сразу отвечает `auditlog.ErrInvalidPayload` и
   ничего не пишет; `null` — снимок удалённой модели — по-прежнему пишется. `auditqueue` отправляет такую
   задачу в мёртвые, а не повторяет без конца. Тесты: `TestCreateRefusesNonObjectPayload`,
   `TestWorkersDeadLetterRefusedPayload`.
3. **Исправлено 2026-12-17.** Повтор `Create` внутри транзакции Postgres. Проба: из двух транзакций, писавших
   одну модель, проигравшая падала целиком (`current transaction is aborted`) вместе со своим бизнес-изменением.
   Теперь `auditpg.Save` пропускает занятую версию (`ON CONFLICT DO NOTHING`) и отвечает
   `dbx.ErrDBDuplicatedEntry`, транзакция остаётся живой, и `Create` пишет следующую версию. Тест
   `TestCreateRaceInTran`. В skit-x аудит пишется на пуле, там этого не случалось.

   Находка `code-review` к исправлению: вставка была с `ON CONFLICT (model_type, model_id, version)`, и в
   таблице из своей миграции с другим уникальным ключом (например, разбитой по `created_at`, где эта колонка
   обязана войти в ключ) каждая запись падала с `42P10`. Теперь `ON CONFLICT DO NOTHING` без имени ключа. Тест
   `TestSaveUnderOtherUniqueKey`.

Дефекты исправлены по skill `feature`, прямо в `master` (решение владельца), без e2e. Тесты сначала падали на
старом коде, потом прошли; `make check` и тесты `auditlog` на Postgres зелёные.

Уже записано в research-techdebt.md: порядок `ChangedFields` и поля первой версии.

**Решение 2026-12-18.** Сделаны только дефекты; ломающих изменений API нет (v0.24.0: новая
`auditlog.ErrInvalidPayload`).

Не делаем — нужно только хранилищу не на Postgres, а работаем только через `dbx` и Postgres (сказано при
разборе 35.4). Все четыре меняют контракт `Store`, после v1 это стало бы ломающим изменением; записано в §4:
- `auditlog.ErrVersionExists` вместо ошибки `dbx`, проверка фильтра на `errs.FieldErrors`;
- методы для `Compact` — отдельный необязательный интерфейс;
- другой тип `AuditLog.ID` (UUID, ObjectID);
- своё имя таблицы в `auditpg`.

Отложено до первой потребности — это только добавления, их можно ввести в любой момент, ничего не сломав.
Сейчас не нужны: skit-x и шаблоны собирают тело вручную, в `snake_case`, секретов в нём нет.
- Функция подготовки записи, которую `Core` вызывает до сравнения (убрать секреты везде):

  ```go
  auditlog.WithPrepare(func(ctx context.Context, e NewAuditLog) (NewAuditLog, error))
  ```

  Вопрос на тот случай: где её вызывать, когда запись идёт через `auditqueue` — в воркере или до
  постановки? В воркере секреты уже лежат в `queue_tasks` (мёртвые задачи — 7 дней), а значений из `ctx`
  запроса нет.
- Опция со списком полей, которые не считаются изменением; по умолчанию `updated_at`, `updated_by`. Вопрос:
  список имён или своя функция сравнения?
- Поле `Meta` вне тела и вне сравнения — для `request_id`, арендатора, IP. Вопрос: `map[string]string` или
  любое значение? `auditpg` получит новую колонку, а `CREATE TABLE IF NOT EXISTS` её не добавит: нужна
  миграция.

### 35.6. Опции `grpcserver` и `httpserver`

**Сейчас.**
- `grpcserver` не принимает `grpc.ServerOption` (`grpcserver/grpcserver.go:138` собирает фиксированный
  набор): нет TLS, лимита потоков, своего кодека.
- `httpserver` не даёт доступа к `http.Server`, `Start` зовёт `ListenAndServe`
  (`httpserver/httpserver.go:107`). TLS — только через `Serve` со своим listener, но `worker.Group`
  вызывает `Start`.

**Предложение.**
- `grpcserver.WithServerOptions(opts ...grpc.ServerOption)`, как `MuxOptions` в `grpcgateway`.
- `httpserver`: функция `func(*http.Server)`, вызывается после умолчаний; `Start` поднимает TLS, если
  задан `TLSConfig`.

**Решить.** Дать полный доступ к `*http.Server` или только поле `TLSConfig`?

**Решение 2026-12-18.** Полный доступ — одной функцией; `grpcserver` — опции списком, как `MuxOptions`.
- Проба до кода: обход через свой `Start` поверх `Serve` с TLS-слушателем даёт только HTTP/1.1, штатный
  `ListenAndServeTLS` — HTTP/2. По исходникам gRPC: `grpc.UnaryInterceptor`, переданный опцией, встаёт
  раньше всей цепочки — вне защиты от паники, метрик и перевода ошибок.
- `httpserver.Config.Server func(*http.Server)` вызывается после полей `Config`, последнее слово за ней.
  Задан `TLSConfig` — `Start` и `Serve` отдают HTTPS с HTTP/2.
- `grpcserver.Config.ServerOptions []grpc.ServerOption` идут после опций из полей `Config` и побеждают;
  TLS — `grpc.Creds`. Перехватчики — через `WithUnaryInterceptors`, это сказано в документации.
- `grpcserver.Config.Name`, по умолчанию `"grpc-server"`: два gRPC-сервера в одной группе различимы.
- skit-x и шаблоны не меняются: TLS обычно снимает ingress или mesh.
- Ломающее изменение (нашёл `code-review`, подтвердил `gorelease`): поле-функция делает
  `httpserver.Config` несравнимым, `cfg == httpserver.Config{}` больше не компилируется. Решили оставить
  функцию и пометить коммит `!` — `grpcserver.Config` и `mid.Config` и так несравнимы из-за `errs.Policy`.
- Вторая находка `code-review`, исправлена отдельным коммитом: `net/http` при первом обычном `Serve` сам
  заполняет `TLSConfig`, и второй `Serve` того же сервера уходил в TLS без сертификата и падал. Теперь TLS
  решается один раз в `New`. Тест `TestPlainServesTwoListeners`.

Сделано по skill `feature`, в `master`, без e2e. Тесты сначала падали на старом коде, потом прошли:
`TestServerFuncRunsLast`, `TestServesTLS` (HTTPS и HTTP/2 через `Start` и `Serve`), `TestServerOptionsWin`,
случай `tls` в `TestStartServesUntilStop` (gRPC по TLS через `Start`), имя — в `TestServerIdentity`.

### 35.7. Лишние зависимости между пакетами

| связь | из-за чего | предложение | ломает API |
|---|---|---|---|
| `auditlog` → `dbx`, `validate` | одна ошибка и два числовых поля | в 35.5 | частично |
| `rest/mid` → `i18n` | тип в `mid.Config` | сделано в 35.3 | да |
| `grpcserver` → protovalidate (CEL, antlr) | `WithProtoValidate` в том же пакете (`grpcserver/validate.go:6`) | подпакет с интерсептором, подключать через `WithUnaryInterceptors` | да |
| `httpclient` → `middleware` | одна функция `Method` (`httpclient/metrics.go:77`) | перенести в `internal/httpw` | нет |
| `lock` → go-redis и sqlx сразу | оба варианта в одном пакете | подпакеты по образцу `auditpg` | да |

Оставляем: `worker` → `errs` (`Sanitize`) и `safetick` → `logger` (`PanicArgs`). Связи маленькие и тяжёлых
модулей не добавляют.

**Решить.** Делить ли `lock`? Выигрыш — только меньше кода в сборке: модуль всё равно один
(research-modules.md §3).

**Решение 2026-12-18.** Замер до кода — маленькие программы с одним пакетом и тот же пакет без связи
(`go build -overlay`):

| связь | сейчас | без связи |
|---|---|---|
| `grpcserver` → protovalidate (CEL, antlr) | 26,3 МБ, 437 пакетов | 18,2 МБ, 391 пакет |
| то же в skit-x (валидацию не включает) | 52,4 МБ, 662 пакета | 44,8 МБ, 625 пакетов |
| `lock` → go-redis, при блокировках на Postgres | 5,7 МБ, 211 пакетов | 3,2 МБ, 133 пакета |
| `lock` → `dbx`, sqlx, при блокировках на Redis | 5,6 МБ | 5,4 МБ |
| `httpclient` → `middleware` | 13,6 МБ, 298 пакетов | 13,6 МБ, 295 пакетов |

- protovalidate — в подпакет `grpcserver/grpcvalidate`, `grpcvalidate.Unary()` подключается через
  `WithUnaryInterceptors`. `grpcserver.WithProtoValidate` удалён: переходник снова тянул бы protovalidate.
  Шаблон gRPC генератора переведён. skit-x без единой правки стал 44,8 МБ вместо 52,4.
- `lock` разделён: в нём остались `Locker` и `Release`, бэкенды — `lock/lockpg` (`lockpg.New`) и
  `lock/lockredis` (`lockredis.New`). Общий контракт бэкендов — `lock/internal/locktest`. Подсказки
  `skit add cron` переведены.
- `httpclient` → `middleware` не трогаем: выигрыша нет (§4).
- Защита: `scripts/lint-deps.sh` в `make lint-rules`. Для каждого тяжёлого модуля (go-redis, protovalidate,
  kafka, rabbitmq, clickhouse, sentry, pgx, testcontainers) — пакеты, которым можно его тянуть; любой
  другой пакет skit, который его тянет, роняет проверку. Один `go list` по всему репозиторию, 0,3 с.
  depguard не подходит: видит только прямые импорты. Не в `lint-rules.sh`: тот копируется в
  сгенерированный сервис. На старом коде ловит `grpcserver` и `grpctest` → protovalidate, `lock` →
  go-redis и `dbx`.

Сделано по skill `feature`, в `master`, без e2e. Ломает API: `grpcserver.WithProtoValidate`, `lock.NewPG`,
`lock.NewRedis`, `lock.PG`, `lock.Redis`. Защита сначала падала на старом коде, потом прошла; тесты
валидации и блокировок переехали в подпакеты.

Проверки:
- simplify: защита переписана с четырёх пакетов на весь репозиторий; тесты `grpcvalidate` — один файл;
  описание бэкендов `lock` — только в их подпакетах.
- code-review: `grpcvalidate` проверяет только unary-вызовы, а doc обещал «every request message». Так было
  и раньше; doc исправлен, `Stream()` — 35.11.
- go-audit: три `_ = conn.Close()` в `lockpg` — строки перенесены без изменений, шум.
- Вне пункта: `dedup` тянет go-redis и при `mem://` — 35.12.

### 35.8. Мелкие точки расширения

| пакет | сейчас | предложение |
|---|---|---|
| `auth` | токен только из `Authorization: Bearer` (`auth/middleware.go:19`, `auth/restmid.go:22`); права только по ролям | функция `func(*http.Request) (string, bool)` — у `BearerToken` уже такая сигнатура; проверка прав `func(*Principal) bool` |
| `broker` | нет таймаута на одну попытку обработчика; у `queue` он есть (`Config.Timeout`) | опция в обоих адаптерах |
| `broker/kafka` | публикация всегда просит брокер создать топик (`broker/kafka/publisher.go`) | опция, умолчание прежнее |
| `page` | 100 строк — константа (`page/page.go:16`) | лимиты значением, константы остаются умолчанием |
| `httpmw` | повтор только по статусу, сетевая ошибка завершает цикл (`httpmw/retry.go:100`) | функция «повторять ли»; осторожно с неидемпотентными запросами |
| `queue`, `httpmw` | только экспоненциальная пауза | пробросить `Strategy` из `retry.Config` (`retry/retry.go:22`) |
| `queue` | мёртвые задачи живут 7 дней — константа (`queue/workers.go:51`) | опция |
| `app` | только глобальный `closer` (`app/app.go:32`, `app/run.go:47`) | необязательный `*closer.Closer` в конфиге |
| `validate` | один общий валидатор, свои теги не добавить (`validate/validate.go:13`) | не срочно: `rest.Decode` принимает любой `Validate() error` |

**Решение 2026-12-18.** Всё добавочно, умолчания прежние; API не ломается. Делаем группами, каждая —
свой коммит после simplify и code-review; владелец смотрит коммит в `review`.

| группа | что |
|---|---|
| 1 | дефекты, найденные разбором (ниже) |
| 2 | `broker`: `WithTimeout(d)` в обоих адаптерах — таймаут одной попытки, через `broker/internal/consume`; по умолчанию его нет. `broker/kafka`: опция издателя «не создавать топик», по умолчанию создаёт |
| 3 | `httpmw`: `RetryConfig.Retry func(*http.Response, error) bool`, `nil` — по статусам; в doc — осторожно с POST при сетевой ошибке. `queue`: `WithDeadRetention(d)`; этот же срок держит занятым `Key` мёртвой задачи |
| 4 | `page.Limits{DefaultRows, MaxRows}` с `Parse`, `New`, `NewCursor`; нулевое значение — прежние константы. Граница `page_size` в шаблоне gRPC меняется вместе с пределом обработчика |
| 5 | `auth.GuardWith(auth.GuardConfig{Verifier, Roles, Token, Allow})` для REST: `Token` по умолчанию `BearerToken`, `Allow` — «есть одна из ролей» |
| 6 | `app`: поле `Closer` в `RunConfig` и `CommandConfig` (`nil` — глобальный) и `InitDeps` со своим closer |

Таймаут попытки `broker` оборачивает только вызов обработчика: иначе прерванная по таймауту попытка не
засчитается в `MaxAttempts` (`action` смотрит на `ctx.Err()`).

**Сделано:**
- группа 1 — 2026-12-18, дефекты ниже;
- группа 2 — 2026-12-18: `kafka.WithTimeout`, `rabbitmq.WithTimeout` (поле `Timeout` общего
  `consume.Config`) и `kafka.WithoutTopicCreation`. Публикация в несуществующий топик с этой опцией падает
  сразу, за 17 мс, с `UnknownTopicOrPartition`, и топик не появляется — тест на настоящей Kafka.
  RabbitMQ-потребитель не начинает попыток после 15 минут повторов (`Hold`), но попытка с
  `WithTimeout(20m)`, начатая на 14-й минуте, кончилась бы на 34-й — после `consumer_timeout` (30 минут),
  и брокер закрыл бы канал. simplify предложил считать в `Hold` и `Timeout` следующей попытки; code-review
  показал, что так быстрый сбой при `Timeout` ≥ 15 минут сразу возвращает сообщение брокеру — горячий цикл
  без пауз и без dead letter; так же обрывались повторы dead letter. Откатили. Вместо этого
  `rabbitmq.WithTimeout` не больше 10 минут: попытка начинается в пределах 15 минут и кончается за 5 до
  30 — успевают dead letter и ack (code-review группы 3: с пределом в 15 минут запаса не было).
  Тесты `TestHandleHoldIgnoresTimeout`, `TestHandleDeadLetterRetriesWithTimeout`, `TestWithTimeout`.
- code-review: тест `WithoutTopicCreation` ничего не проверял — первая запись и обычного издателя падает с
  `UnknownTopicOrPartition`, пока брокер создаёт топик, а `ReadPartitions("widgets.typo")` сам просит его
  создать. Теперь тест публикует 2 с и смотрит список всех топиков, рядом с контрольным; без опции он
  падает (проверено мутацией).
- группа 3 — 2026-12-18: `httpmw.RetryConfig.Retry` и `queue.WithDeadRetention`. Отступили от решения в одном:
  функция повтора получает и запрос — `func(req, resp, err) bool`, иначе при сетевой ошибке (`resp` —
  `nil`) нечем отличить GET от POST, а именно об этом предупреждает doc.
  simplify нашёл: чистильщик очереди шёл раз в час и впервые — через час после старта, так что с
  `WithDeadRetention(5m)` мёртвая задача и её `Key` жили до 65 минут, а реплика, которую перезапускают
  чаще раза в час, не чистила вовсе. Теперь он идёт при старте и каждые `min(1h, d)`, но не чаще раза в
  минуту — code-review: без нижней границы `WithDeadRetention(time.Millisecond)` гонял бы `DELETE` тысячу
  раз в секунду на каждой реплике. Тест `TestCleanEvery`.
- группа 4 — 2026-12-18: `page.Limits{DefaultRows, MaxRows}` с методами `Parse`, `New`, `NewCursor`;
  функции пакета — те же методы нулевого `Limits`. Поле ≤ 0 — умолчание пакета, `DefaultRows` больше
  `MaxRows` урезается до него. Шаблон gRPC: в комментарии к `page_size` сказано, что граница меняется
  вместе с `MaxRows`.
  code-review группы 4 нашёл два пробела в doc группы 2, исправлены отдельным коммитом: с
  `kafka.WithoutTopicCreation` тема, созданная при работающем публикаторе, видна только после
  обновления его кэша метаданных (до 6 с); у `rabbitmq.WithTimeout` зависшие попытки съедают 15 минут
  удержания, и при `MaxAttempts × d` больше них сообщение уходит в очередь заново, не дойдя до dead
  letter.
- группа 5 — 2026-12-18: `auth.GuardWith(auth.GuardConfig{Verifier, Roles, Token, Allow})`; `Guard` и
  `AuthenticateApp` — те же проверки через общий `guard`, ответы прежние. Отступление от решения:
  `Allow func(r *http.Request, p *Principal) bool`, а не `func(*Principal) bool` — правило «админ или сам
  пользователь» (`p.Subject == r.PathValue("id")`, в skit-x это `PUT /users/{id}`) без запроса не
  написать. Без своего `Token` нет токена — «missing bearer token», со своим — «missing token».
  code-review: правило из doc `p.Subject == r.PathValue("id")` пропускало токен без `sub` (`Subject` пуст)
  на маршруте без `{id}` (`PathValue` пуст) — при guard на группе `viewer` получал `DELETE /users`. В doc и
  примере правило сравнивает только непустой `Subject`, doc поля `Allow` об этом предупреждает; пример
  проверяет `DELETE /users` таким токеном. Второе: `Allow` молча отменял `Roles` — теперь при обоих нужны
  оба.
- группа 6 — 2026-12-18: поле `Closer *closer.Closer` в `app.RunConfig` и `app.CommandConfig` (`nil` —
  глобальный) и `app.InitDepsWith(c, d, inits)`; `InitDeps` — он же с `nil`. Глобальный closer закрывается
  один раз за процесс (`once`): второй `Run` или `RunCommand` в том же процессе, например в тестах, ничего
  не освобождал бы — об этом doc полей и пакета; тест `TestRunCommandOwnCloser` гоняет команду дважды.
  code-review группы 6 нашёл ещё одно в doc группы 5, исправлено отдельным коммитом: правило «админ или
  сам пользователь» сравнивает `Subject` с любым `{id}` — на `DELETE /orders/{id}` в той же группе
  пользователь 42 удалил бы заказ 42. Doc говорит ставить такое правило только на маршруты, где `{id}` —
  пользователь.

Не делаем (§4): своя кривая пауз для `queue` и `httpmw`, свои теги `validate`. `auth` для gRPC — 35.13.

**Дефекты, найденные разбором** (группа 1):
- Шаблон gRPC разрешал `page_size` до 1000 (`lte: 1000`), а `page.New` молча режет до 100: клиент, для
  которого короткая страница — последняя, не видел остальных строк. Теперь `lte: 100`; тест
  `TestAddGRPCGeneratesProtoAndParsableHandler` сверяет границу с `page.MaxRowsPerPage`.
- `retry.Backoff.Next` обещал задержку «without jitter», а при `Jitter: 0.2` отдавал 800 мс вместо 1 с:
  брал случайную долю 0, то есть нижний край разброса. `queue` берёт паузу из `Next` — паузы очереди
  с `WithBackoff(retry.Backoff{Jitter: …})` были короче. Теперь `Next` считает без jitter; тест
  `TestBackoffNextIgnoresJitter`.

Вне пункта: `auditlog.QueryFilter.Validate` никто не вызывает, `auditrest` пропускает версии 0 и
отрицательные — в backlog (`docs/backlog/auditrest-versions-not-validated.md`).

### 35.9. Генератор: выбор брокера

**Сейчас.** `skit new --full` всегда собирает RabbitMQ: `BrokerConn dim.Provider[*rabbitmq.Conn]`
(`cmd/skit/templates/full/internal/app/deps/deps.go.tmpl:43`), конфиг, `docker-compose`. При этом
`skit add consumer --broker kafka` есть.

**Предложение.** Флаг `--broker rmq|kafka`; тип соединения не выходит из файла `broker.go`. Делать после
35.1 и 35.2.

**Разбор 2026-12-18.**
- RabbitMQ зашит в девяти местах шаблона: `deps/broker.go`, поле `BrokerConn dim.Provider[*rabbitmq.Conn]`
  в `deps/deps.go` (тип соединения уже вышел из `broker.go`), `Broker{User, Password, Host, Port}` в
  `config/opts.go`, пример в `server.go`, `docker-compose`, `.env.example`, `Makefile`, `README`, подсказки
  после `skit new`.
- `skit add consumer --broker kafka` есть, но подсказки зовут `kafka.Config{Brokers: a.d.Opts.Kafka.Brokers}`
  — такого конфига в сервисе нет; без флага всегда RabbitMQ, какой бы брокер ни был в проекте.
- `skit add event` нейтрален: `Topic` — exchange RabbitMQ или топик Kafka.
- Проба на `apache/kafka:3.9.1` без настроек (тот же образ, что в тестах SDK): с хоста доступна на
  `localhost:9092`; потребитель, запущенный раньше топика, не падает и получает сообщение; первая
  публикация в новый топик падает с `Unknown Topic Or Partition`, вторая через секунду проходит — очередь
  событий повторяет сама. Публикатор Kafka по умолчанию без ключа партиции: события одного агрегата могут
  разойтись по партициям; общего умолчания нет — в сообщении нет id агрегата.

**Решение 2026-12-18.**
- `skit new --full --broker rmq|kafka`, по умолчанию `rmq`; `--broker` без `--full` — ошибка.
- От брокера зависят только `deps/broker.go` и `config/broker.go` (`Broker` выходит из `opts.go`) — свой
  вариант на брокер. `deps.go` берёт тип соединения псевдонимом `BrokerConnection` из `broker.go`; у Kafka
  это `kafka.Config` — читателей потребители открывают сами. Потребитель подключается одной строкой для
  обоих: `Runnable(a.d.BrokerConn(ctx), …)`.
- Kafka: `BROKER_ADDRS` — список адресов, пусто — брокер выключен. SASL и TLS — комментарием, не полями.
- `docker-compose`: `apache/kafka:3.9.1` на 9092.
- `skit add consumer` без `--broker` берёт брокер проекта по импорту в `deps/broker.go`; явный флаг главнее.
- `gen-check`: второй сервис с `--broker kafka`.
- Не делаем `--broker none`: брокер и так выключается настройкой.

**Сделано 2026-12-18**, по skill `feature`, в `master`, без e2e.
- `skit new --full --broker rmq|kafka`: `deps/broker.go` и `config/broker.go` лежат в
  `templates/full-rmq/` и `templates/full-kafka/`, остальной шаблон общий; `docker-compose`, `.env.example`,
  `Makefile`, `README` и подсказки после `skit new` — по брокеру.
- `skit add consumer` без `--broker` берёт брокер сервиса. Если флаг называет другой брокер, подсказка
  подключает потребителя на своём соединении, а не на `BrokerConn`.
- TLS и vhost (п. 35.2, «Осталось») — комментарием в шаблоне: VHost и TLS у RabbitMQ, TLS и SASL у Kafka.
- simplify: убрано поле `Exchange` (`BROKER_EXCHANGE`) — его никто не читал, события идут в `event.Topic`;
  одна проверка брокера для `new` и `add consumer`; имя файла транспорта — из имени брокера; поле шаблона
  `BrokerPkg` вместо четырёх копий выбора `rabbitmq`/`kafka`.
- `gen-check`: второй сервис — на Kafka, с потребителем. В обоих сервисах тест компилирует строку
  подключения, которую печатает `add consumer`: `BrokerConn` сервиса подходит к `Runnable`. Потребитель
  RabbitMQ на Kafka-сервисе с ней не собирается — проверено мутацией.
- Живая проверка Kafka-сервиса: `docker compose` — postgres и kafka healthy, `migrate up`, `serve` с
  `BROKER_ADDRS=localhost:9092` — `/readyz` и `/hello` отвечают 200, воркеры событий запущены, в логе нет
  WARN и ERROR.
- code-review: `BROKER_ADDRS=` из `.env.example` go-flags разбирает в `[""]` — брокер включался с пустым
  адресом, и события уходили в dead letter вместо выключенного режима; `a:9092, b:9092` давал адрес с
  пробелом. `Broker.Brokers()` обрезает пробелы и пропускает пустые адреса, `Enabled` и подключение берут
  его. Тест сервиса `TestBrokerAddrs` на старом шаблоне падал.

### 35.10. Формат ошибок Google (AIP-193) для REST

Решение владельца, 2026-12-16: сейчас формат не меняем, перед релизом вернуться и рассмотреть этот
вариант ещё раз. Подробный план уже есть: research-errors.md §6, вопрос — там же Q1.

**Сейчас** REST отвечает `{"code":"not_found","detail":"widget 42 not found"}`. В формате Google:

```json
{"error":{"code":404,"status":"NOT_FOUND","message":"widget 42 not found","details":[]}}
```

**Зачем.** Это JSON-вид `google.rpc.Status` — той же модели, которой отвечает gRPC. У REST, gRPC и
шлюза были бы одни коды и одни детали. Часть для gRPC сделана в 35.3: поля ошибок уходят как
`google.rpc.BadRequest`.

**Решить.**
1. Формат по умолчанию или опцией? По умолчанию — ломает клиентов REST, поэтому только до v1.
2. Нужен ли `ErrorInfo` (`reason` + `domain`) в каждой ошибке? AIP-193 требует его обязательно.

**Стандарт.**
- AIP-193, с разделом «HTTP/1.1+JSON representation» — https://google.aip.dev/193
- `google.rpc.Status` — https://github.com/googleapis/googleapis/blob/master/google/rpc/status.proto
- коды — https://github.com/googleapis/googleapis/blob/master/google/rpc/code.proto
- детали — https://github.com/googleapis/googleapis/blob/master/google/rpc/error_details.proto
- ошибки в gRPC — https://grpc.io/docs/guides/error/

### 35.11. `grpcvalidate`: сообщения потоковых методов

Найдено code-review в 35.7, 2026-12-18; решение владельца — на будущее.

**Сейчас.** `grpcvalidate.Unary()` проверяет только запрос unary-вызова. Сообщения client-stream и bidi
методов не проверяет никто: обработчик, который верит `.proto`, сохранит пустую строку при `min_len = 1`.
Так было и с прежним `grpcserver.WithProtoValidate`; doc пакета теперь говорит об этом прямо.

**Предложение.** `grpcvalidate.Stream() grpc.StreamServerInterceptor`: обёртка `grpc.ServerStream`, чей
`RecvMsg` проверяет каждое принятое сообщение и возвращает `errs.InvalidArgument` с полями. Подключается
через `grpcserver.WithStreamInterceptors`. Ничего не ломает.

### 35.12. `dedup`: Redis в подпакет

Найдено simplify в 35.7, 2026-12-18; решение владельца — на будущее.

**Сейчас.** Хранилища в памяти и в Redis — в одном пакете (`dedup/new.go`, `dedup/redis.go`), поэтому
сервис с `mem://` несёт go-redis — около 2,5 МБ, как было у `lock` (35.7). `scripts/lint-deps.sh` явно
разрешает `dedup` тянуть go-redis, так что исключение видно.

**Сложнее, чем `lock`.** Интерфейс хранилища закрыт (`dedup/dedup.go:177`), а `dedup.New(uri)` выбирает
хранилище по схеме URI (`mem://`, `redis://`). Подпакету `dedupredis` нужен открытый или внутренний
интерфейс хранилища, а `redis://` уходит из `New`. Ломает API.

### 35.13. `auth` для gRPC

Найдено разбором 35.8, 2026-12-18; решение владельца — на будущее.

**Сейчас.** `auth` есть только для HTTP и `rest`: `BearerToken` читает `*http.Request`, интерсептора gRPC
нет. В skit-x REST-запись виджетов закрыта `auth.Guard`, а gRPC-методы `CreateWidget`, `UpdateWidget` и
`DeleteWidget` открыты.

**Предложение.** Интерсептор `auth`, который берёт токен из метаданных `authorization` (так их передаёт и
grpc-gateway), проверяет его тем же `Verifier` и кладёт `Principal` в контекст; роли — как у `Guard`.

### 35.14. Шаблон и skit-x: свой closer, очистка при сбое `InitDeps`

Найдено simplify группы 6 из 35.8, 2026-12-18; решение владельца — делать. Вместе с пунктом бэклога
`docs/backlog/initdeps-failure-skips-cleanup.md`: те же места.

**Сейчас.**
- Сгенерированный сервис знает только глобальный closer: `initDeps` зовёт `app.InitDeps`, `server.New`
  на ошибке опции — `closer.CloseSync()`
  (`cmd/skit/templates/full/internal/app/server/server.go.tmpl:56`, `:169`); в skit-x так же, и ещё
  `closer.Add(gw.Close)` (`skit-x/internal/app/server/server.go:228`). Свой closer из 35.8 (поле `Closer`
  в `app.RunConfig`, `app.InitDepsWith`) там не применить.
- Интеграционные тесты skit-x — шесть, каждый зовёт `server.Handler` или `server.GRPCServer` — регистрируют
  очистку в глобальном closer, и его никто не закрывает: пулы БД висят до конца прогона. Закрыть
  глобальный в каждом тесте нельзя: он закрывается раз за процесс.
- Бэклог: паника инициализатора роняет `app.InitDeps` без очистки уже созданного, а ошибку `initDeps`
  шаблон возвращает без `CloseSync`.

**Предложение.**
- `server.New`, `Handler`, `GRPCServer` в шаблоне и skit-x берут свой `*closer.Closer` (или создают его
  и отдают `Close` вызывающему) и передают его в `app.InitDepsWith`, `app.RunConfig.Closer` и на ошибку
  опции; тест закрывает его в `t.Cleanup`.
- `app.InitDeps` перехватывает панику инициализатора и возвращает её ошибкой; шаблон закрывает closer и
  на ошибке `initDeps`.
- skit-x: `auditbus.Register` — из инициализатора в опцию или runnable, чтобы `InitDeps` ничего не
  разрешал.

**Разбор 2026-12-18.**
- Проба skit-x: `serve` при недоступном Postgres через 30 с падает паникой — `initAuditLog` →
  `c.AuditLog(ctx)` → `c.DB(ctx)` → `dim/resource.go:76`. В логе три сообщения, ни одного `closing`:
  `tel.Shutdown` из уже прошедшего `initTelemetry` не вызван.
- Проба шаблона: RabbitMQ-сервис при недоступном брокере — `initTelemetry` и `initStore` успели
  зарегистрировать очистку, `initBroker` вернул ошибку, `New` отдал её без `CloseSync`; ни одного
  `closing`.
- Перехват паники в `app.InitDeps` закрыл бы только инициализаторы. Опции `server.New` в skit-x тоже
  разрешают провайдеры с БД: `WithWorkers` — `a.d.WidgetImport(ctx)` (`server.go:129`), консьюмеры —
  `a.d.DB(ctx)` (`:169`, `:190`), маршруты — `d.AuditLog(ctx)` (`routes.go:90`). Без `auditbus.Register` в
  инициализаторе `serve` при недоступной БД упал бы паникой уже в опциях, так же без очистки. Очищать
  надо на любом сбое всего `New`.
- `app.Run` и `app.RunCommand` закрывают closer в `defer` — на панике тоже. Без очистки остаётся только
  путь `server.New`.
- Ещё одна утечка шаблона: `GRPCGateway` строит `grpcgateway.New`, но соединение gRPC шлюза никто не
  закрывает (`templates/grpc/grpc_bootstrap.go.tmpl:79`); skit-x закрывает его через `closer.Add(gw.Close)`.
- `auditbus.Register(bus, rec auditlog.Recorder)`: `Recorder` — интерфейс с одним `Record`. В опцию его
  не перенести без потери аудита: команда `worker` тоже создаёт виджеты (импорт), а опции маршрутов у неё
  нет.

**Решение 2026-12-19.**
- Closer сервиса — у вызывающего: `server.New(ctx, c, opts, log, options...)`, `server.Handler(ctx, c, …)`
  (в skit-x и `GRPCServer`). `run` создаёт `closer.New()` и отдаёт его `New` и `app.RunConfig.Closer`;
  тест закрывает свой в `t.Cleanup`. Шлюз gRPC регистрирует `gw.Close` в нём же.
- `New` закрывает closer в `defer` на любом сбое — ошибке или панике, в инициализаторе или опции; паника
  идёт дальше со стеком. `app.InitDeps` паник не перехватывает, в doc — «закрывайте в defer».
- skit-x: `auditbus.Register` остаётся в `initAuditLog` с ленивым recorder — `AuditLog` разрешается при
  первом событии.

**Сделано 2026-12-19**, по skill `feature`, без e2e; skit-x — без коммита, его коммитит владелец.
- Шаблон и skit-x: `server.New(ctx, c, …)`, `Handler(ctx, c, …)`, в skit-x и `GRPCServer`. `run` создаёт
  `closer.New()` и отдаёт его `New` и `app.RunConfig.Closer`; тесты (harness `rest-test`, интеграционные
  skit-x, unit `server`) закрывают свой в `t.Cleanup`. `New` закрывает closer на любом сбое — ошибке или
  панике — и отказывает nil-closer. `run` закрывает в конце и глобальный closer: его наполняет
  `closer.Add`, как учат doc `dim` и `grpcgateway` (code-review).
- Шлюз gRPC шаблона закрывал соединение никогда — теперь `AddNamed("grpc gateway", gw.Close)`; в логе
  остановки skit-x `closing grpc gateway`.
- skit-x: ленивый recorder аудита. Строит `AuditLog` первый, кто его разрешит: маршруты аудита на старте
  `serve`/`http` или первое событие у `worker`. Сборка идёт без отмены контекста события — `dim` хранит
  провал навсегда (simplify). Unit-тесты `server` skit-x теперь собирают приложение через `New`.
- SDK: doc `app.InitDeps` — паника инициализатора идёт дальше, закрывайте в `defer`; примеры пакета `app`
  закрывают в `defer`, а не только на ошибке.
- Тесты, красные на старом коде: `TestNewClosesOnFailure` (сбой инициализатора и паника опции),
  `TestNewRefusesNilCloser`, skit-x `TestInitAuditLogConnectsToNothing`,
  `TestLazyRecorderBuildsWithoutCancel`.
- Пробы после: skit-x при недоступном Postgres — паника теперь в опциях (`Install`), но до неё закрыты
  Dedup, Translator, Store; RabbitMQ-сервис при недоступном брокере — `closing Store`.
- Пункт бэклога `initdeps-failure-skips-cleanup` закрыт и удалён.
- code-review: `skit add grpc` и `skit add rest-test` в сервисе от прежнего skit не собираются — нет
  `a.closer`, у `Handler` новый параметр. Не исправлено: сервис после `skit new` — код владельца, шаблоны
  модулей следуют текущему; переход — в сообщении коммита.
- code-review: `projectBroker` из 35.9 брал первый импорт адаптера — RabbitMQ-сервис с издателем Kafka
  получал Kafka-потребителя. Исправлено отдельным коммитом: брокер — по типу `BrokerConnection`.

---

## 4. Решили бы не делать

Предлагаю зафиксировать, чтобы не возвращаться:

- **Публичный интерфейс хранилища `queue`.** 7–8 методов, замороженных навсегда. Другой источник задач —
  `worker.Steps[T]`; домен и так объявляет свой `Schedule(ctx, v) error`. Второе хранилище (SQLite, MySQL) —
  за внутренним интерфейсом, когда понадобится (research-techdebt.md, «`queue` только на Postgres»).
- **Своё хранилище `dedup`.** Интерфейс есть, но закрыт (`dedup/dedup.go:177`). Postgres — подпакетом по
  потребности (research-techdebt.md).
- **Абстракции над `slog`, Prometheus и OpenTelemetry.** Это стандарты; точки расширения у них свои:
  `slog.Handler`, `prometheus.Registerer`, `trace.TracerProvider`.
- **Связь `httpclient` → `middleware`** (решено 2026-12-18, 35.7): одна функция `Method`, замер — 0 МБ и
  3 пакета. Переносить незачем.
- **Своя кривая пауз для `queue` и `httpmw`** (решено 2026-12-18, 35.8): фиксированная пауза уже
  выражается через `retry.Backoff{Base: d, Max: d}`, своих кривых никто не просил.
- **Свои теги `validate`** (решено 2026-12-18, 35.8): validator разрешает регистрировать теги только до
  первой проверки, иначе гонка. Своё правило пишется в `Validate() error` модели обычным кодом.
- **Интерфейсы для `router`, `config`, `dim`, `settings`, `partition`.** Их проще не использовать, чем
  подменять: от них почти ничего не зависит.
- **Хранилище `auditlog` не на Postgres** (решено 2026-12-18, 35.5): `ErrVersionExists` вместо ошибки
  `dbx`, необязательный интерфейс для `Compact`, другой тип `ID`, своё имя таблицы. Работаем только через
  `dbx` и Postgres, а каждое из них меняет контракт `Store`.

## 5. Порядок

1. Дефект 1 из 35.5 — сделан 2026-12-16.
2. 35.1, 35.2 и 35.3 — сделаны 2026-12-16, 35.4 — 2026-12-17.
3. 35.5 — сделан 2026-12-18 (v0.24.0).
4. 35.6 — сделан 2026-12-18 (v0.25.0).
5. 35.7 — сделан 2026-12-18 (v0.26.0). 35.8 — сделан 2026-12-18, шестью группами.
6. 35.9 — сделан 2026-12-18.
7. 35.10 — перед релизом решить, берём ли формат Google.
8. 35.11, 35.12, 35.13 — на будущее, когда понадобятся.
9. 35.14 — сделан 2026-12-19.
