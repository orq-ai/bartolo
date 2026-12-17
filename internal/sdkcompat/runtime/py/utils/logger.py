import logging
from typing import Protocol


class Logger(Protocol):
    def debug(self, msg: str, *args, **kwargs) -> None: ...


def get_default_logger() -> Logger:
    return logging.getLogger(__package__.split(".")[0])


def get_body_content(req) -> str:
    try:
        return str(req.content)
    except (AttributeError, RuntimeError):
        return "<streaming body>"
