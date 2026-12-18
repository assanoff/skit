---
worth: later
where: cmd/skit/templates/consumer/config.go.tmpl:15
added: 2026-12-18
---
# Пустой CONSUMER_<X>_FILTERS привязывает очередь RabbitMQ к ключу "", и потребитель ничего не получает

`ConsumerOpts.Filters` сгенерированного потребителя читается из `CONSUMER_<X>_FILTERS` с
`env-delim:","`. Если переменная задана пустой (`CONSUMER_ORDER_FILTERS=` в `.env`), go-flags даёт
`[""]`, а не пустой список. Транспорт `<pkg>_rmq.go` передаёт это в `rabbitmq.ConsumerConfig.RoutingKeys`.
`rabbitmq.NewConsumer` (`broker/rabbitmq/consumer.go:100`) ставит `#` только при `len(keys) == 0`, так что
очередь привязывается к exchange ключом `""`. На topic exchange под него не подходят события с ключом
вроде `order.placed`: потребитель запущен, ошибок нет, сообщений тоже нет. Так же `a, b` даёт ключ `" b"`
с пробелом. Kafka `Filters` не читает.

Найдено 2026-12-18, при code-review 35.9: тот же разбор go-flags включал Kafka-брокер при пустом
`BROKER_ADDRS` — там исправлено (`Broker.Brokers()` в `templates/full-kafka`). Здесь не исправлено сразу,
потому что сам собой этот дефект не возникает: шаблоны не кладут `FILTERS=` в `.env.example`, его надо
задать пустым руками.

Исправить можно в двух местах. В `rabbitmq.NewConsumer`: обрезать пробелы у ключей и выбросить пустые,
до подстановки `#`. Это закроет дефект для всех, кто собирает `ConsumerConfig` из переменных окружения.
Или в шаблоне `rmq.go.tmpl`, так же, как `Brokers()`.
