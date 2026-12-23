"""Exit 0 when Embed returns a vector of EMBEDDING_DIMS."""

import os
import sys

import grpc

import embedding_pb2
import embedding_pb2_grpc

DEFAULT_DIMS = 384


def expected_dims() -> int:
    raw = os.environ.get("EMBEDDING_DIMS", str(DEFAULT_DIMS)).strip()
    if raw == "":
        return DEFAULT_DIMS
    return int(raw)


def main() -> int:
    dims = expected_dims()
    channel = grpc.insecure_channel("localhost:50051")
    stub = embedding_pb2_grpc.EmbeddingServiceStub(channel)
    try:
        response = stub.Embed(embedding_pb2.EmbedRequest(text="health"), timeout=20)
    except grpc.RpcError as err:
        print(err, file=sys.stderr)
        return 1
    if len(response.vector) != dims:
        print(f"dims {len(response.vector)}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
