import 'dart:io';

import 'package:unions_sdk/unions_sdk.dart';

Future<void> main() async {
  final client = Client(serverUrl: Platform.environment['SDK_URL']);
  try {
    const message = Message(
      pet: Pet.dog(Dog(tag: 'dog', name: 'Spot')),
      values: [
        Scalar.string('seven'),
        Scalar.integer(7),
        Scalar.boolean(false),
      ],
      implicit: ByName.dog(Dog(tag: 'Dog', name: 'Scout')),
      units: Units.hours(Hours(unit: HoursUnit.hour, amount: 2)),
      tool: Tool.providerTool(ProviderTool(kind: 'openai:web_search')),
      detail: Detail.score(Score(points: 42)),
      color: 'red',
    );
    final m = await client.messages.echo(body: message);
    final cat = (m.pet as PetCat).value;
    assert(cat.tag == 'kitten' && m.color == '#ff0000');
    assert((cat.friends!.first as PetDog).value.name == 'Jo');
    assert(((cat.friends!.last as PetUnknown).value as Map)['future'] == true);
    assert((m.implicit as ByNameDog).value.name == 'Scout');
    assert((m.units as UnitsHours).value.amount == 2);
    assert((m.tool as ToolProviderTool).value.kind == 'openai:web_search');
    assert((m.detail as DetailScore).value.points == 42);
    assert((m.values[0] as ScalarString).value == 'seven');
    assert((m.values[1] as ScalarInteger).value == 7);
    assert(!(m.values[2] as ScalarBoolean).value);
    final future = await client.messages.future();
    assert(((future as PetUnknown).value as Map)['future'] == true);
    try {
      const Pet.dog(Dog(tag: 'cat', name: 'Spot')).toJson();
      throw StateError('wrong discriminator accepted');
    } on ValidationException {}
  } finally {
    client.close();
  }
}
