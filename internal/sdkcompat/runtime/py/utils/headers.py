from .forms import scalar
from .metadata import HeaderMetadata, parameters
from .serializers import to_wire


def get_response_headers(headers):
    return {key: [value] for key, value in headers.items()}


def get_headers(headers_params, gbls=None):
    result = {}
    for key, value, meta in parameters(headers_params, gbls, HeaderMetadata):
        item = to_wire(value)
        if isinstance(item, list):
            result[key] = ",".join(map(scalar, item))
        elif isinstance(item, dict):
            sep = "=" if meta.explode else ","
            result[key] = ",".join(k + sep + scalar(v) for k, v in item.items())
        else:
            result[key] = scalar(item)
    return result
