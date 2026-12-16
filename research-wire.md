# research-wire.md — сборка зависимостей: google/wire, альтернативы и подход skit

Исследование 2026-12-11. Вопрос: насколько google/wire популярен, практичен и идиоматичен для
Go-проектов; какие есть современные подходы и альтернативы (fx/dig, samber/do, форки wire, ручная
сборка с `run`/errgroup и т. п.) или wire достаточно современен; как всё это соотносится с тем, как
skit собирает приложение (`dim.Provider`, `Deps`, `app.Initializer`, `app.Run`, `closer`, шаблоны
`skit new`/`skit add`, сервис skit-x), и что стоит делать skit.

**Статус.** Ничего не решено: всё ниже — разбор и предложения. Открытые вопросы — §9.
Дефекты, найденные по ходу, — §7; их стоит исправить при любом выборе способа сборки.

**Сырые данные:** заметки в `~/code/personal/skit-research/2026-12-11-wire/`:

- `wire.md` — статус Wire (архивация, релизы, форки), популярность и её динамика, устройство и
  ограничения, плюсы и боли, отзывы 2023–2026;
- `alternatives.md` — fx/dig, samber/do, форки и новые генераторы, старые контейнеры,
  errgroup/oklog/run, как собирают фреймворки (Kratos, go-zero, GoFr, Encore, Goa), ряды
  «Imported by» по pkg.go.dev;
- `idiomatic.md` — позиция первоисточников (Go Proverbs, style guides Google и Uber, Go blog) и
  канона (Bourgon, Cheney, Johnson, Ryer, Three Dots, rednafi), доводы за и против контейнеров,
  современные паттерны `run`/shutdown;
- `skit.md` — разбор кода skit (`d82ed77`), шаблонов CLI и skit-x, с двумя прогонами при
  недоступном Postgres: skit-x `serve` и отрендеренный `skit new --full`.

Как читать ссылки:

- Внешние числа сняты **2026-12-11**, если не указана другая дата: GitHub — через REST API,
  «Imported by» — с pkg.go.dev.
- Пути skit — от корня репозитория; `tmpl/` = `cmd/skit/templates/`; пути skit-x — с префиксом
  `skit-x/`. Строки — на `d82ed77`.
- *Вывод* — умозаключение, а не факт источника; *пробел* — не проверено. Пометки заметок
  сохранены.

---

## 1. Короткий ответ

- **Wire архивирован и не сопровождается.** Последний релиз v0.7.0 (2025-08-22) только чинил
  сборку под Go 1.25; README открывается словами «This project is no longer maintained… please do
  so in a fork». Функции заморожены с 2019–2020, дженериков нет. Сгенерированный код — обычный Go и
  компилируется дальше; под угрозой только перегенерация (§2.1).
- **Популярен, но рост встал.** 14 372 звезды; импортёров 2 527 модулей / 5 253 пакета — второе
  место среди DI-инструментов после fx (3 083 / 9 662). После архивации пакетов +8% за 16 месяцев
  против +37% за 14 месяцев до неё; с марта 2026 — +1,7%, у fx за то же время +10,9% (§2.2).
- **Практичен в узкой нише.** Плюсы: ошибки графа на генерации, нет рефлексии, вывод читается как
  ручной код. Минусы: шаг генерации, DSL, типы-обёртки, неудобные подмены в тестах, поломки
  инструмента на Go 1.22 и 1.25. FAQ самого Wire о небольших приложениях: «Probably not» (§2.3–2.4).
- **Идиоматично в Go — ручная сборка, а не контейнер.** Ни один первоисточник не советует
  DI-контейнер; Google style guide требует «least mechanism» и относит service locator к
  нежелательному. Канон 2023–2026: `main` → `run(ctx) error`, `signal.NotifyContext`,
  конструкторы, errgroup или `oklog/run`, остановка в обратном порядке (§4).
- **«Современной» замены Wire нет.** fx импортируют чаще всех, но это рефлексия, ошибки на старте
  и ни одного релиза с 2025-05. samber/do v2 активен, но на порядок меньше (188 модулей) и по стилю
  — service locator. Среди форков Wire лидирует goforj/wire — 351 звезда, 16 модулей. У новых
  генераторов (whyor, shanjunmei/dig, kanna-di, autowire) — 0 пакетов на pkg.go.dev (§3).
- **skit уже собирает вручную, и внешний контур совпадает с каноном**: `run` → `app.Run`,
  `NotifyContext`, группа с обратной остановкой, LIFO-`closer`. Внутренний контур — `Deps` из
  ленивых `dim.Provider` и вручную упорядоченный срез `Initializer` — по классификации ближе всего
  к samber/do (*вывод*, §5).
- **Слабые места skit — корректность, а не размер графа.** Ошибка провайдера — паника, которая
  кешируется навсегда; ошибка `InitDeps` пропускает `CloseSync`; порядок инициализаторов скрыт;
  забытый провайдер падает в рантайме. Два сбоя воспроизведены прогоном (§7). Всё чинится без
  DI-инструмента.
- **Рекомендация: Wire, fx и samber/do не брать.** Оставить ручную сборку, исправить §7 в `dim`,
  `app` и шаблоне, затем научить `skit add` вписывать проводку самому (§8). Пересмотреть при
  триггерах §8.4.

---

## 2. Wire сегодня

### 2.1. Статус сопровождения

