# Indexer

Indexer забирает страницы у HTTP API краулера, достаёт из HTML заголовок и текст и пачками пишет документы в Elasticsearch. В PostgreSQL он не ходит: аренда и повторные попытки остаются у краулера.

```mermaid
flowchart LR
  workers[IndexerWorkers] -->|"POST deliver"| api[CrawlerAPI]
  api -->|SKIP_LOCKED| pages[pages]
  workers --> extract[TitleAndBody]
  extract --> bulk[ElasticsearchBulk]
  workers -->|"POST ack or fail"| api
```

## Как забираются страницы

Воркер вызывает `POST /v1/pages/deliver` и получает `id`, `url`, `html` и `attempt`. Успешный документ подтверждается `POST /v1/pages/ack` с тем же `attempt`. Ошибка разбора или отдельного документа уходит в `POST /v1/pages/fail`. `_id` в Elasticsearch равен `id` страницы, поэтому повторная выдача заменяет документ.

Пустой ответ и ошибка сети не опрашивают API с постоянной паузой. У каждого воркера свой интервал: перед первым запросом случайная задержка от нуля до `INDEX_BACKOFF_BASE`, дальше decorrelated jitter `min(max, random(base, sleep*3))`. Непустая пачка сбрасывает интервал к базе. Так несколько копий и воркеров не просыпаются одновременно.

## Текст документа

`title` — текст первого `<title>`. `body` — все текстовые узлы, кроме поддеревьев `script` и `style`, схлопнутые в одну строку. Пустой title допустим.

Индекс `wiki_pages` создаётся при старте, если его ещё нет. Поля: `id` long, `url` keyword, `title` text, `body` text. Пачка уходит одним `POST wiki_pages/_bulk`.

## Запуск

Нужны Go 1.23+, Docker, уже запущенный API краулера и Elasticsearch.

```bash
cp .env.example .env
make es
make run
```

`make es` поднимает один узел Elasticsearch без безопасности на порту `9200`. Без `CRAWLER_API_URL` и `ELASTICSEARCH_URL` сервис не стартует. Остальные параметры можно не задавать: индекс `wiki_pages`, пачка 100, 4 воркера, backoff от 200ms до 30s. Переменная окружения процесса перекрывает `.env`.

Полезные команды:

```bash
make test
make lint
```

`make test` запускает `go test -race ./...`. Сквозной тест `TestIndexPipeline` выполняется, если задан `ELASTICSEARCH_URL`: он поднимает локальный HTTP с тем же JSON, что и API краулера, и проверяет документ в отдельном индексе.
