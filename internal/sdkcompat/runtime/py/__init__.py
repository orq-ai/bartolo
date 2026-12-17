from typing import TYPE_CHECKING

from . import models
from ._version import __title__, __version__, __openapi_doc_version__, __gen_version__, __user_agent__
from .sdk import ClientNameXX
from .sdkconfiguration import SDKConfiguration
from .utils.retries import BackoffStrategy, RetryConfig

if TYPE_CHECKING:
    from .models import *

VERSION = __version__
OPENAPI_DOC_VERSION = __openapi_doc_version__
SPEAKEASY_GENERATOR_VERSION = __gen_version__
USER_AGENT = __user_agent__


def __getattr__(name: str):
    return getattr(models, name)


def __dir__():
    return sorted(set(globals()).union(models.__all__))
