import base64
from os import PathLike
from pathlib import Path
from typing import IO, Union

from pydantic import BeforeValidator
from typing_extensions import Annotated

Base64FileInput = Union[bytes, bytearray, memoryview, IO[bytes], PathLike[str]]


def encode_base64_file_input(value):
    if isinstance(value, str):
        return value
    if isinstance(value, PathLike):
        value = Path(value).read_bytes()
    elif hasattr(value, "read"):
        stream = value
        position = stream.tell() if stream.seekable() else None
        try:
            value = stream.read()
        finally:
            if position is not None:
                stream.seek(position)
        if isinstance(value, str):
            value = value.encode()
    if isinstance(value, (bytes, bytearray, memoryview)):
        return base64.b64encode(value).decode("ascii")
    return value


Base64EncodedString = Annotated[str, BeforeValidator(encode_base64_file_input)]
