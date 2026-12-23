"""Redis cache for embedding vectors."""

from __future__ import annotations

import hashlib
import logging
import struct
from typing import Protocol

log = logging.getLogger("embeddingservice")


def cache_key(model: str, dims: int, text: str) -> str:
    digest = hashlib.sha256(text.encode("utf-8")).hexdigest()
    return f"embed:v1:{model}:{dims}:{digest}"


def pack_vector(values: list[float]) -> bytes:
    return struct.pack(f"<{len(values)}f", *values)


def unpack_vector(raw: bytes, dims: int) -> list[float]:
    expected = dims * 4
    if len(raw) != expected:
        raise ValueError(f"cached vector has {len(raw)} bytes, want {expected}")
    return list(struct.unpack(f"<{dims}f", raw))


class VectorCache(Protocol):
    def get(self, key: str) -> list[float] | None: ...

    def set(self, key: str, values: list[float]) -> None: ...


class MemoryCache:
    def __init__(self) -> None:
        self._data: dict[str, bytes] = {}

    def get(self, key: str) -> list[float] | None:
        raw = self._data.get(key)
        if raw is None:
            return None
        dims = len(raw) // 4
        return unpack_vector(raw, dims)

    def set(self, key: str, values: list[float]) -> None:
        self._data[key] = pack_vector(values)


class RedisCache:
    def __init__(self, client, dims: int) -> None:
        self._client = client
        self._dims = dims

    def get(self, key: str) -> list[float] | None:
        try:
            raw = self._client.get(key)
        except Exception as err:
            log.info("cache get failed: %s", err)
            return None
        if raw is None:
            return None
        try:
            return unpack_vector(raw, self._dims)
        except ValueError as err:
            log.info("cache decode failed: %s", err)
            return None

    def set(self, key: str, values: list[float]) -> None:
        try:
            self._client.set(key, pack_vector(values))
        except Exception as err:
            log.info("cache set failed: %s", err)


def open_cache(redis_url: str, dims: int) -> VectorCache | None:
    if redis_url == "":
        return None
    import redis

    client = redis.Redis.from_url(redis_url, socket_connect_timeout=2, socket_timeout=2)
    return RedisCache(client, dims)
