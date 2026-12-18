import os
from pydantic import ValidationError

from unions_sdk import Client, models

with Client(server_url=os.environ["SDK_URL"]) as client:
    message = models.Message(
        pet=models.Dog(tag="dog", name="Spot"),
        values=["seven", 7, False],
        units=models.Hours(unit="hour", amount=2),
        implicit=models.Dog(tag="Dog", name="Scout"),
        detail=models.Score(points=42),
        tool=models.ProviderTool(kind="openai:web_search"),
        color="red",
    )
    result = client.messages.echo(body=message)
    assert isinstance(result.pet, models.Cat) and result.pet.tag == "kitten"
    assert result.color == "#ff0000"
    assert isinstance(result.pet.friends[0], models.Dog) and result.pet.friends[0].name == "Jo"
    assert isinstance(result.pet.friends[1], models.UnknownVariant) and result.pet.friends[1].root["future"]
    assert isinstance(result.implicit, models.Dog) and result.implicit.name == "Scout"
    assert isinstance(result.units, models.Hours) and result.units.amount == 2
    assert isinstance(result.detail, models.Score) and result.detail.points == 42
    assert isinstance(result.tool, models.ProviderTool) and result.tool.kind == "openai:web_search"
    assert result.values == ["seven", 7, False] and result.values[-1] is False
    future = client.messages.future()
    assert isinstance(future, models.UnknownVariant) and future.root["future"] is True
    for bad in [models.Dog(tag="cat", name="Spot"), {"tag": "ferret", "name": "New"}]:
        try:
            models.Message.model_validate({**message.model_dump(exclude_unset=True), "pet": bad})
            raise AssertionError("incorrect discriminator accepted")
        except ValidationError:
            pass
