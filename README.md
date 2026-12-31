# Поисковый движок

Один `docker compose` собирает краулер, indexer, embeddingservice и searchapi и поднимает PostgreSQL, Kafka, Redis и Elasticsearch. Краулер скачивает статьи английской Википедии, indexer кладёт их в индекс `wiki_pages` вместе с вектором, searchapi ищет по ним через `GET /search` и `GET /semantic`.

```mermaid
flowchart LR
  fetch[crawler_fetch] --> kafka[Kafka]
  kafka --> parse[crawler_parse]
  parse --> kafka
  fetch --> pg[Postgres]
  parse --> pg
  api[crawler_api] --> pg
  indexer[indexer] --> api
  indexer --> embed[embedding_service]
  indexer --> es[Elasticsearch]
  searchapi[searchapi] --> embed
  searchapi --> es
```

Снаружи открыты такие порты:

| Сервис | Порт |
| --- | --- |
| PostgreSQL | 5433 |
| Kafka | 9092 |
| Elasticsearch | 9200 |
| API выдачи страниц | 8081 |
| Поиск | 8082 |
| Эмбеддинги | 50051 |

Внутри сети сервисы ходят друг к другу по именам `postgres`, `kafka`, `redis`, `elasticsearch`, `crawler-api` и `embedding-service`. Kafka слушает `kafka:9094` для контейнеров и `localhost:9092` для программ на хосте.

Файлы `crawler/docker-compose.yml` и `indexer/docker-compose.yml` остаются для локального запуска отдельных частей (`make db`, `make kafka`, `make es`). Их нельзя поднимать вместе с этим файлом: порты совпадут.

## Что нужно

Нужны Docker с Compose, свободные порты из таблицы и исходящий доступ к `en.wikipedia.org`. По умолчанию обход короткий: сид `https://en.wikipedia.org/wiki/Elasticsearch`, глубина 1 и не больше 5 страниц. Глубина 1 означает саму статью и страницы, на которые она ссылается.

## Запуск

Из корня репозитория:

```bash
docker compose up --build -d
```

Первая сборка скачивает образы и компилирует сервисы. Образ `embedding-service` тяжёлый: в него входит PyTorch и модель `all-MiniLM-L6-v2`. Миграции применяет одноразовый контейнер `migrate`, затем стартуют `crawler-fetch`, `crawler-parse`, `crawler-api`, `redis`, `embedding-service`, `indexer` и `searchapi`.

Логи всех сервисов:

```bash
docker compose logs -f crawler-fetch crawler-parse crawler-api indexer searchapi embedding-service
```

По ним видно ход работы. `fetch` пишет `fetched` после скачивания, `parse` пишет `parsed` с заголовком и числом новых ссылок, `api` пишет `deliver` и `ack`, `indexer` пишет `indexed` либо `no pages, retry in ...`, `searchapi` пишет каждый запрос с числом хитов, `embedding-service` пишет `embed` с длиной текста, числом измерений и началом текста. Пустые опросы выдачи в лог не попадают.

Индекс появляется не сразу: страница должна скачаться, разбраться и уйти в Elasticsearch. Пока документов меньше двух, поиск по сиду уже может отвечать, но ссылка со страницы ещё не проиндексирована.

```bash
curl -s localhost:9200/wiki_pages/_count
```

Когда `"count"` больше 1, конвейер прошёл хотя бы одну ссылку.

## Эмбеддинги

`embedding-service` считает вектор предложения моделью из `EMBEDDING_MODEL` и отдаёт его по gRPC `Embed`. По умолчанию это `all-MiniLM-L6-v2` и `EMBEDDING_DIMS=384`. Повтор того же текста читается из Redis. Indexer вызывает сервис для заголовка и текста страницы и кладёт результат в поле `embedding` индекса `wiki_pages`: `dense_vector`, сходство `cosine`. Elasticsearch сам векторы не строит. `GET /semantic` берёт вектор запроса у того же сервиса и ищет ближайшие документы запросом kNN.

Слушает порт `50051`. Строка `embed` появляется на каждый вызов, проверка здоровья видна как `text='health'`. В логе indexer строка `indexed` появляется уже после того, как вектор записан вместе с документом. Смена модели или длины вектора требует новый физический индекс: в `_meta` хранятся `embedding_model` и `embedding_dims`.

## Запросы

Найти статью про Elasticsearch:

```bash
curl -s 'localhost:8082/search?q=elasticsearch&from=0&size=10'
```

Ответ содержит хиты с `title`, `url` и `score`. Оценка — BM25, заголовок весит больше текста. Пример формы ответа:

```json
{"hits":[{"title":"Elasticsearch","url":"https://en.wikipedia.org/wiki/Elasticsearch","score":12.3}]}
```

Число `score` зависит от уже проиндексированных страниц.

Две соседние страницы выдачи не пересекаются. Слово `the` есть почти в каждом английском тексте, а анализатор индекса его не выбрасывает:

