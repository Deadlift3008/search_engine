# Indexer

Indexer читает ещё не проиндексированные страницы из PostgreSQL, достаёт из HTML заголовок и текст и пачками пишет документы в Elasticsearch. Краулер при этом не меняется: оба сервиса пользуются одной базой.

```mermaid
flowchart LR
  pages[pages] -->|SKIP_LOCKED| workers[IndexerWorkers]
  workers --> extract[TitleAndBody]
  extract --> bulk[ElasticsearchBulk]
  bulk --> wiki[wiki_pages]
  bulk -->|indexed_at| pages
```

## Состояния строки

У страницы два признака. `indexed_at` означает, что документ уже лежит в Elasticsearch. `processing_status` показывает, кто держит строку сейчас.

| status | смысл |
| --- | --- |
| pending | страница ждёт индексации |
| processing | воркер взял строку, время записано в `processing_started_at` |
| failed | извлечение или bulk не прошли, следующий заход берёт строку снова |
| indexed | документ записан, `indexed_at` заполнен |

Воркер выбирает пачку одним запросом: `indexed_at IS NULL`, статус `pending` или `failed`, либо `processing` старше аренды. `FOR UPDATE SKIP LOCKED` отдаёт разным процессам и воркерам разные строки. Успешный документ получает `indexed_at` и статус `indexed`. Ошибочный возвращается в `failed`. `_id` документа равен `pages.id`, поэтому повторная отправка заменяет документ, а не создаёт второй.

Несколько копий процесса запускаются с одним и тем же `.env`. Они не делят строки между собой в памяти: каждая берёт свободные через `SKIP LOCKED`. Если процесс упал и оставил строку в `processing`, другой заберёт её после `INDEX_LEASE` (по умолчанию 5 минут). Уже проиндексированные строки повторный старт не трогает.

## Текст документа

`title` — текст первого `<title>`. `body` — все текстовые узлы, кроме поддеревьев `script` и `style`, схлопнутые в одну строку. Сохранённый краулером `pages.title` не читается. Пустой title допустим.

Индекс `wiki_pages` создаётся при старте, если его ещё нет. Поля: `id` long, `url` keyword, `title` text, `body` text. Пачка уходит одним `POST wiki_pages/_bulk`.

## Запуск

Нужны Go 1.23+, Docker и уже применённые миграции краулера: таблица `pages` создаётся там. Миграции indexer пишутся в отдельную таблицу `indexer_goose_version` и только добавляют колонки индексации.

```bash
cp .env.example .env
make es
make migrate
make run
```

`make es` поднимает один узел Elasticsearch без безопасности на порту `9200`. `make migrate` применяет `migrations` через goose. `make migrate ARGS=status` показывает состояние, `make migrate ARGS=down` снимает последнюю миграцию.

Строка к базе та же, что у краулера, порт `5433`:

```text
DATABASE_URL=postgres://search:search@localhost:5433/search_engine?sslmode=disable
ELASTICSEARCH_URL=http://localhost:9200
```

Без `DATABASE_URL` и `ELASTICSEARCH_URL` сервис не стартует. Остальные параметры можно не задавать: индекс `wiki_pages`, пачка 100, 4 воркера, пауза пустой выборки 2 секунды, аренда 5 минут. Переменная окружения процесса перекрывает `.env`.

Полезные команды:

```bash
make test
make lint
```

`make test` запускает `go test -race ./...`. Тест выборки строк выполняется только если задан `DATABASE_URL`. Сквозной тест `TestIndexPipeline` дополнительно требует `ELASTICSEARCH_URL`: он прогоняет `Indexer.Run` на своих страницах и проверяет документы в отдельном индексе `wiki_pages_it_<id>`. Чужие ещё не проиндексированные строки на время теста скрываются и потом возвращаются в прежнее состояние.
