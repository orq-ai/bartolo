from . import models, utils
from ._hooks import HookContext
from .additional import AdditionalClient
from .basesdk import BaseSDK
from .sdkconfiguration import SDKConfiguration


class _AttachedClient(AdditionalClient):
    """Reuse the application's HTTP clients and hooks on newly added routes."""

    def __init__(self, config: SDKConfiguration):
        base = BaseSDK(config)

        def key() -> str:
            value = utils.get_security_from_env(config.security, models.Security)
            if callable(value):
                value = value()
            return value.api_key if value and value.api_key else ""

        def context(operation_id):
            return HookContext(config, config.get_server_details()[0], operation_id, security_source=config.security)

        def failed(status):
            return 400 <= status < 600

        super().__init__(
            api_key=key,
            server_url=config.get_server_details()[0],
            user_agent=config.user_agent,
            timeout_ms=config.timeout_ms,
            client=config.client,
            async_client=config.async_client,
        )
        self._runtime.dispatch = lambda op, req: base.do_request(context(op), req, failed, stream=True)
        self._runtime.dispatch_async = lambda op, req: base.do_request_async(context(op), req, failed, stream=True)


def additional(config: SDKConfiguration) -> AdditionalClient:
    if "_additional" not in config.__dict__:
        config.__dict__["_additional"] = _AttachedClient(config)
    return config.__dict__["_additional"]
