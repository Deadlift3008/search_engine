# searchapi

searchapi ищет по уже проиндексированным страницам. `GET /search` переводится в запрос BM25 к Elasticsearch. Своей базы у сервиса нет: индекс `wiki_pages` создаёт и наполняет indexer.

```mermaid
flowchart LR
  client[GET_search] --> api[SearchAPI]
  api -->|"POST wiki_pages/_search"| es[Elasticsearch]
  es -->|hits| api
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

Поля `title` и `body` имеют тип `text`. Для таких полей Elasticsearch считает релевантность по BM25. `best_fields` оценивает каждое поле отдельно и оставляет лучшее, поэтому совпадение в заголовке не тонет в длинном тексте. `title^3` утраивает эту оценку, `body^1` оставляет оценку текста как есть. Сортировка в запросе не задаётся: хиты идут по `_score` от большего к меньшему.

`from` пропускает уже показанные результаты, `size` ограничивает страницу. Без этих параметров берутся `0` и `10`. Пустой `q`, отрицательный `from` и `size` вне диапазона от 1 до 100 отвечают `400`.

Ответ содержит только заголовок, адрес и оценку:

```json
{"hits":[{"title":"Elasticsearch","url":"https://en.wikipedia.org/wiki/Elasticsearch","score":12.3}]}
```

Число `score` приходит из `_score` как есть и зависит от всего индекса. Пустая выдача — `{"hits":[]}`.

## Запуск

Нужны Go 1.23+ и Elasticsearch, который поднимает indexer.

```bash
cp .env.example .env
make run
```

Сервис слушает `:8082`. Без `ELASTICSEARCH_URL` он не стартует. Индекс по умолчанию — alias `wiki_pages`. При старте searchapi сам индекс не создаёт: он ждёт, пока alias указывает на один физический индекс, refresh проходит успешно, а health этого индекса `yellow` или `green`. Пока alias нет или индекс красный, процесс не начинает слушать порт. Каждый `GET /search` идёт в alias, поэтому после ручного `switch` следующий запрос уже читает новый физический индекс.

```bash
make test
make lint
```

`TestSearchAcceptance` выполняется, если задан `ELASTICSEARCH_URL`. Тест создаёт свой индекс, проверяет поиск по title и body, больший вес заголовка, убывание score и пагинацию, затем индекс удаляет. `TestReadyAlias` проверяет alias и health через локальный HTTP. `TestWaitAliasReadyLive` при `ELASTICSEARCH_URL` ждёт появления alias и отказывается стартовать без него.
