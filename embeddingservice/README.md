# embeddingservice

embeddingservice считает вектор текста выбранной моделью и отдаёт его по gRPC. Indexer вызывает `Embed` для заголовка и тела страницы и записывает вектор в поле `embedding` документа `wiki_pages`. Повтор одного и того же текста берётся из Redis, если задан `REDIS_URL`. Elasticsearch хранит готовые числа как `dense_vector` со сходством `cosine`.

```mermaid
flowchart LR
  indexer[indexer] -->|"Embed text"| embed[embeddingservice]
  embed -->|"GET or SET"| redis[Redis]
  embed -->|vector| indexer
  indexer -->|bulk| es[Elasticsearch]
```

`searchapi` вызывает тот же `Embed` для текста запроса и ищет ближайшие документы запросом kNN по полю `embedding`. `GET /search` по-прежнему отвечает BM25 по `title` и `body`.

## Контракт

Файл `embedding.proto`, пакет `embedding.v1`:

```protobuf
service EmbeddingService {
  rpc Embed(EmbedRequest) returns (EmbedResponse);
}
message EmbedRequest { string text = 1; }
message EmbedResponse { repeated float vector = 1; }
```

Ответ — один вектор длины `EMBEDDING_DIMS`. Другая длина завершает RPC кодом `INTERNAL`.

Go-клиент сгенерирован в `indexer/internal/embedding/pb` и закоммичен, поэтому сборка indexer не вызывает `protoc`. Python-стабы появляются при сборке образа из того же proto.

Indexer отправляет одну строку: заголовок, перевод строки, тело. Это те же строки, которые он уже достаёт из HTML. Ошибка `Embed` для страницы уходит в `fail` краулера, и страница остаётся без подтверждения.

## Модель

`EMBEDDING_MODEL` по умолчанию `all-MiniLM-L6-v2`. `EMBEDDING_DIMS` по умолчанию `384`. После загрузки модели процесс сверяет длину вектора с `EMBEDDING_DIMS` и останавливается при расхождении. Если модель не загрузилась, процесс тоже останавливается и не подставляет другую модель.

`encode` вызывается с `normalize_embeddings=False`, поэтому в ответе те числа, которые вернула модель. Близкие по смыслу тексты получают близкие векторы. Сравнение косинусом делает Elasticsearch по полю `embedding`.

При старте процесс загружает модель, один раз вызывает `encode("warmup")` и только потом слушает `0.0.0.0:50051`. Строка `listening` в логе значит, что пробный прогон уже закончился и сервис принимает запросы. Пул gRPC — 4 потока.

## Кэш

Ключ Redis: `embed:v1:{model}:{dims}:{sha256(text)}`. Значение — бинарные `float32`. Попадание не вызывает модель. Промах считает вектор и записывает его в Redis. Если Redis недоступен, сервис считает вектор моделью и отвечает как обычно. Пустой `REDIS_URL` выключает кэш. TTL нет: для той же модели и того же текста вектор не устаревает. Смена модели меняет ключ.

Каждый `Embed` пишет одну строку: число символов, длина вектора, `cache=hit`, `cache=miss` или `cache=off`, время и начало текста. Полоски `Batches` от модели в лог не попадают.

```text
embeddingservice: embed chars=1200 dims=384 cache=miss took=0.083s text='Elasticsearch Elasticsearch is a search engine...'
```

Проверка здоровья тоже вызывает `Embed`, поэтому между страницами встречается `text='health'`.

Смотреть вместе с indexer:

```bash
docker compose logs -f embedding-service indexer
```

## Образ

База `python:3.11-slim`. Версии закреплены в `requirements.txt`: `grpcio` 1.68.1, `redis` 5.2.1, `torch` 2.4.1, `transformers` 4.46.3, `sentence-transformers` 3.3.1. `torch` 2.4.1 — сборка для CPU, без CUDA-колёс.

Модель по умолчанию скачивается на этапе `docker build` и остаётся в слое образа. Дальше процесс работает с `HF_HUB_OFFLINE=1` и `TRANSFORMERS_OFFLINE=1`, поэтому старт контейнера не ходит в Hugging Face. Другая `EMBEDDING_MODEL` в этом образе без сети не загрузится.

Healthcheck — `python healthcheck.py`. Он вызывает `Embed` с текстом `health` и завершается с кодом 0, когда длина ответа равна `EMBEDDING_DIMS`. В общем compose порт на хосте — `${EMBEDDING_PUBLISH:-50051}`. Indexer внутри сети compose ходит на `embedding-service:50051`. Redis внутри сети — `redis:6379`.

## Локальный запуск

Из каталога `embeddingservice`, с Python 3.11:

```bash
pip install -r requirements.txt
python -m grpc_tools.protoc -I. --python_out=. --grpc_python_out=. embedding.proto
python server.py
python -m unittest test_embed.py
```

Первый запуск вне образа скачивает модель в кэш Hugging Face. Вместе со стеком сервис поднимается из корня репозитория:

```bash
docker compose up --build -d embedding-service
```
