import 'dart:io';

import 'package:orq_sdk/orq_sdk.dart';

Future<void> main() async {
  final c = Client(serverUrl: Platform.environment['SDK_URL'], apiKey: 'local');
  try {
    final keys = await c.agents
        .listPages(limit: 1)
        .map((p) => p.data.first.key)
        .join(',');
    assert(keys == 'alpha,beta');
    const body = CreateResponseRequest(
      model: 'example',
      input: CreateResponseRequestInput.string('hello'),
    );
    final stream = await c.router.responses.createStream(body: body).single;
    final result = await c.router.responses.create(body: body);
    assert(
      stream.data.type == 'response.output_text.delta' && result.id == 'r1',
    );
  } finally {
    c.close();
  }
}
