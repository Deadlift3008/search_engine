# searchapi

searchapi ищет по уже проиндексированным страницам. `GET /search` переводится в запрос BM25 к Elasticsearch. `GET /semantic` считает вектор запроса через embedding-service и ищет ближайшие документы по полю `embedding`. Своей базы у сервиса нет: индекс `wiki_pages` создаёт и наполняет indexer.

```mermaid
flowchart LR
  client[GET_search] --> api[SearchAPI]
  api -->|"POST wiki_pages/_search"| es[Elasticsearch]
  es -->|hits| api
  semantic[GET_semantic] --> api
  api -->|"Embed q"| embed[embedding_service]
  embed -->|vector_384| api
  api -->|"knn embedding"| es
```

## Запрос

`GET /search?q=distributed+systems&from=0&size=10` становится `POST wiki_pages/_search`:

```json
{
  "from": 0,
  "size": 10,
  "_source": ["title", "url"],
  "query": {
    "multi_match": {
      "query": "distributed systems",
      "fields": ["title^3", "body^1"],
      "type": "best_fields"
    }
  }
}
```

Поля `title` и `body` имеют тип `text`. Для таких полей Elasticsearch считает релевантность по BM25. `best_fields` оценивает каждое поле отдельно и оставляет лучшее, поэтому совпадение в заголовке не тонет в длинном тексте. Этот тип запроса задан в коде. По умолчанию `title^3` утраивает оценку заголовка, `body^1` оставляет оценку текста как есть. Веса задаются `SEARCH_TITLE_BOOST` и `SEARCH_BODY_BOOST` и могут быть дробными. Остальные параметры сравнения тоже читаются из окружения: `SEARCH_DEFAULT_FROM`, `SEARCH_DEFAULT_SIZE`, `SEARCH_MAX_SIZE`, `SEARCH_DEFAULT_K`, `SEARCH_MAX_K` и `SEARCH_NUM_CANDIDATES`. Сортировка в запросе не задаётся: хиты идут по `_score` от большего к меньшему.

`from` пропускает уже показанные результаты, `size` ограничивает страницу. Без этих параметров берутся `SEARCH_DEFAULT_FROM` и `SEARCH_DEFAULT_SIZE`, по умолчанию `0` и `10`. Пустой `q`, отрицательный `from` и `size` вне диапазона от 1 до `SEARCH_MAX_SIZE` (по умолчанию 100) отвечают `400`.

Ответ содержит только заголовок, адрес и оценку:

```json
{"hits":[{"title":"Elasticsearch","url":"https://en.wikipedia.org/wiki/Elasticsearch","score":12.3}]}
```

Число `score` приходит из `_score` как есть и зависит от всего индекса. Пустая выдача — `{"hits":[]}`.

## Семантический поиск

`GET /semantic?q=how+search+engines+work&k=10` сначала вызывает gRPC `Embed` с текстом `q` и получает 384 числа. Затем уходит `POST wiki_pages/_search`:

```json
{
  "size": 10,
  "knn": {
    "field": "embedding",
    "query_vector": [0.1, 0.2],
    "k": 10,
    "num_candidates": 100
  },
  "_source": ["title", "url"]
}
```

`k` — сколько ближайших документов вернуть. По умолчанию берётся `SEARCH_DEFAULT_K` (10), допустимо от 1 до `SEARCH_MAX_K` (100). `num_candidates` в HTTP не передаётся: его задаёт `SEARCH_NUM_CANDIDATES` (100). Elasticsearch смотрит столько кандидатов и из них выбирает лучшие `k`. `SEARCH_NUM_CANDIDATES` должен быть не меньше `SEARCH_MAX_K`. `size` равен `k`, чтобы выдача не обрезалась значением по умолчанию.

Поле `embedding` — `dense_vector`, 384, сходство `cosine`. Elasticsearch 8.15 отдаёт `_score` как `(1 + cosine) / 2`, поэтому оценка около 0.93 означает близкий вектор. Score отдаётся как есть. Оценка BM25 у `/search` и оценка kNN живут на разных шкалах.

Пустой `q` и `k` вне диапазона от 1 до `SEARCH_MAX_K` отвечают `400`. Ошибка `Embed` или Elasticsearch даёт `502`. В kNN попадают документы с полем `embedding`. Страница, проиндексированная до появления вектора, становится видна семантическому поиску после повторной индексации.

```bash
curl -s 'localhost:8082/semantic?q=how+search+engines+work&k=10'
```

Ответ той же формы, что у `/search`: хиты с `title`, `url` и `score`, по убыванию score.

## Запуск

Нужны Go 1.23+, Elasticsearch и embedding-service.

```bash
cp .env.example .env
make run
```

Сервис слушает `:8082`. Без `ELASTICSEARCH_URL` и без `EMBEDDING_ADDR` он не стартует. `EMBEDDING_DIMS` по умолчанию 384 и должен совпадать с embedding-service. Параметры поиска необязательны: без них остаются прежние значения `size` 10, `k` 10, максимум 100, `num_candidates` 100, веса 3 и 1. Неверное число или нарушенное ограничение останавливает процесс. Индекс по умолчанию — alias `wiki_pages`. При старте searchapi сам индекс не создаёт: он ждёт, пока alias указывает на один физический индекс, refresh проходит успешно, а health этого индекса `yellow` или `green`. Пока alias нет или индекс красный, процесс не начинает слушать порт. Каждый `GET /search` и `GET /semantic` идёт в alias, поэтому после ручного `switch` следующий запрос уже читает новый физический индекс.

`GET /metrics` отдаёт текстовый снимок: число запросов, ошибки `400`/`502`, пустые выдачи и latency `p50`/`p95` отдельно для `/search` и `/semantic`. В логе успешного запроса рядом с `hits=` пишется `took=`.

```bash
make test
make lint
curl -s localhost:8082/metrics
```

`TestSearchAcceptance` выполняется, если задан `ELASTICSEARCH_URL`. Тест создаёт свой индекс, проверяет поиск по title и body, больший вес заголовка, убывание score и пагинацию, затем индекс удаляет. `TestReadyAlias` проверяет alias и health через локальный HTTP. `TestWaitAliasReadyLive` при `ELASTICSEARCH_URL` ждёт появления alias и отказывается стартовать без него.
