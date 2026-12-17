# research-errors.md — ошибки для клиента: problem+json и Google AIP-193

Исследование 2026-12-10. Вопрос: как skit отдаёт ошибки клиентам по REST, gRPC и через
gRPC-gateway; насколько это близко к стандартам — RFC 9457 (problem+json) и Google AIP-193;
сколько работы, чтобы приблизиться к ним и сделать обработку ошибок единой для HTTP и gRPC.

**Статус.** Ничего не решено: всё ниже — разбор и предложения. Открытые вопросы — §10.
Дефекты, найденные по ходу, — §4; их стоит исправить при любом выборе формата.

**Откуда пришли.** Разбор идемпотентности в `Mi7teR/payment-gateway` (`internal/storage/postgres`)
привёл к IETF-черновику `Idempotency-Key`, а его примеры ошибок — к problem+json. Дальше разговор
перешёл на skit.

---

## 1. Исходная точка

### 1.1. `errs.Error` и его кодирование

- Один тип ошибки `errs.Error`: `Code` (17 кодов, значения совпадают с gRPC), `CodeStr`, `Title`,
  `Message`, `Fields`, а также скрытые от клиента `Args` и `MessageID` (`json:"-"`,
  `errs/errs.go:23`, `errs/errs.go:28`).
- `Encode` (`errs/errs.go:120`) отдаёт `{"code","title","detail","fields"}` с типом
  `application/json` (`errs/errs.go:127`). `detail` очищается от секретов (`Sanitize`).
- `HTTPStatus` — таблица `httpStatus` (`errs/codes.go:51`).
- Ошибки полей: `FieldErrors.Err` и `NewFieldError` (`errs/fields.go:31`, `errs/fields.go:43`),
  заголовок всегда `data validation error` (`errs/fields.go:5`). `validate` пишет в поле путь
  (`items[1].name`) и тег (`required`) (`validate/validate.go:36`).

### 1.2. Где ошибка превращается в ответ

**Через `errs.Encode`** — одно место, тип содержимого везде берётся из него:

- `rest.Respond` и `rest.writeError` (`rest/rest.go:132`, `rest/rest.go:145`);
- `auth.writeErr` (`auth/middleware.go:92`, вызов `Encode` на строке 93);
- ETag-middleware передаёт тип дальше (`rest/mid/etag.go:35`);
- `mid.Errors`, `MaskInternal`, `Panics`, `LocalizeErrors` работают с `*errs.Error` до кодирования.

**В обход `errs`:**

- `middleware.Panics` — голый 500 с пустым телом (`middleware/panic.go:45`);
- 404 и 405 — стандартный `ServeMux`, `text/plain` (`404 page not found`); 404 меняется через
  `Router.NotFoundHandler` (из `routegroup`), 405 — нет;
- `grpcgateway` — обработчик ошибок grpc-gateway по умолчанию: `{"code":5,"message":…,"details":[]}`,
  где `code` — номер gRPC, а не HTTP (`grpcgateway/grpcgateway.go:86`);
- запасной `http.Error` при сбое `Encode` (`auth/middleware.go:95`) — несущественно.

**gRPC:** `toStatus` (`grpcserver/interceptors.go:92`) превращает ошибку в
`status.Error(code, Sanitize(message))` и больше ничего (`grpcserver/interceptors.go:97`); для
потоков — `errorMapStream` (`grpcserver/interceptors.go:152`).

### 1.3. Что уже общее и что расходится

Ядро общее: один тип, одни 17 кодов, одна таблица перевода в HTTP; обработчики обоих
транспортов возвращают `errs` (REST — как `ResponseEncoder`, gRPC — как `error`).

|                                | REST              | gRPC       | gateway        |
| ------------------------------ | ----------------- | ---------- | -------------- |
| Код                            | ✓                 | ✓          | ✓ (номер gRPC) |
| Ошибки полей                   | ✓ `fields`        | ✗ теряются | ✗ теряются     |
| Машинная причина (`MessageID`) | ✗ скрыта          | ✗          | ✗              |
| Скрытие внутренних сообщений   | ✓ `MaskInternal`  | ✗          | ✗              |
| Перевод                        | ✓ поверх `detail` | ✗          | ✗              |
| ID запроса                     | заголовок         | ✗          | заголовок      |
| Формат тела                    | свой JSON         | `Status`   | голый `Status` |

---

## 2. Внешние образцы

### 2.1. RFC 9457 — problem+json

RFC 9457 «Problem Details for HTTP APIs» (июль 2023, заменил RFC 7807; Nottingham, Wilde, Dalal).
Тип содержимого `application/problem+json`. Поля:

