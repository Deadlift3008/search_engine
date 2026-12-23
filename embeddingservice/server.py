"""gRPC server that embeds text with a configured sentence-transformer model."""

import logging
import os
import sys
import time
from concurrent import futures

import grpc

import embedding_pb2
import embedding_pb2_grpc
from cache import VectorCache, cache_key, open_cache

DEFAULT_MODEL = "all-MiniLM-L6-v2"
DEFAULT_DIMS = 384
LISTEN = "0.0.0.0:50051"
PREVIEW = 80

log = logging.getLogger("embeddingservice")


def preview(text: str) -> str:
    flat = " ".join(text.split())
    if len(flat) <= PREVIEW:
        return flat
    return flat[:PREVIEW] + "..."


def env_model() -> str:
    value = os.environ.get("EMBEDDING_MODEL", DEFAULT_MODEL).strip()
    if value == "":
        return DEFAULT_MODEL
    return value


def env_dims() -> int:
    raw = os.environ.get("EMBEDDING_DIMS", str(DEFAULT_DIMS)).strip()
    if raw == "":
        return DEFAULT_DIMS
    try:
        dims = int(raw)
    except ValueError as err:
        raise SystemExit(f"EMBEDDING_DIMS must be an integer: {raw}") from err
    if dims < 1:
        raise SystemExit("EMBEDDING_DIMS must be positive")
    return dims


class EmbeddingService(embedding_pb2_grpc.EmbeddingServiceServicer):
    def __init__(self, model, model_name: str, dims: int, cache: VectorCache | None) -> None:
        self._model = model
        self._model_name = model_name
        self._dims = dims
        self._cache = cache

    def Embed(self, request, context):
        started = time.perf_counter()
        key = cache_key(self._model_name, self._dims, request.text)
        cached = None if self._cache is None else self._cache.get(key)
        cache_state = "off"
        if cached is not None:
            values = cached
            cache_state = "hit"
        else:
            if self._cache is not None:
                cache_state = "miss"
            vector = self._model.encode(
                request.text,
                normalize_embeddings=False,
                show_progress_bar=False,
            )
            values = [float(item) for item in vector.tolist()]
            if len(values) != self._dims:
                log.info(
                    "embed failed chars=%d dims=%d text=%r",
                    len(request.text),
                    len(values),
                    preview(request.text),
                )
                context.abort(
                    grpc.StatusCode.INTERNAL,
                    f"expected {self._dims} dimensions, got {len(values)}",
                )
            if self._cache is not None:
                self._cache.set(key, values)
        took = time.perf_counter() - started
        log.info(
            "embed chars=%d dims=%d cache=%s took=%.3fs text=%r",
            len(request.text),
            len(values),
            cache_state,
            took,
            preview(request.text),
        )
        return embedding_pb2.EmbedResponse(vector=values)


def load_model(model_name: str, dims: int):
    from sentence_transformers import SentenceTransformer

    log.info("loading %s", model_name)
    try:
        model = SentenceTransformer(model_name)
    except Exception as err:
        raise SystemExit(f"cannot load embedding model {model_name}: {err}") from err
    actual = model.get_sentence_embedding_dimension()
    if actual != dims:
        raise SystemExit(f"model {model_name} has {actual} dimensions, EMBEDDING_DIMS is {dims}")
    model.encode("warmup", normalize_embeddings=False, show_progress_bar=False)
    log.info("loaded %s dims=%d", model_name, dims)
    return model


def serve() -> None:
    logging.basicConfig(level=logging.INFO, format="embeddingservice: %(message)s")
    model_name = env_model()
    dims = env_dims()
    model = load_model(model_name, dims)
    cache = open_cache(os.environ.get("REDIS_URL", "").strip(), dims)
    if cache is None:
        log.info("cache disabled")
    else:
        log.info("cache redis")
    server = grpc.server(futures.ThreadPoolExecutor(max_workers=4))
    embedding_pb2_grpc.add_EmbeddingServiceServicer_to_server(
        EmbeddingService(model, model_name, dims, cache),
        server,
    )
    server.add_insecure_port(LISTEN)
    server.start()
    log.info("listening %s", LISTEN)
    server.wait_for_termination()


if __name__ == "__main__":
    try:
        serve()
    except SystemExit as err:
        if err.code not in (0, None):
            print(err, file=sys.stderr)
        raise
