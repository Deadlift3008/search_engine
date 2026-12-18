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

Пустой `deliver` значит, что краулер пока не накопил новых страниц. Ошибка сети значит, что API на этот раз не ответил. В обоих случаях следующий запрос откладывается. Постоянная пауза здесь вредна: несколько процессов и воркеров, запущенных вместе, просыпаются в один момент и одновременно бьют в API и в базу за ним. Это thundering herd.

Пауза поэтому адаптивная и у каждого воркера своя. Перед первым запросом она случайная, от нуля до `INDEX_BACKOFF_BASE`, чтобы старты не совпали. Дальше берётся decorrelated jitter: следующая задержка равномерно случайна между базой и утроенной предыдущей, но не больше потолка.

```text
sleep = min(INDEX_BACKOFF_MAX, random(INDEX_BACKOFF_BASE, previous * 3))
```

Пока ответы пустые или сеть ошибается, интервал растёт и разъезжается между воркерами. Непустая пачка возвращает его к `INDEX_BACKOFF_BASE` (200ms). Потолок `INDEX_BACKOFF_MAX` (30s), чтобы простой не превращался в многоминутное молчание. Аренда, reaper и лимит попыток при этом остаются в API краулера: indexer только подтверждает или отклоняет уже выданную пачку.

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

`make es` поднимает один узел Elasticsearch без безопасности на порту `9200`. Без `CRAWLER_API_URL`, `ELASTICSEARCH_URL` и `EMBEDDING_ADDR` сервис не стартует. `EMBEDDING_ADDR` — адрес gRPC-сервиса, который считает вектор `all-MiniLM-L6-v2`. Остальные параметры можно не задавать: индекс `wiki_pages`, пачка 100, 4 воркера, backoff от 200ms до 30s. Переменная окружения процесса перекрывает `.env`.

Полезные команды:

```bash
make test
make lint
```

`make test` запускает `go test -race ./...`. Сквозной тест `TestIndexPipeline` выполняется, если заданы `ELASTICSEARCH_URL` и `EMBEDDING_ADDR`: он поднимает локальный HTTP с тем же JSON, что и API краулера, индексирует две страницы в отдельный индекс и проверяет, что у каждой сохранён вектор длины 384.