| поле       | смысл                                                                                                                                        |
| ---------- | -------------------------------------------------------------------------------------------------------------------------------------------- |
| `type`     | URI типа проблемы — **главный идентификатор**; по нему клиент различает ошибки. По умолчанию `about:blank` — «смысла сверх HTTP-статуса нет» |
| `title`    | короткое описание **типа**; не меняется от случая к случаю (кроме перевода)                                                                  |
| `status`   | HTTP-код; должен совпадать с кодом ответа                                                                                                    |
| `detail`   | описание **этого случая** для человека; клиенту не разбирать                                                                                 |
| `instance` | URI конкретного случая                                                                                                                       |

Свои поля (расширения) разрешены, клиент обязан игнорировать незнакомые. RFC 9457 добавил к
RFC 7807 реестр IANA «HTTP Problem Types» и способ вернуть несколько ошибок: массив с `detail` и
`pointer` (JSON Pointer).

Где используется:

- **Spring Framework 6** — `ProblemDetail`, `ErrorResponse`, `ErrorResponseException`,
  `ResponseEntityExceptionHandler`; тексты — через `MessageSource` (`problemDetail.title.<Exception>`).
  **Spring Boot 3** — `spring.mvc.problemdetails.enabled=true` (WebFlux — `spring.webflux.…`),
  по умолчанию выключено, покрывает только исключения Spring MVC; `/error` остаётся в старом
  формате. До Spring 6 — Zalando `problem-spring-web`.
- **ASP.NET Core** — `ProblemDetails`, `ValidationProblemDetails`; с .NET 7 `AddProblemDetails()`,
  `Results.Problem()`; 400 от `[ApiController]` по умолчанию в этом формате.
- **Micronaut** — модуль `micronaut-problem-json`; **Quarkus** — стороннее расширение
  `quarkus-resteasy-problem`.
- **Go** — в стандартной библиотеке нет; **Huma** отдаёт ошибки по RFC 9457 по умолчанию
  (`huma.ErrorModel`); в chi/echo/gin пишут вручную.
