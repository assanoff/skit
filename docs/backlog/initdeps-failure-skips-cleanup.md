---
worth: yes
where: app/app.go:39
added: 2026-12-11
---
# сбой в app.InitDeps роняет старт без очистки уже созданного

`app.InitDeps` (`app/app.go:31-48`) не перехватывает панику инициализатора. Провайдеры `dim`
паникуют на ошибке фабрики, так что любой инициализатор, который разрешает провайдер сразу,
роняет процесс прямо из `InitDeps`. Cleanup уже зарегистрированных ресурсов при этом не
выполняется.

Воспроизведено на skit-x `serve` при недоступном Postgres: через 30 с проверки процесс падает
паникой. Стек:
- `server.New` → `initDeps` → `app.InitDeps` (`app/app.go:39`);
- → `initAuditLog`: `auditbus.Register(c.Bus(ctx), c.AuditLog(ctx))`
  (`skit-x/internal/app/deps/auditlog.go:42`);
- → паника в `dim/resource.go:76`.

Ни один cleanup не выполнился. Из-за того же принудительного разрешения к Postgres подключается
каждый процесс skit-x.

Тот же итог — без очистки — и у ошибки, возвращённой из `InitDeps`:
- `server.New` в шаблоне возвращает её без `closer.CloseSync()`
  (`cmd/skit/templates/full/internal/app/server/server.go.tmpl:48-51`), а ошибку опции — с ним
  (`:56`); в skit-x так же (`skit-x/internal/app/server/server.go:66-69` против `:75`);
- `app.Run` с отложенным `CloseSync` уже не запускается, поэтому, например, `tel.Shutdown` из
  `initTelemetry` не вызывается;
- комментарий `InitDeps` обещает, что уже зарегистрированное закроется «when the caller closes»,
  но вызывающий в шаблоне не закрывает.

Направление исправления:
- `initDeps` перехватывает панику инициализатора и возвращает её ошибкой;
- шаблон: `errors.Join(err, closer.CloseSync())` на ошибке `initDeps`, как уже сделано для опций
  и в примере `app/doc.go:22-23`;
- skit-x: `auditbus.Register` — из инициализатора в опцию или runnable, чтобы `InitDeps` ничего не
  разрешал.

Найдено в исследовании сборки зависимостей (`research-wire.md` §7 п. 1 и 3). Его вывод: слабые
места skit — в корректности сборки, а не в размере графа. Wire или fx здесь не нужны.
