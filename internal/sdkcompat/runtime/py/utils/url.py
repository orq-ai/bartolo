from urllib.parse import quote


def template_url(pattern: str, values: dict) -> str:
    for name, value in values.items():
        pattern = pattern.replace("{" + name + "}", quote(str(value), safe=""))
    return pattern