| Дата | Событие | Источник |
|---|---|---|
| 2018-10-09 | пост в Go blog, Wire — часть Go Cloud | [go.dev/blog/wire](https://go.dev/blog/wire) |
| 2019, v0.3.0 | «beta and is considered feature complete»; новые функции не принимаются | [README](https://github.com/google/wire/blob/main/README.md) |
| 2020-07-09 | последнее изменение поведения генератора (#252, build tags) | [commits](https://github.com/google/wire/commits/main) |
| 2022-06-20 | поддержка дженериков (#360) влита и откачена в тот же день (#365) | [#360](https://github.com/google/wire/pull/360), [#365](https://github.com/google/wire/pull/365) |
| 2024-02-07 | v0.6.0 — только `x/tools` под Go 1.22 | [releases](https://github.com/google/wire/releases) |
| 2025-08-07 | заархивирован автоматическим процессом | [Wayback 2025-08-08](https://web.archive.org/web/20250808183436/https://github.com/google/wire) |
| 2025-08-18…21 | `go install` ломается на Go 1.25 (баг старого `x/tools`); репозиторий разархивирован ради исправления | [go-cloud#3614](https://github.com/google/go-cloud/issues/3614), [#431](https://github.com/google/wire/issues/431) |
| 2025-08-22 | v0.7.0 (`x/tools` v0.24.1, `go 1.19`) и предупреждение в README | [#432](https://github.com/google/wire/pull/432), [#434](https://github.com/google/wire/pull/434) |
| 2025-08-25 | снова заархивирован | [github.com/google/wire](https://github.com/google/wire) |

- Мейнтейнер в #434: «Wire was archived by an automatic process because it was not being
  maintained… there is no one maintaining wire». Кто такой `findleyr` — *пробел* (обычно его
  считают Rob Findley из Go tools team; не проверено).
- Сейчас: `archived: true`, 108 открытых issues
  ([API](https://api.github.com/repos/google/wire)). README: «`[!WARNING]` This project is no
  longer maintained. If you wish to update or extend wire, please do so in a fork.»
- Архивацию почти не заметили: пост на HN «Google's Wire is no longer maintained» (2025-09-12) —
  2 очка, 0 комментариев ([HN 45227231](https://news.ycombinator.com/item?id=45227231)).

*Вывод (wire.md):*

- Риск — в генераторе, не в рантайме. `wire.Build` и прочие — маркеры без действия, `wire_gen.go`
  — обычный Go. Готовый код компилируется дальше. Ломается перегенерация, когда очередной Go
  сломает загрузку пакетов в `x/tools` v0.24.1; прецеденты — Go 1.22 и Go 1.25. Апстрим следующую
  поломку чинить не будет.
- Выход для пользователей — форк (goforj, wireinject) или копия в дереве, как у Grafana:
  `pkg/build/wire`, Makefile запускает её, а не апстрим
  ([Makefile](https://github.com/grafana/grafana/blob/main/Makefile)).

### 2.2. Распространённость

- 14 372 звезды (12 580 на 2024-07-03,
  [Wayback](https://web.archive.org/web/20240703155749/https://github.com/google/wire)), 743 форка
  — почти все неживые копии.
- pkg.go.dev: **2 527 модулей / 5 253 пакета**
  ([pkg.go.dev](https://pkg.go.dev/github.com/google/wire)).

**Как сравнивать ряды.** Сейчас pkg.go.dev показывает два числа: «N modules, M packages». В
старых снимках Wayback — одно, и оно совпадает с нынешним **числом пакетов**: у fx 8 710 в феврале
2026 против 9 662 пакетов / 3 083 модулей сейчас (*вывод* alternatives.md §6). wire.md тоже читает
старые числа как пакеты. Поэтому в таблице — пакеты к пакетам. Сравнение старых чисел с модулями
дало бы ложный «обвал» на 50–65%.

| Снимок | Wire, пакетов | fx, пакетов | errgroup, пакетов |
|---|---|---|---|
| 2021-09 | [658](https://web.archive.org/web/20210918114447/https://pkg.go.dev/github.com/google/wire) | — | — |
| 2022-05…09 | [1 057](https://web.archive.org/web/20220928070045/https://pkg.go.dev/github.com/google/wire) | [1 199](https://web.archive.org/web/20220529113731/https://pkg.go.dev/go.uber.org/fx) | — |
| 2023-10 | [1 554](https://web.archive.org/web/20231003111206/https://pkg.go.dev/github.com/google/wire) | — | — |
| 2024-05…06 | [3 551](https://web.archive.org/web/20240606182800/https://pkg.go.dev/github.com/google/wire) | [5 479](https://web.archive.org/web/20240524191623/https://pkg.go.dev/go.uber.org/fx) | [20 581](https://web.archive.org/web/20240624155256/https://pkg.go.dev/golang.org/x/sync/errgroup) |
| 2025-05…08 | [4 872](https://web.archive.org/web/20250813045038/https://pkg.go.dev/github.com/google/wire) | [8 141](https://web.archive.org/web/20250710031415/https://pkg.go.dev/go.uber.org/fx) | [25 871](https://web.archive.org/web/20250530113250/https://pkg.go.dev/golang.org/x/sync/errgroup) |
| 2026-02…03 | [5 163](https://web.archive.org/web/20260303110622/https://pkg.go.dev/github.com/google/wire) | [8 710](https://web.archive.org/web/20260204052201/https://pkg.go.dev/go.uber.org/fx) | [28 033](https://web.archive.org/web/20260224125650/https://pkg.go.dev/golang.org/x/sync/errgroup) |
| 2026-12-11 | 5 253 (2 527 модулей) | 9 662 (3 083 модулей) | 30 110 (23 499 модулей) |

Рост в пакетах (*вывод*, арифметика по таблице):

| Период | Wire | fx | errgroup |
|---|---|---|---|
| 2024-06 → 2025-08, до архивации | +37% | — | — |
| 2025-08 → 2026-12, после архивации | +8% | — | — |
| 2026-02/03 → 2026-12 | +1,7% | +10,9% | +7,4% |
| середина 2024 → 2026-12 | +48% | +76% | +46% |

- Скачок 1 554 → 3 551 (2023 → 2024) подозрительно велик: возможно, pkg.go.dev сменил подсчёт.
  Тренд ориентировочный (wire.md).
- *Вывод:* после архивации Wire вышел на плато; fx растёт быстрее экосистемы (errgroup как
  контроль). Импульс сместился к fx и к ручной сборке (alternatives.md §6).

Кто использует:

- **go-cloud** — родина Wire; `go.mod` требует wire v0.7.0
  ([go.mod](https://github.com/google/go-cloud/blob/master/go.mod)).
- **Grafana** — wire v0.7.0 в `go.mod`, своя копия генератора; `pkg/server/wire.go` —
  12 injectors (сервер, CLI, тест, module server, standalone API…), OSS и Enterprise через build
  tags ([wire.go](https://github.com/grafana/grafana/blob/main/pkg/server/wire.go)).
- **go-kratos/kratos-layout** — официальный шаблон Kratos: wire v0.6.0, `cmd/server/wire.go`,
  `wireApp(...) (*kratos.App, func(), error)`
  ([wire.go](https://github.com/go-kratos/kratos-layout/blob/main/cmd/server/wire.go)).
- **livekit/livekit** ([go.mod](https://github.com/livekit/livekit/blob/master/go.mod)).
- **JustWatch** (HN, 2025-05-05): «game changer… helped us eliminate messy shutdown logic in
  Kubernetes» ([HN 43892627](https://news.ycombinator.com/item?id=43892627)).
- Первые ~40 импортёров на pkg.go.dev — `gitee.com` и `e.coding.net`: курсы, шаблоны Kratos
  ([importedby](https://pkg.go.dev/github.com/google/wire?tab=importedby); просмотрена только
  первая часть страницы). *Вывод:* внедрение сосредоточено в китайской экосистеме вокруг Kratos,
  англоязычный OSS — тоньше.
- Thoughtworks Radar: Assess (2020-05), в текущем выпуске блипа нет
  ([Radar](https://www.thoughtworks.com/en-au/radar/languages-and-frameworks/wire)).
- **Опросов о DI нет:** Go Developer Survey 2025 ([go.dev/blog/survey2025](https://go.dev/blog/survey2025))
  такого вопроса не содержит; отчёты JetBrains отдали 403 — *пробел*. Ветки r/golang недоступны
  (Reddit блокирует автоматическое чтение) — *пробел*.

### 2.3. Как устроен и чего не умеет

Устройство ([guide.md](https://github.com/google/wire/blob/main/docs/guide.md)):

- **Провайдеры** — обычные конструкторы; могут принимать `context.Context` и возвращать
  `(T, error)` или `(T, func(), error)`. `wire.NewSet` группирует их в наборы.
- **Injector** — заглушка под `//go:build wireinject` с `wire.Build(...)`. Генератор пишет
  `wire_gen.go` (`!wireinject`) с вызовами конструкторов в порядке зависимостей.
- Помощники: `wire.Bind` (интерфейс → реализация, только явно), `wire.Struct`, `wire.Value`,
  `wire.InterfaceValue`, `wire.FieldsOf`.
- **Cleanup**: injector собирает cleanup-функции; cleanup провайдера вызывается раньше cleanup его
  зависимостей; при ошибке более позднего провайдера уже созданное закрывается. Это та же форма
  `(T, cleanup, error)`, которую канон советует писать руками (§4.4).

Чего не умеет:

| Возможность | Статус |
|---|---|
| start/stop-хуки | нет, только cleanup |
| граф, зависящий от конфигурации; условные привязки | нет — [#216](https://github.com/google/wire/issues/216), с 2019 |
| multibindings (срез из нескольких провайдеров) | нет — [#207](https://github.com/google/wire/issues/207) |
| ленивые провайдеры (как `Provider`/`Lazy` в Dagger) | нет — [#225](https://github.com/google/wire/issues/225) |
| дженерик-провайдеры | нет в апстриме: [#354](https://github.com/google/wire/issues/354) — 44 реакции, самый популярный issue; [#381](https://github.com/google/wire/issues/381) — 36; есть в форке wireinject (2026-09-08) |
| два провайдера одного типа | запрещено; FAQ: «invent a new type» — `type OtherFoo Foo` ([faq.md](https://github.com/google/wire/blob/main/docs/faq.md)) |
| injectors в `_test.go` | нет — [#48](https://github.com/google/wire/issues/48), с 2018, 29 реакций |

- FAQ: «Should I use Wire for small applications? Probably not… For small applications,
  hand-wiring dependencies is simpler.» ([faq.md](https://github.com/google/wire/blob/main/docs/faq.md))
- *Вывод (wire.md):* выбор во время выполнения (Postgres или SQLite по конфигу) — либо отдельный
  injector на вариант, либо ветвление внутри провайдера. Граф Wire не меняется.
- *Пробел:* работает ли v0.7.0 с инстанцированными дженерик-типами как значениями (не провайдерами).

### 2.4. Плюсы и боли на практике

| Плюс | Источник |
|---|---|
| ошибки графа — на генерации: `wire: …/wire.go:13:2: cannot find dependency for *flags.Client` | [rednafi, 2025-05-24](https://rednafi.com/go/di-frameworks-bleh/) |
| нет рефлексии и рантайм-контейнера; вывод — «the same as code I write by hand» | [HN 34855202](https://news.ycombinator.com/item?id=34855202) |
| упорядоченная остановка через cleanup: «everything shuts down in order» | [HN 43892627](https://news.ycombinator.com/item?id=43892627) |
| «no additional runtime overhead, and the static dependency graph is easier to reason about» | [Thoughtworks, 2020-05](https://www.thoughtworks.com/en-au/radar/languages-and-frameworks/wire) |

| Боль | Источник |
|---|---|
| `go generate ./...` после каждой смены сигнатуры | [rednafi](https://rednafi.com/go/di-frameworks-bleh/) |
| DSL для всей команды: `NewSet`, `Build`, build tags | rednafi; [HN 34851909](https://news.ycombinator.com/item?id=34851909) |
| отладка через сотни строк сгенерированного клея | rednafi |
| типы-обёртки для одинаковых типов | [faq.md](https://github.com/google/wire/blob/main/docs/faq.md), [best-practices.md](https://github.com/google/wire/blob/main/docs/best-practices.md) |
| подмены в тестах: отдельный injector или набор без мокаемых типов | best-practices «Mocking»; [#262](https://github.com/google/wire/issues/262) |
| поломки инструмента: Go 1.22 ([#403](https://github.com/google/wire/issues/403)), Go 1.25 ([go-cloud#3614](https://github.com/google/go-cloud/issues/3614)); `-mod=mod` в `go:generate` мешает `go.work` | [goforj/wire](https://github.com/goforj/wire) |
| нет пустой строки после build tag — отложенные ошибки | [#117](https://github.com/google/wire/issues/117) |
| большие `ProviderSet` тяжело сопровождать | автор Flora, [HN 47295598](https://news.ycombinator.com/item?id=47295598) — конкурент, пристрастен |
| медленная перегенерация больших графов | goforj заявляет кеш «84–109x faster» — цифра вендора |
| «kind of become very complex at the end… better to inject by hand» | [Three Dots, обновлено 2025-03-19](https://threedots.tech/episode/when-you-should-not-use-frameworks/) |

- *Вывод (wire.md):* боли — в цикле разработки (генерация, инструмент, сообщения), не в
  продакшене. После архивации поломки инструмента стали структурными: чинить некому.
- *Пробел:* частоту каждой боли никто не измерял; всё — посты, комментарии, реакции в issues.

### 2.5. Форки и наследники

| Проект | Что | Активность и внедрение |
|---|---|---|
| [goforj/wire](https://github.com/goforj/wire) | «maintained fork»; кеш генерации, `wire watch`, `go tool wire`, правка для `go.work`; принимает оба пути импорта; Go 1.25+ | 351 звезда, 5 форков; v1.3.1 (2026-10-21); push 2026-12-04; [16 модулей / 2 пакета](https://pkg.go.dev/github.com/goforj/wire) |
| [wireinject/wire](https://github.com/wireinject/wire) | «fewest necessary renames»; с 2026-09 — дженерик-провайдеры, `wire graph`, защита от nil cleanup | 28 звёзд; v0.7.1 (2025-08-26); push 2026-09-20 |
| [avianlabs/wire](https://github.com/avianlabs/wire) | `wire.Singleton`; нужна смена пути импорта | 1 звезда; v0.8.1 (2026-08-17) |
| [go-wire/wire](https://github.com/go-wire/wire) | один коммит-заглушка | неактивен |
| Grafana `pkg/build/wire` | копия в дереве | — |
| whyor, shanjunmei/dig, kanna-di, autowire | новые генераторы: «Wire + API в стиле fx» или дженерики | 0 пакетов на pkg.go.dev |
| Kessoku (2025), Flora (2026) | Wire-подобные генераторы | Show HN — около 2 очков |

- *Пробел:* поддержка дженериков в goforj/wire не проверена; verystar/wire и giautm/xwire не
  открывались.

### 2.6. Достаточно ли Wire современен

- **Идея — да.** Из всех DI-фреймворков он ближе всего к Go: вывод — тот же код, что пишут руками.
  Поэтому его критикуют меньше, чем dig/fx (*вывод* wire.md §5, idiomatic.md Q2).
- **Инструмент — нет.** Функции 2019 года, без дженериков, без жизненного цикла, без сопровождения.
  Преемник не определился: goforj впереди, но 16 модулей против 2 527.
- Encore (2026-11-18) помечает Wire как archived, а fx — как maintained, и советует не начинать на
  Wire новые кодовые базы ([encore.dev](https://encore.dev/articles/go-dependency-injection)).
- *Вывод (alternatives.md):* у существующих пользователей выбор — «закрепить v0.7.0, форк, ручная
  сборка или fx». Новому проекту в 2026 году брать Wire без веской причины незачем.

---

## 3. Альтернативы

### 3.1. Сводная таблица

| Подход | Механизм | Статус | Импортёры, модулей / пакетов | Жизненный цикл | Ошибка графа видна |
|---|---|---|---|---|---|
| ручная сборка + errgroup / oklog/run | конструкторы в `run`, `defer`/cleanup | stdlib; `x/sync` v0.25.0 (2026-10-15); oklog/run v1.2.0 (2025-06-27) | errgroup 23 499 / 30 110; oklog/run 911 / 1 161 | свой код: `NotifyContext`, группа, `defer` LIFO | при компиляции |
| google/wire | кодогенерация | архив; v0.7.0 | 2 527 / 5 253 | только cleanup | при генерации |
| goforj/wire | форк Wire | v1.3.1, активен | 16 / 2 | только cleanup | при генерации |
| uber-go/fx (+ dig) | рефлексия; контейнер и каркас приложения | stable v1; v1.24.0 (2025-05-13), последний push 2025-12-27 | fx 3 083 / 9 662; dig 966 / 2 138 | `OnStart`/`OnStop`, тайм-аут 15 с, сигналы | на старте; `fx.ValidateApp` в тесте |
| samber/do v2 | дженерики; контейнер-локатор | v2.0.0 (2025-09-21), v2.1.0 (2026-07-20), push 2026-12-08 | v2: 188 / 1 181; v1: 116 / 495 | `Shutdown()` по зависимостям, параллельно; health checks; сигналы | при `Invoke` |
| sarulabs/di | рантайм; определения и scopes | v2.5.2 (2025-06-29), жив, но медленно | v2: 87 / 119 | закрывает объекты | в рантайме |
| facebookgo/inject | рефлексия, struct tags | архив | 423 / 618 (наследие) | — | в рантайме |
| goioc/di, parsley, nject, golobby, defval/di, alibaba/IOC | рантайм | крошечные или заброшены | < 50 модулей | разное | в рантайме |
| whyor, shanjunmei/dig, kanna-di, autowire | кодогенерация | pre-1.0, один автор | 0 пакетов | cleanup | при генерации |

Источники строк: [fx](https://pkg.go.dev/go.uber.org/fx), [dig](https://pkg.go.dev/go.uber.org/dig),
[samber/do/v2](https://pkg.go.dev/github.com/samber/do/v2), [errgroup](https://pkg.go.dev/golang.org/x/sync/errgroup),
[oklog/run](https://pkg.go.dev/github.com/oklog/run), [sarulabs/di](https://pkg.go.dev/github.com/sarulabs/di/v2),
[facebookgo/inject](https://pkg.go.dev/github.com/facebookgo/inject); остальное — таблица
alternatives.md §3.

- *Вывод (alternatives.md):* по модулям — errgroup (не DI) ≫ fx > Wire > dig ≈ oklog/run >
  facebookgo/inject > samber/do > sarulabs/di; остальное меньше 50. С 2023 года ни один новый
  инструмент не набрал заметного внедрения.
- Числа охватывают только публичный код. Частные монорепозитории, где fx, вероятно, сильнее, не
  видны — *пробел*.

### 3.2. fx и dig

- API v1.24.0: `Provide`, `Invoke`, `Decorate`, `Module`, `Private`, `Replace`, `Annotate`
  (`As`, `ParamTags`, `OnStart`/`OnStop`…), value groups (в том числе soft), `fx.In`/`fx.Out`,
  `Lifecycle.Append(Hook)`, `ValidateApp`, `VisualizeError`, `DefaultTimeout = 15 * time.Second`
  ([pkg.go.dev](https://pkg.go.dev/go.uber.org/fx)).
- Пользователи вне Uber (go.mod): Temporal, Datadog Agent, IPFS Kubo, go-libp2p, Cadence. У Datadog
  Agent вся модель компонентов на fx: `fxutil.OneShot` и `fxutil.Run`, тесты на `fxtest` и
  `fx.Populate` ([fxutil](https://pkg.go.dev/github.com/DataDog/datadog-agent/pkg/util/fxutil)).
- Критика:
  - dig о себе: «Bad for… Resolving dependencies after the process has already started. Exposing
    to user-land code as a Service Locator» ([dig](https://pkg.go.dev/go.uber.org/dig));
  - ошибка «missing type: *main.FlagClient» — «five stack frames deep»; «there's no single place
    you can glance at to understand the wiring» ([rednafi](https://rednafi.com/go/di-frameworks-bleh/));
  - тест с `ValidateApp` — «a weaker guarantee», чем компиляция (пересказ поисковой выдачи,
    статья за пейволлом).
- *Вывод (alternatives.md):* fx «готов», а не заброшен: v1 со строгим semver, но без коммитов в
  2026 году; исправления под новый Go будут ждать Uber. Оправдан в больших многокомпонентных
  бинарниках (агенты, workflow-движки, p2p) и во флоте сервисов в стиле Uber.
- *Пробел:* стоимость старта и размер бинарника не измерены; тезис «slower startup, larger
  binaries» — из README конкурента.

### 3.3. samber/do v2

- Возможности по README ([samber/do](https://github.com/samber/do)): регистрация по типу, по
  имени и пакетами (`do.Package`); eager, lazy и transient; обнаружение циклов; неявные алиасы
  (struct → interface); scopes с видимостью; клонирование и override; health checks;
  «dependency-aware parallel shutdown»; explain API и веб-UI; только stdlib.
- Конструктор — `func(do.Injector) (T, error)`; получение — `do.Invoke[*T](i)` или
  `do.MustInvoke` ([getting started](https://do.samber.dev/docs/getting-started)).
- *Вывод:* это service locator — тот, что dig называет «Bad for», а Google относит к нежелательным
  API (§4.1). Типобезопасен каждый вызов, а не граф; ошибки — в рантайме.
- Пакеты v2 выросли со 170 до 1 181 за ~10 месяцев — вероятно, пара монорепозиториев; надёжнее
  смотреть на 188 модулей. Известных пользователей не найдено.
- *Пробел:* точные интерфейсы health check и shutdown, тайм-ауты и наличие рефлексии внутри не
  проверены (страница документации отдала 404).

### 3.4. Ручная сборка с errgroup или oklog/run

- Mat Ryer ([Grafana blog, 2024-02-09](https://grafana.com/blog/2024/02/09/how-i-write-http-services-in-go-after-13-years/)):
  `main` вызывает `run(ctx, args, getenv, stdin, stdout, stderr) error`; `signal.NotifyContext` —
  внутри `run`; `NewServer` «takes in all dependencies as arguments»; `Shutdown` с тайм-аутом 10 с.
  О DI-фреймворках ни слова.
- errgroup: контекст `WithContext` отменяется при первой ошибке; `SetLimit` ограничивает
  параллельность ([pkg.go.dev](https://pkg.go.dev/golang.org/x/sync/errgroup)).
- oklog/run: актор — пара «execute + interrupt»; `Run` ждёт первого вернувшегося, прерывает
  остальных и возвращается после всех ([README](https://github.com/oklog/run)).
- *Вывод:* цена — нет автоматического порядка start/stop и визуализации графа; взамен —
  проверка компилятором.
- *Пробел:* сколько сервисов собирают так, никто не измерял; «самый распространённый способ»
  держится на постах и числе импортёров.

### 3.5. Как собирают фреймворки

| Фреймворк | Сборка | Звёзды; импортёры |
|---|---|---|
| Kratos | шаблон на Google Wire: `ProviderSet` на каждый слой, injector в `cmd/server/wire.go`; `App.Run` останавливает транспорты до cleanup Wire; об архивации Wire документация молчит ([go-kratos.dev](https://go-kratos.dev/docs/guide/wire/)) | 26 054; v2 — 589 / 884 |
| go-zero | goctl генерирует `ServiceContext` и `NewServiceContext(c)` с пометкой «Safe to edit»; зависимости дописывают руками ([svc.tpl](https://github.com/zeromicro/go-zero/blob/master/tools/goctl/api/gogen/svc.tpl)) | 33 462; rest — 554 / 962 |
| GoFr | контейнер фреймворка внутри `ctx` обработчика; `app.AddMongo(...)` и подобные ([docs](https://github.com/gofr-dev/gofr/blob/main/docs/references/context/page.md)) | 20 762; 83 / 200 |
| Encore | структура `//encore:service` и `initService`; старт и остановку ведёт рантайм; моки `et.MockEndpoint` ([encore.dev](https://encore.dev/articles/go-dependency-injection)) | 12 812 |
| Goa | `goa example` генерирует `cmd/<svc>` для правки; сгенерированный код зовёт пользовательский через интерфейсы ([goa](https://github.com/goadesign/goa)) | 6 123; 193 / 1 665 |

- Ни один не использует fx или samber/do. go-zero и Goa — та же модель, что у skit: генератор
  делает скелет, проводку дописывает человек (*вывод* alternatives.md).
- Без DI-библиотеки в корневом `go.mod`: coder, teleport, mattermost, jaeger,
  opentelemetry-collector, gitea, hertz, bytebase, ory/kratos
  (например, [coder go.mod](https://github.com/coder/coder/blob/main/go.mod)).
- *Пробелы:* официальную страницу go-zero о `ServiceContext` и сгенерированный `main.go` Goa v3
  не читали; реакции Kratos на архивацию Wire не нашли.

---

## 4. Что идиоматично

### 4.1. Первоисточники

| Источник | Что говорит |
|---|---|
| [Go Proverbs](https://go-proverbs.github.io/) (Pike, 2015) | «Clear is better than clever», «Reflection is never clear», «A little copying is better than a little dependency» |
| [Effective Go](https://go.dev/doc/effective_go) | о DI молчит; «written for Go's release in 2009 and is not actively updated» |
| [Google Go Style Guide](https://google.github.io/styleguide/go/guide) | Clarity > Simplicity > Concision > Maintainability > Consistency; **least mechanism**: «prefer the one that uses the most standard tools», «Sophisticated machinery… should not be employed without reason» |
| [Google Best Practices, Global state](https://google.github.io/styleguide/go/best-practices#global-state) | зависимости — параметрами конструкторов, функций, методов или полями; к нежелательным относит top-level vars, **«The service locator pattern»**, реестры колбэков, thick-client singletons; пример сборки — в `func main()` |
| [Google Best Practices, Program initialization](https://google.github.io/styleguide/go/best-practices) | ошибки инициализации поднимать до `main`, там `log.Exit` |
| [Uber Go Style Guide](https://github.com/uber-go/guide/blob/master/style.md) | «Avoid mutating global variables, instead opting for dependency injection» — пример через поле структуры, не fx; «Avoid `init()`»; Exit Once — отдельная функция с ошибкой (`run()`) |
| [Go blog о Wire](https://go.dev/blog/wire) (2018) | ручная сборка «works great at small scale»; Wire — для больших графов и подмены реализаций Go Cloud; против рефлексии и service locators: «Runtime dependency injection can be hard to follow and debug» |

- *Вывод (idiomatic.md Q2):* позиция Go team нейтральная, не одобрение. Единственный текст о
  DI-инструменте в канале Go team — пост 2018 года о Wire. Он признаёт ручную сборку на малом
  масштабе и критикует рантайм-контейнеры. С архивацией Wire сопровождаемого DI-инструмента от
  Google или Go team нет.
- *Пробелы:* Google «Go Tip #80: Dependency Injection Principles» — внутренний, публичной копии
  нет. Прямых высказываний Pike, Cox и других лидеров Go о DI-фреймворках не найдено.

### 4.2. Канон сообщества

- **Bourgon** ([2016](https://peter.bourgon.org/go-best-practices-2016/)): «make dependencies
  explicit»; логгеры — такие же зависимости; флаги решает только `func main`.
  ([2017](https://peter.bourgon.org/blog/2017/06/09/theory-of-modern-go.html)): «magic is bad;
  global state is magic → no package level vars; no func init».
- **Cheney** ([2017](https://dave.cheney.net/2017/06/11/go-without-package-scoped-variables),
  [2019](https://dave.cheney.net/practical-go/presentations/qcon-china.html)): реестры вредны так
  же, как публичные переменные; `main` делает как можно меньше, но открывает соединения и
  логгеры.
- **Ben Johnson** ([2016](https://www.gobeyond.dev/standard-package-layout/)): «Main package ties
  together dependencies». WTF Dial — структура `Main{Config, DB, HTTPServer, UserService}` с
  `Run(ctx)` и `Close()`, общая с e2e-тестами; `Close` закрывает HTTP, потом БД
  ([main.go](https://github.com/benbjohnson/wtf/blob/main/cmd/wtfd/main.go)).
- **Alex Edwards** ([2020](https://www.alexedwards.net/blog/organising-database-access)):
  структура `Env`; зависимости в контексте запроса — «I don't recommend».
- **Ryer** (2024): длинные списки аргументов — нормально; «If a handler function wants a
  dependency, it can bloody well ask for it as an argument».
- **Three Dots** ([академия](https://academy.threedots.tech/knowledge/dependency-injection/),
  [подкаст](https://threedots.tech/episode/when-you-should-not-use-frameworks/)): «you don't need a
  framework»; `main.go` на 2000 строк — «It seems really dumb, but it works»; инструмент брать,
  когда станет больно.
- **rednafi** ([2025-05-24](https://rednafi.com/go/di-frameworks-bleh/)): «the call order is the
  dependency graph»; длинный `main` разбить на `buildInfra`/`buildService`.
- *Вывод (idiomatic.md):* консенсус — «DI да, контейнер по умолчанию нет». Проводка может быть
  длинной, но должна быть тривиальной и без логики. Термина «composition root» в Go-источниках нет.

### 4.3. За и против контейнеров

| За | Против |
|---|---|
| большие графы с важным и скучным порядком инициализации ([Go blog](https://go.dev/blog/wire)) | магия и рефлексия; «Reflection is never clear» |
| много бинарников или entrypoints с общими наборами: 12 injectors у Grafana, подмена облаков у Go Cloud | ошибки графа только в рантайме, глубоко в стеке (dig) |
| общие модули независимых команд: fx у Uber, «shareable components» ([fx](https://github.com/uber-go/fx)) | сгенерированный клей, DSL, лишний шаг (Wire) |
| единые start/stop-хуки | хуже навигация в IDE; словарь фреймворка |
| HN 2025: «touch 50+ injection points»; «20 different handlers, each of which need 5-10 dependencies out of 30+» ([HN 44086235](https://news.ycombinator.com/item?id=44086235)) | HN 2025: если ручная сборка в тягость, «the dependency tree _is too complex_» (там же) |

- Измеренного порога нет ни в одном источнике.
- *Вывод (idiomatic.md Q3):* настоящие поводы для инструмента — не число компонентов в бинарнике,
  а (1) много бинарников с общими наборами, (2) модули, которые пишут независимые команды,
  (3) единые хуки жизненного цикла для этих модулей. Один сервис из десятков компонентов — по всем
  источникам территория ручной сборки. Боль «добавил зависимость — правь N мест» канон лечит
  перестройкой (структуры зависимостей, под-конструкторы), а не контейнером.
- Grafana публикует пост Райера о ручной сборке и собирает свой монолит на Wire. *Вывод:* позиции
  различаются масштабом, а не противоречат друг другу.

### 4.4. Современные паттерны вместо контейнера

1. `main` → `run(ctx, …) error`, выход один раз (Uber «Exit Once», Google «propagate to main»,
   Ryer).
2. `signal.NotifyContext` внутри `run` (Go 1.16+); `stop()` после `ctx.Done()`, чтобы второй
   Ctrl+C убивал процесс ([VictoriaMetrics, 2025-05-02](https://victoriametrics.com/blog/go-graceful-shutdown/)).
3. Конструкторы по порядку; конфиг-структуры, функциональные опции.
4. Долгоживущие части — под `errgroup.WithContext` или `oklog/run`.
5. Остановка в обратном порядке: «shut down components in the reverse order of how they were
   initialized». `Shutdown` — со свежим контекстом с тайм-аутом: `context.Background()` или, с
   Go 1.21, `context.WithoutCancel(ctx)`; от отменённого контекста он вернётся сразу.
6. В Kubernetes — сначала провалить readiness, подождать, пока изменение разойдётся, потом
   закрывать (VictoriaMetrics).
7. Частичная инициализация: `defer x.Close()` сразу после успешного конструктора или конструктор
   `(T, cleanup, error)` — та же форма, что генерирует Wire. Ранний `return err` закрывает только
   созданное.
8. `errors.Join` (Go 1.20) — естественный способ собрать ошибки нескольких closer'ов; источника,
   который это прямо советует, не найдено (*пробел*).

- Новое в Go: `context.WithoutCancel`, `context.AfterFunc` (1.21,
  [go.dev/doc/go1.21](https://go.dev/doc/go1.21)); `sync.WaitGroup.Go`, `testing/synctest` GA
  (1.25, [go.dev/doc/go1.25](https://go.dev/doc/go1.25)).
- Ручная cleanup бывает неполной: Wild Workouts (Three Dots) паникует вместо ошибки конструктора и
  не закрывает Firestore-клиент ([service.go](https://github.com/ThreeDotsLabs/wild-workouts-go-ddd-example/blob/master/internal/trainings/service/service.go)).

---

## 5. Как собирает зависимости skit

### 5.1. Схема

DI-библиотек нет: grep `google/wire|uber.org/fx|uber.org/dig|samber/do` по `go.sum` skit и skit-x
и по `tmpl/go.mod.tmpl` пуст.

| Кирпич | Что делает | Где |
|---|---|---|
| `dim.Provider[T]` | `func(ctx) T` | `dim/dim.go:11` |
| `dim.Once`, `OnceWithName` | кешируют фабрику `func(ctx) (T, error)` через `sync.Once`; ошибка — паника на каждом вызове | `dim/dim.go:45-84` |
| `dim.NewResource` | кешируемый провайдер и cleanup, который ничего не делает, пока ресурс не создан | `dim/resource.go:40-93` |
| `app.Initializer[D]` | `func(*D) (dim.CleanupFunc, error)`; `D` — контейнер приложения | `app/app.go:21` |
| `app.InitDeps` | инициализаторы по порядку; cleanup — в глобальный `closer` | `app/app.go:31-48` |
| `closer` | глобальный `var c = New()`; `CloseSync` — LIFO, `Close` — параллельно; срабатывает один раз; `Add` после закрытия — только warning | `closer/closer.go:37, 95-125, 141-223` |
| `worker.Runnable`, `worker.Group` | `Start`/`Stop`/`Name`; группа на своих горутинах, не errgroup | `worker/worker.go:7-11`, `worker/group.go:54-88` |
| `app.Run`, `app.RunCommand` | `NotifyContext`, `defer closer.CloseSync()`, группа; одноразовая команда — с подмножеством инициализаторов | `app/run.go:37-56, 76-90` |
| готовые фабрики | `provider/postgres`, `redis`, `sentry`, `translator`; `postgres.Resource` закрывает пул, если проверка не прошла | `provider/postgres/postgres.go:14-26` |

- Слой сборки SDK — 711 строк: `app.go` 48, `run.go` 90, `dim.go` 84, `resource.go` 93,
  `closer.go` 223, `group.go` 134, `worker.go` 39.
- Рёбра графа — вызовы внутри замыканий:
  `widgetdb.NewStore(c.Logger, c.DB(ctx), widgetdb.WithTasks(c.Tasks(ctx)))`
  (`skit-x/internal/app/deps/widget.go:40`). Порядок — позиция в срезе. Автоматически граф никто
  не разрешает.
- Замысел: порядок «infrastructure -> core -> handlers -> workers» (`app/doc.go:6`); «deps declares
  WHAT to build and provider declares HOW» (`app/doc.go:34`); ленивость — «only the dependencies
  the command actually touches get built» (`app/doc.go:42-46`).
- В SDK `closer.Add` зовёт только `app/app.go:32` — пакеты SDK не регистрируют cleanup за спиной
  вызывающего.

### 5.2. Шаблон и skit-x в цифрах

| | `skit new --full` | skit-x |
|---|---|---|
| Поля `Deps` | 10: 4 готовых значения, 6 провайдеров | 26: 4 + 22 |
| Инициализаторы | 3: `initTelemetry`, `initStore`, `initBroker`; все с cleanup | 20: 10 инфраструктура, 6 ядро, 4 обработчики; cleanup у 5, остальные 15 — `return nil, nil` |
| Опции `serve` | 4: `WithServer(HTTP, Install)`, `WithServer(Debug, Debug)`, `WithWorkers`, `WithConsumers` | 7: плюс `WithGRPC`, `WithGateway`, `WithSettings` |
| Строки проводки (без тестов) | 1 078 в 17 файлах | ~1 713 |
| Конструкторов в `serve` | ~15–20 при выключенном брокере | — |

Источники: `tmpl/full/internal/app/deps/deps.go.tmpl:26-65`,
`skit-x/internal/app/deps/deps.go:40-117`, `skit-x/internal/cmd/serve.go:19-27`; строки — `wc -l`
по отрендеренному сервису и по skit-x.

- Команды шаблона: `serve`, `http`, `worker`, `consumer`, `migrate`, `version`
  (`tmpl/full/internal/cmd/root.go.tmpl:24-31`). Каждая долгоживущая — `run(c.ServerOpts, <опции>…)`.
- `run`: `Validate` → `buildLogger` → `server.New` → лог `Components()` → `app.Run(…, a.Runnables()...)`
  (`tmpl/full/internal/cmd/run.go.tmpl:22-45`).
- `server.New` строит `Deps`, затем применяет опции: «Nothing starts here — app.Run does that»
  (`tmpl/full/internal/app/server/server.go.tmpl:44-60`).
- `Install` берёт обработчики из контейнера: процессы без `Install` не строят ни обработчики, ни
  ядро за ними (`tmpl/full/internal/app/server/routes.go.tmpl:14-28`).
- Минимальный `skit new` (без `--full`) — один `main.go` на 58 строк: роутер, `worker.Group`,
  `defer closer.CloseSync()`, без `Deps` (`tmpl/main.go.tmpl:28-57`).

### 5.3. Жизненный цикл и остановка

- `app.Run` (`app/run.go:37-56`): `NotifyContext` на SIGINT и SIGTERM;
  `defer func() { _ = closer.CloseSync() }()` — ошибка cleanup отбрасывается (`app/run.go:47`);
  группа с `ShutdownTimeout`; при остановке по сигналу возвращает nil.
- `Group.Run` (`worker/group.go:54-128`):
  - первая ошибка, кроме `Canceled`, отменяет общий контекст;
  - `Stop` — в обратном порядке регистрации (`slices.Backward`, `worker/group.go:123`), с
    `context.WithoutCancel(ctx)` и `ShutdownTimeout`; ошибки `Stop` только логируются;
  - затем ожидание всех `Start`, снова с тем же тайм-аутом.
- Тайм-ауты: шаблон даёт всем runnables `cfg.HTTP.ShutdownTimeout`, 10 с
  (`tmpl/full/internal/cmd/run.go.tmpl:42-45`). У `closer.CloseSync` тайм-аута нет; часть cleanup
  ограничивает себя сама (`otel/setup` — 5 с, `httpserver.Stop`).
- Порядок в skit-x:
  - `Runnables()` = серверы, воркеры, консьюмеры (`skit-x/internal/app/server/server.go:87-94`);
  - `Stop` в обратном порядке: консьюмер → partition keeper → event workers → count poller →
    import workers → settings → debug → gateway → gRPC → HTTP;
  - затем closer LIFO: `gw.Close` → Dedup → Translator → брокер (publisher, connection) → Store
    (пул БД) → телеметрия последней, чтобы выгрузить спаны.
- Наблюдение на шаблоне по SIGTERM: debug-сервер, затем API-сервер, затем `closing Store` —
  совпадает с кодом.
- Это пункты 1–5 канона §4.4. Нет пункта 6 — паузы перед закрытием listener; она уже в долге
  (`research-techdebt.md:208`).
- *Вывод:* худший случай — около 2 × `ShutdownTimeout` на группу плюс неограниченный closer.
  Сверить с grace period пода.

### 5.4. Конфиг, логгер, трассировка

- Конфиг: одна go-flags-структура `ServerOpts` с группами HTTP, GRPC, Debug, DB, Worker, Broker
  (`tmpl/full/internal/app/config/opts.go.tmpl:18-29`). Она встроена в каждую команду,
  копируется в `Deps.Opts`, а инициализаторы превращают её в `Config` пакетов SDK
  (`tmpl/full/internal/app/deps/store.go.tmpl:21-33`).
- Логгер, метрики и tracer provider передаются явно через `Deps`: позиционным параметром или полем
  `Config`, по правилу research-mods §1.2 п. 2.
- Параллельно они ставятся глобально:
  - логгер — в `slog.SetDefault`, им пишут `dim` и `closer`
    (`tmpl/full/internal/cmd/root.go.tmpl:60-80`, `dim/dim.go:24-36`);
  - tracer provider — с `Global: true` (`tmpl/full/internal/app/deps/telemetry.go.tmpl:12-38`);
    настройки трассировки — из `OTEL_*`.
- У `app.Initializer` нет ctx, инициализаторы берут `context.Background()`
  (`tmpl/full/internal/app/deps/telemetry.go.tmpl:21`, `skit-x/internal/app/deps/auditlog.go:41`).
- Провайдер получает ctx первого вызывающего. Если первый вызов — внутри запроса, общий ресурс
  строится под дедлайном запроса (наблюдалось с 2-секундным readiness, §7.2).
- Уже в долге: паники `dim` «по дизайну» (`research-techdebt.md:46`); глобальный `closer` и
  `app.InitDeps` (`:51`); глобальный `slog` в `dim`/`closer`, 18 мест (`:76`);
  `context.Background()` в инициализаторе (`:77`).

### 5.5. Тесты

- **Unit**: конструкторы и моки moq, без контейнера (`tmpl/rest-test/api_test.go.tmpl:35-40`).
- **Интеграционные**: через экспортированные `server.Handler` и `server.GRPCServer`. Подмена —
  значениями конфига: DSN testcontainers, `mem://` для dedup, `OTEL_TRACES_EXPORTER=none`,
  выключенный брокер (`tmpl/rest-test/harness_test.go.tmpl:28-61`,
  `skit-x/internal/tests/widget_test.go:105-150`).
- **Тесты опций** skit-x строят пустой `Deps` руками: `initDeps` полез бы в Postgres
  (`skit-x/internal/app/server/options_test.go:151-167`).
- Ни один тест skit-x не подменяет провайдер и не зовёт `closer.CloseSync`. Cleanup, которые
  регистрирует `initDeps` каждого теста (пулы БД), в тестовом бинарнике не выполняются.
- Собственным тестам `app` понадобился шов `initDeps(…, register)` (`app/app.go:35-37`). После
  `app.Run` в тесте глобальный closer закрыт на весь бинарник (`research-techdebt.md:123`).
- *Вывод:* подменить провайдер в собранном приложении можно — поля `Deps` экспортированы, — но
  только до первого разрешения, и никто это не поддерживает. Здесь пригодились бы
  `fx.Replace`/`fx.Decorate` или override в samber/do.

### 5.6. `skit add`

- Существующие файлы не правит: `writeIfAbsent` пропускает, `ensureAbsent` отказывает
  (`cmd/skit/add.go:393-406, 1109-1113`). Причина: проводка «app-specific (migration numbering,
  the deps container) and not safe to generate blindly» (`cmd/skit/add.go:1405-1409`). Вместо
  правки — печатает «next steps».

| Компонент | Ручные правки по «next steps» |
|---|---|
| `rest` | 2 поля `Deps` и элемент `Initializers` в deps.go; новый `deps/<pkg>.go` с `init<Type>`; `a.d.<Type>Handler(ctx).Routes(handle)` в `Install`; миграция (`cmd/skit/add.go:1438-1464`) |
| `grpc` | провайдер Core, если ядро новое; 2 шва в `server/grpc.go`; один раз — `server.WithGRPC` и маршрут gateway в serve.go и http.go (`cmd/skit/add.go:1167-1210`) |
| `consumer` | группа конфига в opts.go, блок в `initConsumers` (`cmd/skit/add.go:540-555`) |
| `worker` | блок в `initWorkers` (`cmd/skit/add.go:684-698, 714-719`) |
| `event` | маршрут в провайдере Registry, публикация в Events, `WithTasks` у store (`cmd/skit/add.go:990-1001`) |
| `cron` с Redis-замком | Redis в deps (опции, поле, инициализатор) и `initWorkers` (`cmd/skit/add.go:837-845`) |
| `http-client` | «build it in deps/wiring» (`cmd/skit/add.go:1378-1382`) |

- *Вывод (skit.md):* CLI — генератор листовых пакетов плюс чек-лист; «компоновщик» —
  разработчик. REST-сущность трогает 4 файла. Забытый элемент `Initializers` компилируется и
  падает в рантайме nil-паникой.

### 5.7. Как это классифицировать

- *Вывод (skit.md):* типизированный service locator с ленивыми, кешируемыми, именованными
  провайдерами. Ближе всего к ленивым провайдерам samber/do, но с полями структуры вместо реестра
  по типу и с паникой вместо ошибки. К нему — жизненный цикл в духе fx: closer и группа. Ни
  разрешения графа, ни проверки полноты, как у Wire, нет.
- Локатор не протекает в домен: `*Deps` видят только `internal/app/deps` и `internal/app/server`;
  конструкторы ядра, хранилищ и обработчиков берут явные параметры.
- Сопоставление с §4:
  - внешний контур — `main` → `Execute` → `run` → `app.Run`, `NotifyContext`, группа, обратный
    порядок — по канону;
  - внутренний — `*Deps` целиком в каждом инициализаторе — то, что Google называет service
    locator. Но Google говорит о пакетном (глобальном) состоянии; неглобальный контейнер внутри
    `main` он прямо не обсуждает (*вывод* idiomatic.md Q1). Глобальны в skit `closer`, `slog` и
    OTel, а не `Deps`.
- Сильные стороны:
  - обычный Go без рефлексии и генерации;
  - go-to-definition от `d.WidgetHandler(ctx)` (`skit-x/internal/app/server/routes.go:77`) ведёт
    к полю, инициализатор лежит в файле по имени фичи (`deps/widget.go`);
  - формы процесса собираются из опций «like Lego», команда — единственное место, где видно, что
    запущено (`README.md:280-300`); одноразовые команды берут подмножество инициализаторов
    (`skit-x/internal/cmd/count.go:31`);
  - `Components()` и `GET /debug/components` показывают состав процесса
    (`tmpl/full/internal/app/server/server.go.tmpl:73-89`).

---

## 6. Сравнение skit с wire, fx и samber/do

### 6.1. По критериям

| Критерий | skit сейчас | Wire / goforj | fx | samber/do v2 |
|---|---|---|---|---|
| Проверка полноты графа | нет: забытый инициализатор или выключенный провайдер — nil и паника при вызове | при генерации | на старте; `fx.ValidateApp` в тесте | при `Invoke`; типобезопасен вызов, не граф |
| Порядок | вручную, позицией в срезе; внутри замыканий не важен | из типов, при генерации | из типов, в рантайме | при разрешении, в рантайме |
| Ошибка конструктора | паника, кешируется навсегда | `error` из injector | ошибка старта приложения | `(T, error)`; `MustInvoke` паникует |
| Жизненный цикл | closer (LIFO) + `worker.Group` + `app.Run` | только cleanup; start/stop — своим кодом (у Kratos — `App.Run`) | `OnStart`/`OnStop`, тайм-ауты 15 с, сигналы | `Shutdown()` по зависимостям, параллельно; health checks; сигналы |
| Очистка при сбое старта | неровная (§7.3); после паники — никакой (§7.1) | автоматически, в обратном порядке | через хуки; откат при сбое в заметках не проверен | не проверено |
| Ленивость; несколько форм процесса | да: ленивые провайдеры, список опций на команду, подмножество для одноразовых | нет: injector на форму или один жадный граф; выбор по конфигу — ветвлением в провайдере | списки `fx.Options` на форму, как сейчас списки `server.Option` (*вывод* skit.md) | lazy по умолчанию, есть eager и transient |
| Навигация в IDE | вызов → поле `Deps`; инициализатор — по имени файла | `wire_gen.go` — обычный Go; наборы в `wire.go` — маркеры | слабее: связи — через рефлексию | `Invoke[T]` — по типу, к провайдеру не ведёт (*вывод*) |
| Шаг генерации | нет | да: перегенерация при смене сигнатур, дрейф инструмента | нет | нет |
| Подмена в тестах | только через конфиг | отдельный injector или набор без мокаемых типов; в `_test.go` нельзя | `fx.Replace`, `fx.Decorate`, `fxtest`, `fx.Populate` | override, clone |
| Что сможет `skit add` | только печатать правки | генерировать файл `ProviderSet` на компонент; остаётся строка в каждом `wire.Build` и регистрация маршрута | генерировать `fx.Module`; value groups соберут маршруты и воркеры без правки `Install`/`initWorkers`; остаётся строка в списке опций | `do.Package` на компонент; строка в списке пакетов |
| Глобальное состояние сборки | `closer`, `slog`, OTel | нет: cleanup возвращает injector | нет: всё в объекте приложения | нет: всё в injector |
| Зависимости для пользователей SDK | только пакеты skit | маркерный пакет `google/wire` (или форка) в `go.mod` сервиса, генератор — как tool | fx и dig в `go.mod` сервиса | только stdlib (по README) |
| Внедрение, модулей | — | 2 527; форк — 16 | 3 083 | 188 |
| Сопровождение | своё | архив; форк одного вендора | без релизов с 2025-05-13 | активен |

К строке «Зависимости»: клиент получает все требования `go.mod` skit, какой бы пакет он ни
импортировал (research-modules.md §2.1), а правило research-mods §1.2 п. 6 запрещает чужие типы в
сигнатурах, если можно иначе. *Вывод:* если SDK начнёт экспортировать `wire.ProviderSet` или
`fx.Option`/`fx.Module`, библиотека попадёт в граф каждого клиента, а мажор fx станет мажором skit.

### 6.2. Что инструмент исправил бы в слабых местах skit

✓ — исправляет, ◐ — частично, ✗ — нет, ? — не проверено.

| Слабое место (§7) | Wire | fx | samber/do | Без инструмента |
|---|---|---|---|---|
| ошибка провайдера — паника, кеш навсегда (§7.1, §7.2) | ✓ ошибка из injector, жадная сборка | ✓ ошибка старта | ✓ `(T, error)`; кеш ошибки — ? | ✓ не кешировать ошибку; прогрев инфраструктуры на старте |
| ctx первого вызывающего (§7.2) | ✓ ctx injector | ✓ | ? | ✓ строить под своим ctx |
| `InitDeps` без `CloseSync` (§7.3) | ✓ | ✓ (?) | ? | ✓ одна строка в шаблоне и skit-x |
| скрытый порядок (§7.4) | ✓ | ✓ | ✓ | ◐ правило: соседей читать только в замыканиях; телеметрия — до `InitDeps` |
| nil-провайдеры (§7.5) | ✓ при генерации | ✓ на старте | ✓ при `Invoke` | ◐ тест полноты `Deps` |
| глобальный closer (§5.4) | ✓ | ✓ | ✓ | ✓ closer на `Run` (долг `:51`, `:123`) |
| неограниченная остановка (§7.10) | ✗ | ✓ `StopTimeout` | ? | ✓ тайм-аут на `CloseSync` |
| подмена в тестах (§5.5) | ◐ | ✓ | ✓ | ◐ «заменить провайдер до разрешения» |
| CLI не правит проводку (§5.6) | ◐ | ◐, ✓ с value groups | ◐ | ◐ маркеры в файлах проводки (§8.3) |
| ленивость по командам (сильная сторона) | ✗ теряется | ◐ | ✓ | ✓ уже есть |

Цена каждого инструмента:

- **Wire / goforj/wire.**
  - Шаг генерации и его инструмент: архивный апстрим или форк с 16 модулями (Go 1.25+); DSL для
    всех, кто правит шаблон.
  - Injector на каждую форму процесса (`serve`, `http`, `worker`, `consumer`, `migrate`, `count`…)
    или один жадный граф. Второй путь возвращает «реплика `http` подключается к брокеру»
    (`research-techdebt.md:209`) в другом виде (*вывод* skit.md).
  - Включение по конфигу (брокер, auth) — ветвлением внутри провайдеров; одинаковые типы — через
    обёртки; дженериков в апстриме нет.
  - Регистрацию маршрутов не убирает. Переписать шаблон, skit-x и все тексты «next steps».
- **fx.**
  - Рефлексия и ошибки графа только на старте — против «Reflection is never clear» и всех
    первоисточников §4.1. Навигация хуже. Словарь fx в шаблонах.
  - Апстрим 19 месяцев без релизов. Стоимость старта не измерена.
  - Если SDK отдаёт модули — зависимость для всех клиентов (§6.1).
- **samber/do.**
  - Тот же локатор, что `dim`, но чужой и с 188 модулями. Ошибки — в рантайме.
  - `func(do.Injector)` в конструкторах, если локатор выйдет за пределы `deps` (*вывод*).
  - Внутренности не проверены (§3.3).

*Вывод:* всё, что инструменты исправляют в столбцах 2–4, кроме автоматического порядка, закрывает
и последний столбец. Автоматический порядок для графа из 26 полей значит меньше, чем для графа
масштаба Grafana; его заменяют правило «соседи — только в замыканиях» и тест полноты.

---

## 7. Дефекты, найденные по ходу

Наблюдение — воспроизведено прогоном (skit.md §2); по коду — прочитано, не запускалось.

1. **Паника из `app.InitDeps` без очистки** (skit-x, наблюдение). При недоступном Postgres
   `serve` падает паникой через 30 с проверки статуса. Стек: `cmd.run` → `server.New` →
   `server.initDeps` → `app.InitDeps` (`app/app.go:32`, `:39`) → `initAuditLog`
   (`skit-x/internal/app/deps/auditlog.go:42`) → `dim.OnceWithName` → паника в
   `dim/resource.go:76`. Ни один cleanup не выполнился. Всё это идёт внутри `Parser.ParseArgs`
   go-flags (`config/config.go:45-49`). Причина — инициализатор принудительно разрешает ленивый
   провайдер: `auditbus.Register(c.Bus(ctx), c.AuditLog(ctx))`.
2. **`/readyz` навсегда 500 при `/healthz` 200** (шаблон `--full`, наблюдение). Сервис стартует,
   оба сервера слушают.
   - Первый `/readyz` строит пул под 2-секундным контекстом readiness
     (`tmpl/full/internal/app/server/server.go.tmpl:176-183`), а не под своими 30 с:
     `initializing resource` 11:20:35.616 → `failed` 11:20:37.618.
   - Ошибка кешируется (`dim/dim.go:42-60`, `dim/resource.go:72-77`): второй `/readyz` через 4 мс —
     снова 500 без новой попытки, строка `initializing resource` в логе одна. Панику ловит
     `middleware.Panics`.
   - Итог: под «жив, но не готов». Kubernetes его не перезапустит (liveness проходит), и сам он не
     поправится, когда БД вернётся.
   - Причин две: кеш ошибки и ctx первого вызывающего.
3. **Ошибка `InitDeps` пропускает `CloseSync`** (по коду). `server.New` возвращает ошибку
   `initDeps` без `closer.CloseSync()` (`tmpl/full/internal/app/server/server.go.tmpl:47-51`,
   `skit-x/internal/app/server/server.go:66-69`), а ошибку опции — с ним (`server.go.tmpl:53-57`,
   skit-x `server.go:75`). `run` возвращает сразу (`tmpl/full/internal/cmd/run.go.tmpl:29-32`);
   `app.Run` с отложенным `CloseSync` не запускается, и, например, `tel.Shutdown` из
   `initTelemetry` не выполняется. Пример в `app/doc.go:22-23` написан правильно:
   `errors.Join(err, closer.CloseSync())`.
4. **Скрытые зависимости порядка инициализаторов** (по коду).
   - `initStore` и `initBroker` копируют `c.TracerProvider` в момент выполнения
     (`skit-x/internal/app/deps/store.go:33`, `skit-x/internal/app/deps/broker.go:42`) — нужен
     `initTelemetry` раньше. Ошибка порядка тихая: nil означает глобальный провайдер
     (`dbx/pg/pg.go:55-57`), который тот же `initTelemetry` и ставит.
   - `initAuditLog` зовёт `c.Bus(ctx)` — нужен `initBus` раньше, иначе nil-паника
     (`skit-x/internal/app/deps/deps.go:100-101`).
   - Порядок нигде не проверяется.
5. **Отсутствующий провайдер — nil-паника в рантайме** (по коду). `Verifier` есть только при
   включённом auth: «never call the raw c.Verifier provider directly, it panics (nil func) when
   auth is off» (`skit-x/internal/app/deps/auth.go:47-58`). `BrokerConn` и `Events` — nil при
   выключенном брокере (`tmpl/full/internal/app/deps/deps.go.tmpl:44-47`). Забытый элемент
   `Initializers` компилируется.
6. **Каждый процесс skit-x подключается к Postgres** (по коду, следствие п. 1). `initAuditLog`
   строит AuditLog, пул и трижды делает `EnsureSchema` в любом процессе; обещание
   `app/doc.go:42-46` для skit-x не выполняется. Тесты опций обходят `initDeps` именно поэтому
   (`skit-x/internal/app/server/options_test.go:151-153`). В шаблоне то же самое даёт жадный
   `initBroker` — уже в долге (`research-techdebt.md:209`).
7. **Комментарий шаблона расходится с CLI** (по коду).
   `tmpl/grpc/grpc_bootstrap.go.tmpl:53-60, 94-102`: «`skit add grpc <entity>` adds one line here
   per entity», а CLI строку только печатает (`cmd/skit/add.go:1167-1171`).
8. **`migrate` дублирует конфиг БД** (по коду). `tmpl/full/internal/cmd/migrate.go.tmpl:38-51`
   сам собирает `pg.Config` и закрывает `db`, хотя тот же маппинг есть в `initStore`
   (`tmpl/full/internal/app/deps/store.go.tmpl:22-33`), а `deps.Storage` для одноразовых команд
   уже есть (`tmpl/full/internal/app/deps/deps.go.tmpl:67-69`) и так работает skit-x `count`
   (`skit-x/internal/cmd/count.go:23-40`).
9. **`app.Run` отбрасывает ошибку `CloseSync`** (по коду, `app/run.go:47`): вызывающий не узнает,
   что спаны не выгрузились или пул не закрылся.
10. **Остановка не ограничена по времени** (по коду, *вывод*). До ~2 × `ShutdownTimeout` на группу
    (`worker/group.go:26-32, 84, 113-128`) плюс `CloseSync` без тайм-аута
    (`closer/closer.go:190-223`). Сверить с grace period пода.
11. **Тесты не закрывают ресурсы** (по коду). Ни один тест skit-x не зовёт `closer.CloseSync`
    после `server.Handler`: пулы БД живут до конца бинарника. После `app.Run` в тесте глобальный
    closer закрыт навсегда (`research-techdebt.md:123`).

**От выбора DI не зависит ни один пункт.** Все чинятся на месте, в `dim`, `app`, `closer`, шаблоне
и skit-x, без смены способа сборки. Wire или fx закрыли бы п. 2–5 попутно, но со всей ценой §6.2.
Исправлять при любом выборе; первыми — п. 1–3: это наблюдаемые сбои и пропущенная очистка.

Уже в долге: п. 6 — частично (брокер, `research-techdebt.md:209`), п. 11 (`:123`); паники `dim` —
как сознательная конвенция (`:46`). П. 1 и 2 — довод её пересмотреть: паника по дизайну дала
падение без очистки в skit-x и вечный «не готов» в шаблоне.

---

## 8. Варианты и рекомендация

### 8.1. Варианты

| | Вариант | Что даёт | Чего стоит |
|---|---|---|---|
| A | ручная сборка + исправления §7 | закрывает §7; стиль, шаблоны и skit-x почти не меняются; бо́льшая часть — add-only | порядок и полнота — правилом и тестом, не компилятором |
| B | Wire (закреплённый v0.7.0 или goforj/wire) в шаблоне | порядок и полнота при генерации; ошибка-значение на старте; автоматический откат | §6.2: генерация, архив или форк, injector на форму процесса, потеря ленивости, переписать шаблон и skit-x |
| C | fx | порядок, хуки, `Replace`, value groups для `skit add` | рефлексия, ошибки на старте, против канона, зависимость клиентов, апстрим без релизов |
| D | samber/do | ближе всего к `dim`: `(T, error)`, health checks, override, shutdown по зависимостям | локатор со 188 модулями, внутренности не проверены; меняет только то, что A чинит в `dim` |
| E | CLI вписывает проводку (поверх A) | `skit add` сам правит deps.go, `Initializers`, `Install`, `initWorkers`, а не печатает | снять возражение `cmd/skit/add.go:1405-1409`: правка только у маркера, без маркера — печать, как сейчас; после правки — gofmt и сборка |

### 8.2. Рекомендация

**A сейчас, E следом. B, C и D — не брать.**

Факты, на которых она стоит:

- Ни один первоисточник не советует DI-контейнер; Google требует «least mechanism» и относит
  service locator к нежелательному (§4.1).
- Wire архивирован; самый заметный преемник — форк с 16 модулями; дженериков в апстриме нет (§2).
- fx — рефлексия, ошибки на старте, последний релиз 2025-05-13 (§3.2). samber/do — 188 модулей
  (§3.3).
- Граф skit мал: 10 полей в шаблоне, 26 в skit-x; ~1,1 тыс. и ~1,7 тыс. строк проводки (§5.2).
  Three Dots живут с `main.go` на 2000 строк.
- Внешний контур skit уже совпадает с каноном §4.4 (§5.3).
- Оба воспроизведённых сбоя (§7.1, §7.2) вызваны паникой и кешем ошибки в `dim` и принудительным
  разрешением провайдера, а не отсутствием контейнера.

Выводы:

- Главное, что дали бы Wire и fx, — ошибка-значение на старте вместо паники в запросе. Это же дают
  исправление `dim` и прогрев инфраструктуры в начале команды.
- Полноту графа Wire проверяет при генерации; тест полноты проверяет её при `go test` — слабее, но
  без шага генерации и без потери ленивости.
- Единственное, чего не даёт A, — автоматический сбор новых компонентов (value groups у fx,
  наборы у Wire). E закрывает это обычным Go: генератор правит файл у маркера.
- Брать D ради `(T, error)` и health checks — значит заменить свой локатор чужим ради того, что
  дешевле добавить в `dim`.

### 8.3. Что входит в A и E

Порядок — как в research-errors §9: сначала то, что не ломает API.

1. **Без слома API.**
   - Шаблон и skit-x: `errors.Join(err, closer.CloseSync())` на ошибке `initDeps` (§7.3).
   - skit-x: `auditbus.Register` — из инициализатора в опцию или runnable, чтобы `InitDeps` ничего
     не разрешал (§7.1, §7.6).
   - `app.InitDeps`: перехват паники инициализатора и возврат ошибкой (§7.1).
   - `dim`: не кешировать ошибку — повтор при следующем вызове; строить ресурс под своим ctx
     (`context.WithoutCancel` и свой тайм-аут), а не под ctx первого вызывающего (§7.2). Если
     поведение `Once` менять нельзя — новые конструкторы рядом (add-only, research-mods §1.2 п. 1).
   - Шаблон: шаг прогрева в команде — провайдеры инфраструктуры, которые команда использует,
     разрешаются до `app.Run` и возвращают ошибку (Q2).
   - Шаблон: тест полноты `Deps` — после `InitDeps` с полным конфигом каждое поле-провайдер не nil;
     рефлексия — только в тесте (§7.5).
   - Правило в `app/doc.go`: инициализатор читает чужие поля только внутри замыканий; телеметрия
     создаётся до `InitDeps`, как `Logger` и `Metrics` (§7.4).
   - `migrate` — через `deps.Storage` и `app.RunCommand` (§7.8); исправить комментарий
     `grpc_bootstrap` (§7.7).
   - Тайм-аут на `CloseSync`; ошибку `CloseSync` — наружу из `app.Run` (§7.9, §7.10).
2. **Со сломом API** — вместе со списком «До 1.0.0» в research-techdebt.md:
   - `Initializer` с ctx (`:77`);
   - closer на `Run` вместо глобального (`:51`, `:123`);
   - логгер в `dim` и `closer` вместо глобального `slog` (`:76`);
   - провайдер с ошибкой вместо паники (`:46`, Q1).
3. **E.** Маркеры в deps.go, routes.go и server.go шаблона. `skit add` вставляет строку у
   маркера; нет маркера — печатает, как сейчас (Q4).

### 8.4. Когда пересмотреть

Триггеры (*вывод* из §4.3):

- много бинарников или entrypoints с общими наборами провайдеров, как 12 injectors у Grafana;
- модули для skit начнут писать независимые команды и подключать их как готовые компоненты;
- проводка одного сервиса станет болью сама по себе, а не из-за дефектов §7;
- тест полноты и прогрев пропускают ошибки, которые поймал бы граф.

Если инструмент понадобится:

- для шаблона — Wire через goforj/wire: вывод генератора — обычный Go, это ближе всего к канону;
  цена — ленивость и шаг генерации (*вывод*);
- fx — только если skit станет платформой модулей, как компонентная модель Datadog Agent.

---

## 9. Открытые вопросы

- **Q1. Ошибки `dim`.** Оставить паники «по дизайну» (`research-techdebt.md:46`) и только убрать
  кеш ошибки — или ввести провайдер с `(T, error)`. Add-only рядом с `Once` или замена до 1.0.
- **Q2. Fail-fast.** Прогревать инфраструктуру на старте каждой команды (как фактически делает
  skit-x через `initAuditLog`) или сохранить ленивость шаблона. Что считать инфраструктурой. Как
  совместить с «реплика `http` не ходит в брокер» (`research-techdebt.md:209`).
- **Q3. `Initializer` с ctx и closer на `Run`.** Делать до 1.0 вместе с глобальным `slog`?
- **Q4. `skit add` и существующие файлы.** Править у маркеров или печатать, как сейчас; как снять
  возражение `cmd/skit/add.go:1405-1409` (нумерация миграций, контейнер приложения).
- **Q5. Порядок инициализаторов.** Хватит правила и теста — или `dim` должен сам строить порядок?
  Топологическая сортировка — по сути маленький Wire в рантайме.
- **Q6. Подмена провайдеров в тестах приложения** без Docker — нужна ли поддержка вроде
  `fx.Replace`.
- **Q7. Бюджет остановки.** ~2 × `ShutdownTimeout` плюс closer против grace period пода; пауза
  перед закрытием listener (`research-techdebt.md:208`).
- **Q8. Пробелы исследования.** Дженерики в goforj/wire; интерфейсы и тайм-ауты samber/do;
  поведение fx при сбое старта; стоимость старта fx; размер графа сервиса vertical; мнения на
  Reddit (недоступны); опросов о DI-инструментах нет.

---

## 10. Источники

- Wire: [github.com/google/wire](https://github.com/google/wire), [guide.md](https://github.com/google/wire/blob/main/docs/guide.md),
  [faq.md](https://github.com/google/wire/blob/main/docs/faq.md), [best-practices.md](https://github.com/google/wire/blob/main/docs/best-practices.md),
  [#434](https://github.com/google/wire/pull/434), [go-cloud#3614](https://github.com/google/go-cloud/issues/3614),
  [pkg.go.dev](https://pkg.go.dev/github.com/google/wire); Go blog — [go.dev/blog/wire](https://go.dev/blog/wire) (2018-10-09).
- Форки: [goforj/wire](https://github.com/goforj/wire), [wireinject/wire](https://github.com/wireinject/wire),
  [avianlabs/wire](https://github.com/avianlabs/wire), [whyor](https://github.com/Medzoner/whyor),
  [shanjunmei/dig](https://github.com/shanjunmei/dig).
- fx и dig: [pkg.go.dev/go.uber.org/fx](https://pkg.go.dev/go.uber.org/fx), [changelog](https://uber-go.github.io/fx/changelog.html),
  [pkg.go.dev/go.uber.org/dig](https://pkg.go.dev/go.uber.org/dig).
- samber/do: [github.com/samber/do](https://github.com/samber/do), [do.samber.dev](https://do.samber.dev/docs/getting-started).
- Run-группы: [errgroup](https://pkg.go.dev/golang.org/x/sync/errgroup), [oklog/run](https://github.com/oklog/run).
- Фреймворки: [Kratos и Wire](https://go-kratos.dev/docs/guide/wire/), [goctl svc.tpl](https://github.com/zeromicro/go-zero/blob/master/tools/goctl/api/gogen/svc.tpl),
  [Encore, 2026-11-18](https://encore.dev/articles/go-dependency-injection), [Goa](https://github.com/goadesign/goa).
- Канон: [Google Style Guide](https://google.github.io/styleguide/go/guide), [Best Practices](https://google.github.io/styleguide/go/best-practices),
  [Uber Go Style Guide](https://github.com/uber-go/guide/blob/master/style.md), [Go Proverbs](https://go-proverbs.github.io/),
  [Bourgon 2017](https://peter.bourgon.org/blog/2017/06/09/theory-of-modern-go.html), [Johnson 2016](https://www.gobeyond.dev/standard-package-layout/),
  [Ryer 2024](https://grafana.com/blog/2024/02/09/how-i-write-http-services-in-go-after-13-years/),
  [Three Dots](https://threedots.tech/episode/when-you-should-not-use-frameworks/), [rednafi 2025](https://rednafi.com/go/di-frameworks-bleh/),
  [VictoriaMetrics 2025](https://victoriametrics.com/blog/go-graceful-shutdown/), [HN 44086235](https://news.ycombinator.com/item?id=44086235).
- skit: `app/`, `dim/`, `closer/`, `worker/`, `cmd/skit/add.go`, `tmpl/full/`, `tmpl/grpc/`;
  skit-x: `internal/app/deps/`, `internal/app/server/`, `internal/cmd/`, `internal/tests/`.
