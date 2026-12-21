from functools import lru_cache

from pydantic import TypeAdapter, ValidationError

from .. import models


@lru_cache(maxsize=256)
def adapter(model):
    return TypeAdapter(model)


def validate(model, value):
    return adapter(model).validate_python(value)


def unmarshal_json_response(model, response, raw=None):
    try:
        if raw is not None:
            if isinstance(raw, (str, bytes)):
                return adapter(model).validate_json(raw)
            return validate(model, raw)
        return adapter(model).validate_json(response.content)
    except ValidationError as error:
        raise models.ResponseValidationError(
            "Invalid response", response, error, "" if raw is not None else response.text
        ) from error
