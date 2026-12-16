"""Exit 0 when Embed returns a 384-dimensional vector."""

import sys

import grpc

import embedding_pb2
import embedding_pb2_grpc

DIMS = 384


def main() -> int:
    channel = grpc.insecure_channel("localhost:50051")
    stub = embedding_pb2_grpc.EmbeddingServiceStub(channel)
    try:
        response = stub.Embed(embedding_pb2.EmbedRequest(text="health"), timeout=20)
    except grpc.RpcError as err:
        print(err, file=sys.stderr)
        return 1
    if len(response.vector) != DIMS:
        print(f"dims {len(response.vector)}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
