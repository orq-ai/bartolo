from typing import Optional, TypeVar, Union

import pydantic
from typing_extensions import TypeAliasType


class BaseModel(pydantic.BaseModel):
    model_config = pydantic.ConfigDict(
        populate_by_name=True,
        arbitrary_types_allowed=True,
        protected_namespaces=(),
        regex_engine="python-re",
    )


class Unset(BaseModel):
    def __bool__(self):
        return False

    @pydantic.model_serializer
    def _serialize(self):
        return UNSET_SENTINEL


UNSET = Unset()
UNSET_SENTINEL = "~?~unset~?~sentinel~?~"
T = TypeVar("T")
Nullable = TypeAliasType("Nullable", Union[T, None], type_params=(T,))
OptionalNullable = TypeAliasType("OptionalNullable", Union[Optional[Nullable[T]], Unset], type_params=(T,))