- **Python** — Connexion по умолчанию; в FastAPI и DRF — только сторонние пакеты.
- **PHP** — API Platform; Laminas/Mezzio (`mezzio-problem-details`).
- **Протоколы IETF** — ACME (RFC 8555, Let's Encrypt): все ошибки — problem documents с типами
  `urn:ietf:params:acme:error:…`; черновик `Idempotency-Key` (§2.3).
- **Гайдлайны** — Zalando RESTful API Guidelines: MUST.

Свои форматы у крупных API: Google (`google.rpc.Status`, §2.2), Microsoft REST API Guidelines
(`{"error":{"code","message","target","details","innererror"}}`), Stripe и GitHub (свои конверты).

### 2.2. Google AIP-193

Модель — `google.rpc.Status` (`code`, `message`, `details`), коды — `google.rpc.Code`.

**Два JSON-вида одной модели:**

- публичные REST API Google:
  `{"error":{"code":404,"message":"…","status":"NOT_FOUND","details":[…]}}` — `code` = HTTP-код,
  `status` = имя из перечисления;
- grpc-gateway v2 по умолчанию: `{"code":5,"message":"…","details":[]}` — `Status` как есть,
  `code` = номер gRPC.

**Детали** (`google/rpc/error_details.proto`): `ErrorInfo{reason, domain, metadata}`,
`BadRequest{field_violations[{field, description, reason, localized_message}]}`,
`LocalizedMessage{locale, message}`, `RetryInfo{retry_delay}`, `Help{links[{description, url}]}`,
`RequestInfo{request_id, serving_data}`, `ResourceInfo`, `PreconditionFailure`, `QuotaFailure`,
`DebugInfo` (только внутри). Путь поля: в proto `email_addresses[0].email`, в JSON — тот же в
camelCase `emailAddresses[0].email`. В JSON каждая деталь — `Any` с `@type`
(`type.googleapis.com/google.rpc.ErrorInfo`).

**Правила AIP-193** (обновлён 2024-10-18):

- MUST `google.rpc.Status` и канонические коды.
- **MUST `ErrorInfo` в каждой ошибке**: кодов ~20, они не различают ошибки, а в сообщениях
  есть подстановки.
- `reason` — UPPER_SNAKE, `[A-Z][A-Z0-9_]+[A-Z0-9]`, ≤ 63; коротко (хорошо `NO_STOCK`, плохо
  `ERROR`); одна ошибка — одна пара `reason`+`domain`, разные ошибки — разные пары.
- `domain` — глобально уникален, обычно имя сервиса (`pubsub.googleapis.com`); для общей
  инфраструктуры — общий (`googleapis.com`).
- Ключи `metadata` — `[a-z][a-zA-Z0-9-_]+`, ≤ 64, лучше lowerCamelCase; единицы — в ключе.
- **Всё, что подставлено в `message` или `LocalizedMessage`, MUST быть в `metadata`.**
- `reason` и `domain` не меняются; `metadata` только растёт (ключи не исчезают).
- `message` — для разработчика, SHOULD на английском. Если RPC всегда отдавал `ErrorInfo`,
  `message` может меняться; для уже существующих RPC без `ErrorInfo` — MUST не меняться.
- `LocalizedMessage`: `locale` и `message` MUST заполнены; без запрошенного языка — `en-US`.
- `Help`: MUST, когда не хватает контекста; `url` абсолютный; `description` — простой текст;
  ссылки публичных сервисов доступны без авторизации.
- Каждый тип детали — не больше одного раза.
- Права проверяются раньше существования: нет прав — `PERMISSION_DENIED` (403) независимо от того,
  есть ли ресурс.
- Частичных ошибок не делать.

### 2.3. Idempotency-Key: Stripe и IETF

Контекст, из которого пришёл разговор.

- **IETF** `draft-ietf-httpapi-idempotency-key-header-09` (2026-11-21; Jena, Dalal, Tishkin; всё
  ещё Internet-Draft). Значение заголовка — строка Structured Fields (в кавычках), рекомендуется
  UUID; методы `POST`, `PATCH`; fingerprint тела — MAY. Ошибки (SHOULD): нет ключа — 400 со ссылкой
  на документацию; тот же ключ с другим телом — 422; запрос ещё выполняется — 409. В примерах —
  `application/problem+json`. Срок жизни ключей сервис SHOULD опубликовать.
- **Stripe** — ключ до 255 символов, UUID v4; результат сохраняется после начала выполнения,
  включая 500; ошибки валидации и конфликт параллельных запросов не сохраняются; другие параметры
  под тем же ключом — ошибка; ключи можно удалять через 24 часа. API v2 доводит упавшую работу до
  конца при повторе.

---

## 3. Как skit соотносится с образцами

### 3.1. С problem+json

| RFC 9457       | skit                                                     |
| -------------- | -------------------------------------------------------- |
| `type`         | нет; ближе всего `code`                                  |
| `title`        | `Title`, необязательный, задаётся по месту (`WithTitle`) |
| `status`       | нет в теле                                               |
| `detail`       | `Message` под тегом `detail` — очищается и переводится   |
| `instance`     | нет                                                      |
| расширения     | `code`, `fields`                                         |
| `Content-Type` | `application/json`                                       |

Имена `title` и `detail` уже совпадают с RFC.

### 3.2. С Google

**Классификация совпадает полностью.** 17 кодов с теми же числами; таблица `httpStatus`
(`errs/codes.go:51`) совпадает с таблицей `google/rpc/code.proto` по всем строкам: `Canceled` → 499,
`FailedPrecondition` и `OutOfRange` → 400, `Aborted` и `AlreadyExists` → 409, `DataLoss` → 500.
Синтаксис пути поля тот же (`items[1].name`).

| Понятие          | Google                                     | skit                           |
| ---------------- | ------------------------------------------ | ------------------------------ |
| Класс            | `"status":"NOT_FOUND"`                     | `"code":"not_found"`           |
| Сообщение        | `message`: английский, не переводится      | `detail`: переводится на месте |
| Перевод          | `LocalizedMessage`                         | заменяет `detail`              |
| Машинная причина | `ErrorInfo.reason` + `domain`, обязательна | `MessageID` — есть, но скрыт   |
| Параметры        | `ErrorInfo.metadata`                       | `Args` — есть, но скрыты       |
| Поля             | `BadRequest.field_violations`              | `fields`                       |
| Заголовок        | нет                                        | `title`                        |
| Повтор           | `RetryInfo`                                | нет                            |
| Документация     | `Help`                                     | нет                            |
| ID запроса       | `RequestInfo`                              | нет в теле                     |

Различие по сути: у Google машинный идентификатор конкретной ошибки обязателен и уходит клиенту,
у skit он есть (`MessageID`), но служит только ключом перевода. Клиент skit не отличит «виджет не
найден» от «заказчик не найден» — оба `not_found`, разница только в переводимом тексте.

**Итог: skit думает как Google, а говорит почти как problem+json.**

### 3.3. `MessageID` — общее понятие для обоих форматов

|                                  | problem+json                                  | Google                     |
| -------------------------------- | --------------------------------------------- | -------------------------- |
| `MessageID` = `widget.not_found` | `type: https://docs…/errors/widget.not_found` | `reason: WIDGET_NOT_FOUND` |
| `Args`                           | расширения                                    | `ErrorInfo.metadata`       |
| `Fields`                         | расширение `fields`                           | `BadRequest`               |
| перевод                          | `detail` + `Content-Language`                 | `LocalizedMessage`         |

Модель одна; формат на проводе — отдельное решение (Q1).

---

## 4. Дефекты и расхождения

Исправлять при любом выборе формата. Пункты 1–4 закрыты 2026-12-16 через `errs.Policy`
(research-extensibility.md, 35.3).

1. **gRPC теряет ошибки полей.** `toStatus` (`grpcserver/interceptors.go:97`) отдаёт только код и
   сообщение; у `FieldErrors.Err` сообщение всегда `validation failed`. Клиент gRPC и gateway
   получает `{"code":3,"message":"validation failed","details":[]}` без полей.
2. **gRPC не скрывает внутренние сообщения.** В REST `MaskInternal` (`rest/mid/mask.go:39`)
   подменяет их на `internal server error`; в gRPC уходит исходное сообщение, очищенное только от
   секретов, и через gateway попадает к HTTP-клиенту.
3. **protovalidate склеивается в строку** (`grpcserver/validate.go:36`) вместо полей.
4. **В gRPC нет перевода** — `LocalizeErrors` только в REST.
5. **Два формата в одном сервисе:** REST — свой JSON, gateway — `google.rpc.Status`.
6. **Ответы мимо `errs`:** голый 500 из `middleware.Panics` (`middleware/panic.go:45`), текстовые
   404/405 от `ServeMux`; при превышении `SizeLimit` — 400 `read request body: http: request body
too large` (`rest/rest.go:221`) вместо 413.
7. **`error_code` против `code`.** Успешный конверт — `{"error_code":"ok","data":…}`
   (`rest/result.go:55`), ошибка — поле `code`. Клиент, читающий `error_code`, в ошибке его не
   найдёт; в успехе он всегда `ok`.
8. **`MessageID` в двух стилях:** `auth.required`, `auth.missing_token` и `widget_not_found`.
9. **`MessageID` и `Args` скрыты** от клиента (`json:"-"`) — см. §3.2.
10. **Закрыто: пакет отдельной спецификации удалён из skit.** Он отдавал успех в своём формате, а
    ошибки — в формате `errs`. Вместо него — раздел «Your own format of responses and errors» в
    `rest/doc.go` и пример `Example_ownFormat` (`rest/router/example_format_test.go`): сервис
    подключает любой формат снаружи через `rest.ResponseEncoder`, `rest.Decoder` и внешний
    `rest.MidFunc` для ошибок.

    Что остаётся неудобным для своего формата: `FieldError` не знает, пришло поле из тела или из
    параметров запроса; `rest.Decode` отдаёт ошибку разбора только строкой (`rest/rest.go:225`);
    сбой `Encode` уходит в формате `errs`, мимо `MaskInternal`, лога и метрики
    (`rest/rest.go:134`).

---

## 5. Вариант A — problem+json

### 5.1. Что меняется

Одно место — `Encode` (`errs/errs.go:120`): отдельная структура тела, поля `type` и `status`,
тип `application/problem+json`. Существующие поля сохраняются, поэтому клиенты, читающие поля,
не ломаются (тест `skit-x` `internal/tests/widget_i18n_auth_test.go` читает только `detail`).

```go
// problem is the RFC 9457 wire form of an *Error.
type problem struct {
	Type   string      `json:"type"`
	Title  string      `json:"title"`
	Status int         `json:"status"`
	Detail string      `json:"detail"`
	Code   string      `json:"code"`             // extension: stable code
	Fields FieldErrors `json:"fields,omitempty"` // extension: invalid fields
}
```

До и после:

```http
HTTP/1.1 400 Bad Request
Content-Type: application/json

{"code":"invalid_argument","title":"data validation error","detail":"validation failed","fields":[{"field":"name","error":"required"}]}
```

```http
HTTP/1.1 400 Bad Request
Content-Type: application/problem+json

{"type":"https://docs.example.com/errors/validation","title":"data validation error","status":400,"detail":"validation failed","code":"invalid_argument","fields":[{"field":"name","error":"required"}]}
```

### 5.2. Решения

1. **Гранулярность `type`.** По умолчанию — один тип на `Code` (17 типов; больше, чем
   `about:blank`: 400 дают и `invalid_argument`, и `failed_precondition`, и `out_of_range`);
   доменные — через `WithType` или из `MessageID` (§3.3). Базовый URI — настройка сервиса; в `errs`
   это была бы первая глобальная настройка, а пакет сейчас без состояния и только на stdlib.
2. **Смысл `title`.** По RFC он один на тип. `WithTitle` сейчас ставят по месту (пример в
   документации `errs` — `widget not found`). Решение: `title` по умолчанию из кода; свой —
   только вместе со своим `type`. Ошибкам полей — собственный тип `validation`.
3. **`fields` или `errors` с `pointer`.** Оставить `fields` расширением: `NewFieldError("page")`,
   `"cursor"`, `"order_by"` — параметры запроса, JSON Pointer к ним не подходит; пути `validate`
   — не JSON Pointer.
4. Необязательно: `instance` или `trace_id`, `Content-Language` из `LocalizeErrors`, перевод
   `title`.

### 5.3. Объём

| Объём         | Что                                                                                                                                                                                                                                                       | Оценка       |
| ------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------ |
| Ядро          | `Encode`, `WithType`, тип `validation`, документация `errs`, README                                                                                                                                                                                       | ~50–80 строк |
| Тесты         | `errs/errs_test.go:54` (тип содержимого); `// Output:` в 7 примерах: `errs/example_test.go`, `errs/fields_test.go`, `rest/example_test.go`, `rest/mid/example_test.go`, `rest/router/example_test.go`, `auth/example_test.go`, `validate/example_test.go` | механика     |
| Единый формат | `middleware.Panics`, 404/405 в `rest/router`, 413                                                                                                                                                                                                         | 3 места      |
| gateway       | `runtime.WithErrorHandler`: `status` → `errs` → problem                                                                                                                                                                                                   | изолированно |
| Бонус         | `httpclient`: problem+json соседа → `*errs.Error`                                                                                                                                                                                                         | по желанию   |

Не затрагивает: шаблоны CLI (`cmd/skit/templates/rest-test`) проверяют только коды;
`httpclient.DoJSON` не смотрит тип содержимого ошибок.

**Риск:** смена `Content-Type` — клиент со строгой проверкой `== "application/json"` перестанет
разбирать ошибки. Выпускать отдельным релизом с заметкой.

---

## 6. Вариант B — Google AIP-193

### 6.1. Целевой формат

```json
{
  "error": {
    "code": 404,
    "message": "widget 42 not found",
    "status": "NOT_FOUND",
    "details": [
      {
        "@type": "type.googleapis.com/google.rpc.ErrorInfo",
        "reason": "WIDGET_NOT_FOUND",
        "domain": "widgets.example.com",
        "metadata": { "id": "42" }
      },
      {
        "@type": "type.googleapis.com/google.rpc.LocalizedMessage",
        "locale": "ru",
        "message": "виджет 42 не найден"
      },
      {
        "@type": "type.googleapis.com/google.rpc.RequestInfo",
        "requestId": "4bf92f3577b34da6a3ce929d0e0e4736"
      }
    ]
  }
}
```

Ошибка валидации — `BadRequest` вместе с обязательным `ErrorInfo`:

```json
{
  "@type": "type.googleapis.com/google.rpc.BadRequest",
  "fieldViolations": [
    {
      "field": "items[1].name",
      "description": "required",
      "reason": "REQUIRED"
    }
  ]
}
```

Ловушка: `status` брать из `google.golang.org/genproto/googleapis/rpc/code`. `strings.ToUpper` из
имён skit даст `CANCELED`, а в перечислении Google `CANCELLED`; `codes.Code.String()` в grpc-go
даёт `Canceled`.

### 6.2. План

**Шаг 1. Путь gRPC** — исправление дефектов §4.1–4.3, совместимость не ломает.

- `toStatus`: детали через `status.WithDetails` — `ErrorInfo`, `BadRequest` из `Fields`,
  `LocalizedMessage`, `RetryInfo`, `RequestInfo`. `errdetails` — в модуле
  `google.golang.org/genproto/googleapis/rpc`, он уже в прямых зависимостях (`go.mod:47`).
- Скрывать внутренние сообщения, как `MaskInternal`.
- Запасной `ErrorInfo` (reason = имя кода) и для статусов, которые `toStatus` пропускает без
  изменений.
- protovalidate → `FieldErrors`: у `protovalidate.ValidationError` есть нарушения с путём поля и
  `rule_id`; `rule_id` даёт `reason` поля (`string.min_len` → `STRING_MIN_LEN`).
- Обратное `FromStatus(err)` → `*errs.Error` для вызовов соседних сервисов. Живёт не в `errs`
  (там только stdlib), а в `grpcserver` или отдельном пакете.

```go
func toStatus(err error, o statusOptions) error {
	if _, ok := status.FromError(err); ok {
		return err
	}
	e := errs.From(err)
	msg := errs.Sanitize(e.Message)
	if o.maskInternal && e.HTTPStatus() >= http.StatusInternalServerError {
		msg = "internal error"
	}
	details := []protoadapt.MessageV1{&errdetails.ErrorInfo{
		Reason:   e.Reason(),
		Domain:   o.domain,
		Metadata: e.Metadata(),
	}}
	if len(e.Fields) > 0 {
		details = append(details, badRequest(e.Fields))
	}
	st, derr := status.New(codes.Code(e.Code), msg).WithDetails(details...)
	if derr != nil {
		return status.Error(codes.Code(e.Code), msg)
	}
	return st.Err()
}
```

Набросок: сигнатуру `WithDetails` сверить с версией grpc-go.

**Шаг 2. Модель `errs`** — только добавления.

| Нужно Google       | В `errs`                                                                                                                                                                      |
| ------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `reason`           | из `MessageID`: верхний регистр, `.` → `_`; `WithReason`; без причины — имя кода                                                                                              |
| `metadata`         | `Args` → `map[string]string`, проверка ключей                                                                                                                                 |
| `domain`           | не в `errs` — в настройке кодировщика (из `service.name` ресурса OTel)                                                                                                        |
| `LocalizedMessage` | `TranslateError` (`i18n/i18n.go:131`) пишет перевод в новые `Localized` и `Locale`, а не поверх `Message`; `Encode` для совместимости отдаёт в `detail` перевод, если он есть |
| `reason` поля      | `FieldError.Reason` из тега `validate` (`required` → `REQUIRED`)                                                                                                              |
| `RetryInfo`        | `WithRetryDelay(d)`; в REST — ещё и `Retry-After`                                                                                                                             |
| `Help`             | `WithHelp(description, url)`, URL абсолютный                                                                                                                                  |
| `RequestInfo`      | не хранить: кодировщик берёт из контекста (`middleware/requestid.go:31`)                                                                                                      |

**Шаг 3. Конверт для gateway.** Свой `runtime.WithErrorHandler` в `muxOpts`
(`grpcgateway/grpcgateway.go:86`): `{"error":{…}}`, HTTP-код, имя из перечисления, `details`
через protojson (`@type`, camelCase), `Retry-After` из `RetryInfo`. Плюс
`runtime.WithStreamErrorHandler` для потоковых RPC. Ошибки маршрутизации gateway по умолчанию идут
через основной обработчик.

**Шаг 4. Конверт для REST.** Встраивать в `rest.Respond` (`rest/rest.go:132`), а не в
`errs.Encode`: для `domain`, `RequestInfo` и языка нужен контекст запроса. Туда же —
`auth.writeErr`. Кодировщик — отдельный пакет (ему нужны protobuf и protojson), общий для REST и
gateway: тела совпадают по построению. Формат меняется несовместимо (`code` → `status`, `detail` →
`message`, `fields` → `details`, `title` пропадает; тест `skit-x` на переведённый `detail`
сломается) — включать опцией роутера.

**Шаг 5. Причины как контракт.**

- Каталоги i18n уже перечисляют все `MessageID` — это реестр `reason`. Тест: каждый
  `WithMessageID` в коде есть в каталоге и после преобразования подходит под регулярку.
- Один стиль `MessageID` (§4.8).
- Значения из сообщения дублируются в `WithArgs`; вспомогательная функция, чтобы не писать
  дважды.
- Документировать: `reason` + `domain` — часть API, ключи `metadata` только добавляются.

### 6.3. Объём

| Шаг        | Файлы                                                                                                           | Код, строк | Ломает                                           |
| ---------- | --------------------------------------------------------------------------------------------------------------- | ---------- | ------------------------------------------------ |
| 1. gRPC    | `grpcserver/interceptors.go`, `grpcserver/grpcserver.go`, `grpcserver/validate.go`, новый файл для `FromStatus` | 150–200    | нет; меняется только сообщение внутренних ошибок |
| 2. `errs`  | `errs/errs.go`, `errs/fields.go`, `validate/validate.go`, `i18n/i18n.go`                                        | 100–150    | нет                                              |
| 3. gateway | новый пакет кодировщика, `grpcgateway/grpcgateway.go`                                                           | ~150       | да, для клиентов gateway                         |
| 4. REST    | `rest/rest.go`, опция `rest/router`, `auth/middleware.go`                                                       | 80–120     | только с опцией                                  |
| 5. Каталог | тест; `MessageID` в `auth`                                                                                      | ~50        | нет                                              |

Итого ~500–700 строк кода и столько же тестов, 15–20 файлов, плюс документация. Код приложений
не меняется.

---

## 7. Единая обработка для HTTP и gRPC

После шагов 1–3:

|                    | REST                       | gRPC                 | gateway        |
| ------------------ | -------------------------- | -------------------- | -------------- |
| Код                | ✓                          | ✓                    | ✓              |
| Поля               | ✓                          | ✓ `BadRequest`       | ✓              |
| Причина            | ✓                          | ✓ `ErrorInfo`        | ✓              |
| Скрытие внутренних | ✓                          | ✓                    | ✓              |
| Перевод            | ✓                          | ✓ `LocalizedMessage` | ✓              |
| ID запроса         | ✓                          | ✓ `RequestInfo`      | ✓              |
| Формат тела        | конверт Google — с шагом 4 | `Status` + детали    | конверт Google |

Что само не унифицируется:

1. **Ошибки не из `errs`** — статусы рантайма gRPC и стороннего кода. Запасной `ErrorInfo` в
   кодировщике и в `toStatus`. Ошибки рантайма до интерсепторов и коды, которые клиент получает от
   своей библиотеки, под правило не попадут (у Google так же).
2. **HTTP-пути мимо `errs`** (§4.6) — перевести на тот же кодировщик.
3. **Потоковые RPC в gateway** — `WithStreamErrorHandler`.
4. **Настройка в двух местах.** Мидлвары REST собирают в `router.New(...)`, интерсепторы gRPC
   встроены в `grpcserver`. Легко разойтись (скрытие включено в REST и выключено в gRPC).
   Решение — одна политика ошибок (domain, скрытие, переводчик), которая передаётся в оба
   транспорта (Q5).
5. **Перевод в gRPC** — новый интерсептор: язык из метаданных `accept-language` (gateway
   пересылает `Accept-Language` как `grpcgateway-accept-language`), тот же `i18n.Translator`.

Тела REST и gateway совпадают по форме, только если REST тоже на конверте Google (шаг 4). Без
него информация одинаковая, форма разная.

---

## 8. Соответствие AIP-193 после плана

✓ — закрыто, ◐ — частично.

| #   | Правило                                            | Уровень       | После плана                                                 | Кто отвечает |
| --- | -------------------------------------------------- | ------------- | ----------------------------------------------------------- | ------------ |
| 1   | `google.rpc.Status`, по HTTP — конверт             | MUST          | ✓ gRPC и gateway; REST — с шагом 4                          | skit         |
| 2   | Канонические коды                                  | MUST          | ✓ уже                                                       | skit         |
| 3   | `ErrorInfo` в каждой ошибке                        | MUST          | ◐ кроме ошибок рантайма gRPC                                | skit         |
| 4   | Формат `reason`                                    | MUST          | ✓ преобразование + тест                                     | skit         |
| 5   | `reason` конкретный и однозначный                  | MUST          | ◐ запасной по имени кода слишком общий                      | сервисы      |
| 6   | `domain` глобально уникален                        | MUST          | ✓ настройка; Q3                                             | skit         |
| 7   | Формат ключей `metadata`                           | MUST          | ✓ проверка в кодировщике                                    | skit         |
| 8   | Подстановки из сообщения — в `metadata`            | MUST          | ◐ дисциплина                                                | сервисы      |
| 9   | `reason`/`domain` стабильны, `metadata` растёт     | MUST          | ◐ процесс                                                   | сервисы      |
| 10  | `message` на английском                            | SHOULD        | ◐ не перезаписывается; язык текстов — за сервисами          | сервисы      |
| 11  | `message` существующих RPC не меняется             | MUST          | ◐ процесс                                                   | сервисы      |
| 12  | `LocalizedMessage`: оба поля; по умолчанию `en-US` | MUST / SHOULD | ◐ сейчас — язык переводчика по умолчанию                    | skit         |
| 13  | `Help` по условию; URL абсолютный                  | MUST          | ◐ формат — `WithHelp`, «когда» — сервис                     | сервисы      |
| 14  | Тип детали — не больше одного раза                 | MUST          | ✓ по построению                                             | skit         |
| 15  | Стандартные детали                                 | SHOULD        | ◐ нет `ResourceInfo`, `PreconditionFailure`, `QuotaFailure` | skit         |
| 16  | Права раньше существования                         | MUST          | ◐ роли в `auth` — до обработчика; ресурсы — сервис          | сервисы      |

Итог: 6 из 16 skit закрывает полностью (1, 2, 4, 6, 7, 14); 3 — мелкими доработками (3, 12, 15);
7 — смысл и процесс (5, 8–11, 13, 16), skit даёт инструменты и проверки.

**Добавить в план:**

1. Запасной `ErrorInfo` и в `toStatus`, не только в HTTP-кодировщике.
2. `LocalizedMessage` — только при запрошенном языке или `en-US`.
3. `domain` для ошибок самого skit (Q3).
4. Пути полей через gateway — в JSON-имена (protovalidate отдаёт `order_by`, клиент шлёт
   `orderBy`).

Необязательно: `ResourceInfo` для `NotFound`; `localized_message` у полей; контрактный тест ключей
`metadata` по каждой причине; анализатор `errs.Newf` с подстановками без `WithArgs`.

Сервис на skit пройдёт ревью по AIP-193, если команда: даёт свой `MessageID` каждой отдельной
ошибке; кладёт подстановки в `Args`; не переименовывает выпущенные `reason` и не меняет сообщения
существующих RPC.

---

## 9. Предлагаемый порядок

1. Шаг 1 (gRPC) и общая политика ошибок — закрывают дефекты §4.1–4.4, не ломают совместимость.
2. Шаг 2 (модель `errs`) и шаг 5 (каталог причин) — нужны при любом формате.
3. Выбор формата (Q1), затем шаги 3–4 или вариант A.
4. Пути мимо `errs` (§4.6).

Шаги 1, 2 и 5 соответствуют правилам add-only (research-mods.md §1.2): только новые поля, методы и
опции. Смена формата на проводе — опцией, чтобы существующие сервисы не сломались.

---

## 10. Открытые вопросы

- **Q1. Формат ошибок REST:** оставить свой JSON, problem+json (вариант A) или конверт Google
  (вариант B); по умолчанию или опцией. 2026-12-16: пока свой JSON; к варианту B вернуться перед
  релизом (research-extensibility.md, 35.10).
- **Q2. Гранулярность и стиль причин:** `type`/`reason` по коду или по `MessageID`; единый стиль
  `MessageID` (§4.8).
- **Q3. `domain` для ошибок самого skit** (`AUTH_REQUIRED`, `INTERNAL_PANIC`, валидация): домен
  сервиса или общий домен skit с именем сервиса в `metadata` (как `googleapis.com` у Google).
- **Q4. Перевод:** заменять `detail` (сейчас) или класть отдельно (`LocalizedMessage`,
  `Content-Language`); тест `skit-x` зависит от текущего поведения.
- **Q5. Форма общей политики ошибок:** значение, которое принимают и `router`, и `grpcserver`;
  опция или поле `Config` — по правилам research-mods.md §1.2. **Решён 2026-12-16:** `errs.Policy`,
  поле `Errors` в `mid.Config` и `grpcserver.Config`.
- **Q6. `error_code` в успешных конвертах** (§4.7): оставить, убрать или выровнять с ошибками.
- **Q7. Место в плане:** до 1.0 (research-techdebt.md «До 1.0.0») или после — смена формата
  опцией совместима и после 1.0.

---

## 11. Источники

- RFC 9457 — Problem Details for HTTP APIs (2023), заменил RFC 7807.
- `draft-ietf-httpapi-idempotency-key-header-09`, 2026-11-21 —
  https://datatracker.ietf.org/doc/draft-ietf-httpapi-idempotency-key-header/
- Stripe — https://docs.stripe.com/api/idempotent_requests
- AIP-193 Errors — https://google.aip.dev/193
- `google/rpc/error_details.proto`, `google/rpc/code.proto` — https://github.com/googleapis/googleapis
- Brandur Leach — «Implementing Stripe-like Idempotency Keys in Postgres» (atomic phases,
  recovery points).
- Zalando RESTful API Guidelines — правило problem+json.
- RFC 8555 (ACME) — ошибки как problem documents.
- `Mi7teR/payment-gateway` — `internal/storage/postgres`, `internal/transport/http/idempotency.go`,
  `docs/decisions.md`.
