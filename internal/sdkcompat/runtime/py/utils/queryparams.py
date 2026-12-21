from .forms import scalar
from .metadata import QueryParamMetadata, parameters
from .serializers import to_wire


def get_query_params(query_params, gbls=None, allow_empty_value=None):
    result = {}
    for key, value, meta in parameters(query_params, gbls, QueryParamMetadata, allow_empty_value):
        item = to_wire(value)
        if meta.serialization == "json":
            result[key] = [scalar(item)]
        elif isinstance(item, list):
            items = list(map(scalar, item))
            sep = {"pipeDelimited": "|", "spaceDelimited": " "}.get(meta.style, ",")
            result[key] = items if meta.explode else [sep.join(items)]
        elif isinstance(item, dict):
            if meta.style == "deepObject":
                result.update({f"{key}[{k}]": [scalar(v)] for k, v in item.items()})
            elif meta.explode:
                result.update({k: [scalar(v)] for k, v in item.items()})
            else:
                result[key] = [",".join(k + "," + scalar(v) for k, v in item.items())]
        else:
            result[key] = [scalar(item)]
    return result
