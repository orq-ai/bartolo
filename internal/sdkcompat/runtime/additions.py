from . import models, utils
from .additional import AdditionalClient
from .sdkconfiguration import SDKConfiguration


def additional(config: SDKConfiguration) -> AdditionalClient:
    def key() -> str:
        value = utils.get_security_from_env(config.security, models.Security)
        if callable(value):
            value = value()
        return value.api_key if value else ""

    if "_additional" not in config.__dict__:
        config.__dict__["_additional"] = AdditionalClient(
            api_key=key,
            server_url=config.get_server_details()[0],
            user_agent=config.user_agent,
            timeout_ms=config.timeout_ms,
            client=config.client,
            async_client=config.async_client,
        )
    return config.__dict__["_additional"]
