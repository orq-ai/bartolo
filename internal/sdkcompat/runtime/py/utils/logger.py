import logging
import os
from typing import Protocol


class Logger(Protocol):
    def debug(self, msg: str, *args, **kwargs) -> None: ...


class NoOpLogger:
    def debug(self, msg: str, *args, **kwargs) -> None:
        pass


def get_default_logger() -> Logger:
    if os.environ.get("ORQ_DEBUG", "").strip().lower() not in {"1", "true", "on", "yes"}:
        return NoOpLogger()
    logger = logging.getLogger(__name__.partition(".")[0])
    logger.setLevel(logging.DEBUG)
    return logger


def get_body_content(req) -> str:
    try:
        return str(req.content)
    except (AttributeError, RuntimeError):
        return "<streaming body>"