```bash
curl -s 'localhost:8082/search?q=the&from=0&size=1'
curl -s 'localhost:8082/search?q=the&from=1&size=1'
```

Пустой запрос отклоняется:

```bash
curl -s -o /dev/null -w '%{http_code}\n' 'localhost:8082/search?q='
```

Код ответа — `400`. Так же отвечают отрицательный `from` и `size` вне диапазона от 1 до `SEARCH_MAX_SIZE`. Без `from` и `size` берутся `SEARCH_DEFAULT_FROM` и `SEARCH_DEFAULT_SIZE`, по умолчанию `0` и `10`. Веса полей задают `SEARCH_TITLE_BOOST` и `SEARCH_BODY_BOOST`, по умолчанию 3 и 1.

Семантический поиск ищет ближайшие по смыслу страницы:

```bash
curl -s 'localhost:8082/semantic?q=how+search+engines+work&k=10'
```

searchapi вызывает `Embed` с текстом запроса, получает 384 числа и ищет ближайшие документы в поле `embedding`. `k` — сколько хитов вернуть, по умолчанию `SEARCH_DEFAULT_K` (10). Сколько кандидатов смотрит Elasticsearch, задаёт `SEARCH_NUM_CANDIDATES` (100). Оценка kNN — косинусное сходство, переведённое Elasticsearch в `(1 + cosine) / 2`. В выдачу попадают страницы, у которых уже записан вектор. Пустой `q` и `k` вне диапазона от 1 до `SEARCH_MAX_K` (100) отвечают `400`.

## Метрики

searchapi пишет длительность запроса в лог и отдаёт счётчики на `GET /metrics`: запросы, ошибки, пустые выдачи, `p50` и `p95`.

Качество выдачи считает модуль `eval` на своей фикстуре: 143 страницы разных тем и 49 размеченных запросов. Прогон создаёт отдельный индекс, поднимает searchapi с текущими `SEARCH_*` и печатает JSON с `recall`, `hit_rate`, `mrr`, `ndcg`, latency и параметрами запуска. Живой `wiki_pages` он не трогает. Нужны Elasticsearch и embedding-service.

```bash
cd eval
SEARCH_TITLE_BOOST=3 SEARCH_NUM_CANDIDATES=100 go run ./cmd/eval > /tmp/base.json
SEARCH_TITLE_BOOST=1 SEARCH_NUM_CANDIDATES=20 SEARCH_MAX_K=20 go run ./cmd/eval > /tmp/tuned.json
```

Сравниваются поля `search.ndcg`, `semantic.ndcg`, `mrr`, `recall`, `hit_rate` и `p95_ms`. Если `SEARCH_NUM_CANDIDATES` меньше `SEARCH_MAX_K`, прогон сам опускает потолок `k` у дочернего searchapi.

Несколько конфигураций можно прогнать сразу. Файл [`eval/testdata/configs.json`](eval/testdata/configs.json) задаёт именованные наборы `SEARCH_*`. Путь к файлу можно передать аргументом или через `EVAL_CONFIGS`. `go run ./cmd/sweep` один раз считает векторы фикстуры, поднимает до `EVAL_PARALLEL` процессов searchapi (по умолчанию 2) и печатает общий JSON: все `runs`, лучший `search.ndcg` и `semantic.ndcg`, дельту к конфигурации `base`.

```bash
cd eval
ELASTICSEARCH_URL=http://localhost:9200 EMBEDDING_ADDR=localhost:50051 go run ./cmd/sweep > /tmp/sweep.json
```

## Больше страниц

Глубина 2 и потолок 100 страниц — те же пределы, что у краулера без этого файла. Их нужно задать до запуска. Уже скачанные страницы при повторном запуске не качаются заново, поэтому для нового лимита удобнее начать с пустых данных.

```bash
docker compose down -v
CRAWL_DEPTH=2 CRAWL_MAX_PAGES=100 docker compose up --build -d
```

## Остановка

```bash
docker compose down
```

Эта команда гасит контейнеры и оставляет данные PostgreSQL и Elasticsearch. Следующий `up` продолжает тот же обход.

```bash
docker compose down -v
```

Флаг `-v` удаляет volume. Индекс и скачанные страницы пропадают.

## Сквозной тест

Тест поднимает тот же `docker-compose.yml` отдельным проектом `search-engine-e2e` на портах `15433`, `19092`, `19200`, `18081` и `18082`. Он не трогает контейнеры и volume основного запуска. Нужны интернет до Википедии и свободные тестовые порты.

```bash
cd e2e
go test -count=1 -timeout 30m
```

Тест ждёт минимум две проиндексированные страницы, находит сид запросом `elasticsearch`, проверяет, что две страницы по слову `the` не совпадают, и вызывает `GET /semantic?q=how+search+engines+work&k=10`. У семантических хитов есть `title`, `url` и `score`, оценки идут по убыванию. Ровно пять документов он не требует: отдельная загрузка может не успеть.
