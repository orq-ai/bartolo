import 'dart:io';

import 'package:forms_sdk/forms_sdk.dart';

Future<void> main() async {
  final client = Client(
    serverUrl: Platform.environment['SDK_URL'],
    apiKey: 'optional',
  );
  try {
    const valid = Input(meta: {}, list: ['abc']);
    for (final n in [1, 3, 8]) {
      try {
        await client.forms.submit(body: valid, attempts: n);
        throw StateError('bad attempts');
      } on ValidationException {}
    }
    try {
      await client.forms.submit(
        body: const Input(meta: {}, list: ['123']),
        attempts: 4,
      );
      throw StateError('bad pattern');
    } on ValidationException {}
    await client.forms.submit(body: valid, attempts: 4);
  } finally {
    client.close();
  }
}
