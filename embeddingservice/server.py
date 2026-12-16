"""gRPC server that embeds text with all-MiniLM-L6-v2."""

import logging
import time
from concurrent import futures

import grpc
from sentence_transformers import SentenceTransformer

import embedding_pb2
import embedding_pb2_grpc

MODEL_NAME = "all-MiniLM-L6-v2"
DIMS = 384
LISTEN = "0.0.0.0:50051"
PREVIEW = 80

log = logging.getLogger("embeddingservice")


def preview(text: str) -> str:
    flat = " ".join(text.split())
    if len(flat) <= PREVIEW:
        return flat
    return flat[:PREVIEW] + "..."


class EmbeddingService(embedding_pb2_grpc.EmbeddingServiceServicer):
    def __init__(self, model: SentenceTransformer) -> None:
        self._model = model

    def Embed(self, request, context):
        started = time.perf_counter()
        vector = self._model.encode(
            request.text,
            normalize_embeddings=False,
            show_progress_bar=False,
        )
        values = [float(item) for item in vector.tolist()]
        if len(values) != DIMS:
            log.info(
                "embed failed chars=%d dims=%d text=%r",
                len(request.text),
                len(values),
                preview(request.text),
            )
            context.abort(grpc.StatusCode.INTERNAL, f"expected {DIMS} dimensions, got {len(values)}")
        took = time.perf_counter() - started
        log.info(
            "embed chars=%d dims=%d took=%.3fs text=%r",
            len(request.text),
            len(values),
            took,
            preview(request.text),
        )
        return embedding_pb2.EmbedResponse(vector=values)


def serve() -> None:
    logging.basicConfig(level=logging.INFO, format="embeddingservice: %(message)s")
    log.info("loading %s", MODEL_NAME)
    model = SentenceTransformer(MODEL_NAME)
    model.encode("warmup", normalize_embeddings=False, show_progress_bar=False)
    log.info("loaded %s", MODEL_NAME)
    server = grpc.server(futures.ThreadPoolExecutor(max_workers=4))
    embedding_pb2_grpc.add_EmbeddingServiceServicer_to_server(EmbeddingService(model), server)
    server.add_insecure_port(LISTEN)
    server.start()
    log.info("listening %s", LISTEN)
    server.wait_for_termination()


if __name__ == "__main__":
    serve()
