import asyncio
import random
import time
from dataclasses import dataclass
from datetime import datetime
from email.utils import parsedate_to_datetime
from time import monotonic
from typing import List, Optional

import httpx


@dataclass
class BackoffStrategy:
    initial_interval: int
    max_interval: int
    exponent: float
    max_elapsed_time: int
    jitter_ms: Optional[int] = None


@dataclass
class RetryConfig:
    strategy: str
    backoff: BackoffStrategy
    retry_connection_errors: bool
    status_codes_override: Optional[List[str]] = None


@dataclass
class Retries:
    config: RetryConfig
    status_codes: List[str]


def _retry_after(response):
    value = response.headers.get("retry-after")
    if not value:
        return None
    try:
        return max(0, round(float(value) * 1000))
    except (ValueError, OverflowError):
        try:
            target = parsedate_to_datetime(value)
            return max(0, round((target - datetime.now(target.tzinfo)).total_seconds() * 1000))
        except (TypeError, ValueError, OverflowError):
            return None


class TemporaryError(Exception):
    def __init__(self, response: httpx.Response):
        super().__init__(response)
        self.response = response
        self.retry_after = _retry_after(response)


class PermanentError(Exception):
    def __init__(self, inner: Exception):
        super().__init__(inner)
        self.inner = inner


class Attempts:
    def __init__(self, config, status_codes=None):
        self.status_codes = status_codes
        self.config = config if isinstance(config, RetryConfig) and config.strategy == "backoff" else None
        if self.config:
            self.delay = self.config.backoff.initial_interval
            self.end = monotonic() + self.config.backoff.max_elapsed_time / 1000

    def next_delay(self, error_or_response):
        if not self.config:
            return None
        delay = self.delay
        if isinstance(error_or_response, httpx.Response):
            allowed = self.config.status_codes_override
            if allowed is None:
                allowed = (
                    self.status_codes
                    if self.status_codes is not None
                    else ["429", "500", "502", "503", "504"]
                )
            status = str(error_or_response.status_code)
            if status not in allowed and status[0] + "XX" not in allowed:
                return None
            after = _retry_after(error_or_response)
            if after is not None:
                if after > 60000:
                    return None
                delay = max(delay, after)
        elif not self.config.retry_connection_errors:
            return None
        backoff = self.config.backoff
        self.delay = min(backoff.max_interval, self.delay * backoff.exponent)
        seconds = max(1, delay + random.uniform(0, backoff.jitter_ms or 0)) / 1000
        return seconds if monotonic() + seconds < self.end else None


def retry(func, retries: Retries):
    attempts = Attempts(retries.config, retries.status_codes)
    while True:
        try:
            response = func()
        except httpx.TransportError as error:
            delay = attempts.next_delay(error)
            if delay is None:
                raise
        else:
            delay = attempts.next_delay(response)
            if delay is None:
                return response
            response.close()
        time.sleep(delay)


async def retry_async(func, retries: Retries):
    attempts = Attempts(retries.config, retries.status_codes)
    while True:
        try:
            response = await func()
        except httpx.TransportError as error:
            delay = attempts.next_delay(error)
            if delay is None:
                raise
        else:
            delay = attempts.next_delay(response)
            if delay is None:
                return response
            await response.aclose()
        await asyncio.sleep(delay)

def _backoff(initial, maximum, exponent, duration, jitter):
    strategy = BackoffStrategy(initial, maximum, exponent, duration, jitter)
    return Attempts(RetryConfig("backoff", strategy, True), [f"{i}XX" for i in range(1, 6)])


def retry_with_backoff(
    func, initial_interval=500, max_interval=60000, exponent=1.5, max_elapsed_time=3600000, jitter_ms=None
):
    attempts = _backoff(initial_interval, max_interval, exponent, max_elapsed_time, jitter_ms)
    while True:
        try:
            return func()
        except PermanentError as exc:
            raise exc.inner from exc
        except Exception as exc:
            response = exc.response if isinstance(exc, TemporaryError) else None
            delay = attempts.next_delay(response if response is not None else exc)
            if delay is None:
                if response is None:
                    raise
                return response
            if response is not None:
                response.close()
            time.sleep(delay)


async def retry_with_backoff_async(
    func, initial_interval=500, max_interval=60000, exponent=1.5, max_elapsed_time=3600000, jitter_ms=None
):
    attempts = _backoff(initial_interval, max_interval, exponent, max_elapsed_time, jitter_ms)
    while True:
        try:
            return await func()
        except PermanentError as exc:
            raise exc.inner from exc
        except Exception as exc:
            response = exc.response if isinstance(exc, TemporaryError) else None
            delay = attempts.next_delay(response if response is not None else exc)
            if delay is None:
                if response is None:
                    raise
                return response
            if response is not None:
                await response.aclose()
            await asyncio.sleep(delay)
