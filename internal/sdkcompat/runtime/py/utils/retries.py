import random
from dataclasses import dataclass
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


class Attempts:
    def __init__(self, config):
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
                allowed = ["429", "500", "502", "503", "504"]
            status = str(error_or_response.status_code)
            if status not in allowed and status[0] + "XX" not in allowed:
                return None
            after = error_or_response.headers.get("retry-after", "")
            if after.isdecimal():
                delay = max(delay, int(after) * 1000)
        elif not self.config.retry_connection_errors:
            return None
        backoff = self.config.backoff
        self.delay = min(backoff.max_interval, self.delay * backoff.exponent)
        seconds = max(1, delay + random.uniform(0, backoff.jitter_ms or 0)) / 1000
        return seconds if monotonic() + seconds < self.end else None
