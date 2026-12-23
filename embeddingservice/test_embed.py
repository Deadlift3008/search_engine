"""Unit tests for embedding cache and config."""

import os
import subprocess
import sys
import unittest
from pathlib import Path

from cache import MemoryCache, RedisCache, cache_key, pack_vector, unpack_vector

ROOT = Path(__file__).resolve().parent


def ensure_proto() -> None:
    pb2 = ROOT / "embedding_pb2.py"
    grpc_pb2 = ROOT / "embedding_pb2_grpc.py"
    if pb2.exists() and grpc_pb2.exists():
        return
    subprocess.check_call(
        [
            sys.executable,
            "-m",
            "grpc_tools.protoc",
            "-I",
            str(ROOT),
            "--python_out",
            str(ROOT),
            "--grpc_python_out",
            str(ROOT),
            str(ROOT / "embedding.proto"),
        ]
    )


ensure_proto()

from server import EmbeddingService, env_dims, env_model  # noqa: E402


class FakeVector:
    def __init__(self, values):
        self._values = values

    def tolist(self):
        return list(self._values)


class FakeModel:
    def __init__(self, dims: int) -> None:
        self.dims = dims
        self.calls = 0

    def encode(self, text, normalize_embeddings=False, show_progress_bar=False):
        self.calls += 1
        values = [0.0] * self.dims
        values[0] = float(len(text))
        return FakeVector(values)


class FakeRequest:
    def __init__(self, text: str) -> None:
        self.text = text


class FakeContext:
    def abort(self, code, message):
        raise RuntimeError(message)


class BrokenRedis:
    def get(self, key):
        raise ConnectionError("redis down")

    def set(self, key, value):
        raise ConnectionError("redis down")


class CacheKeyTest(unittest.TestCase):
    def test_key_uses_model_dims_and_hash(self):
        key = cache_key("all-MiniLM-L6-v2", 384, "hello")
        self.assertTrue(key.startswith("embed:v1:all-MiniLM-L6-v2:384:"))
        self.assertNotIn("hello", key)
        other = cache_key("other-model", 384, "hello")
        self.assertNotEqual(key, other)

    def test_pack_round_trip(self):
        values = [0.5, -1.25, 3.0]
        self.assertEqual(unpack_vector(pack_vector(values), 3), values)


class ConfigTest(unittest.TestCase):
    def tearDown(self):
        os.environ.pop("EMBEDDING_MODEL", None)
        os.environ.pop("EMBEDDING_DIMS", None)

    def test_defaults(self):
        self.assertEqual(env_model(), "all-MiniLM-L6-v2")
        self.assertEqual(env_dims(), 384)

    def test_reads_env(self):
        os.environ["EMBEDDING_MODEL"] = "other-model"
        os.environ["EMBEDDING_DIMS"] = "768"
        self.assertEqual(env_model(), "other-model")
        self.assertEqual(env_dims(), 768)


class EmbedCacheTest(unittest.TestCase):
    def test_miss_writes_cache_and_hit_skips_model(self):
        model = FakeModel(4)
        cache = MemoryCache()
        service = EmbeddingService(model, "model-a", 4, cache)
        first = service.Embed(FakeRequest("alpha"), FakeContext())
        second = service.Embed(FakeRequest("alpha"), FakeContext())
        self.assertEqual(model.calls, 1)
        self.assertEqual(list(first.vector), list(second.vector))
        self.assertEqual(len(first.vector), 4)

    def test_other_text_or_model_is_miss(self):
        cache = MemoryCache()
        first_model = FakeModel(4)
        first = EmbeddingService(first_model, "model-a", 4, cache)
        first.Embed(FakeRequest("alpha"), FakeContext())
        first.Embed(FakeRequest("beta"), FakeContext())
        self.assertEqual(first_model.calls, 2)

        second_model = FakeModel(4)
        second = EmbeddingService(second_model, "model-b", 4, cache)
        second.Embed(FakeRequest("alpha"), FakeContext())
        self.assertEqual(second_model.calls, 1)

    def test_redis_failure_still_embeds(self):
        model = FakeModel(4)
        cache = RedisCache(BrokenRedis(), 4)
        service = EmbeddingService(model, "model-a", 4, cache)
        response = service.Embed(FakeRequest("alpha"), FakeContext())
        self.assertEqual(model.calls, 1)
        self.assertEqual(len(response.vector), 4)


if __name__ == "__main__":
    unittest.main()
