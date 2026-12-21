from typing import TYPE_CHECKING

from . import models
from ._version import __title__, __version__, __openapi_doc_version__, __gen_version__, __user_agent__
from ._hooks import SDKHooks
from ._version import SERVERS
from .basesdk import BaseSDK
from .httpclient import AsyncHttpClient, ClientOwner, HttpClient, close_clients
from .sdk import ClientNameXX
from .types import OptionalNullable, UNSET
from .utils import Logger, get_default_logger, remove_suffix
from .sdkconfiguration import SDKConfiguration
from .utils.retries import BackoffStrategy, RetryConfig

if TYPE_CHECKING:
    from .models import *

    # Type checkers need explicit re-exports for a package carrying py.typed.
    __all__ = [
        "ClientNameXX", "models", "SDKConfiguration", "BaseSDK", "SDKHooks", "SERVERS",
        "AsyncHttpClient", "ClientOwner", "HttpClient", "close_clients",
        "OptionalNullable", "UNSET", "Logger", "get_default_logger", "remove_suffix",
        "BackoffStrategy", "RetryConfig", "VERSION", "OPENAPI_DOC_VERSION", "USER_AGENT",
        "SPEAKEASY_GENERATOR_VERSION",
    ]
    __all__ += models.__all__
else:
    # Preserve the existing runtime wildcard import, including its order.
    __all__ = models.__all__

VERSION = __version__
OPENAPI_DOC_VERSION = __openapi_doc_version__
SPEAKEASY_GENERATOR_VERSION = __gen_version__
USER_AGENT = __user_agent__


def __getattr__(name: str):
    return getattr(models, name)


def __dir__():
    return sorted(set(globals()).union(models.__all__))
