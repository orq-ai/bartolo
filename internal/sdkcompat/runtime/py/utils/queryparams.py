from .forms import scalar


def query_params(keys, values):
    pairs = []
    for key in keys:
        value = values.get(key)
        if value is None:
            continue
        if isinstance(value, dict):
            pairs.extend((k, scalar(v)) for k, v in value.items())
        else:
            for item in value if isinstance(value, list) else [value]:
                pairs.append((key, scalar(item)))
    return pairs
