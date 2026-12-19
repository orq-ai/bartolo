import 'dart:async';
import 'dart:io';

import 'package:health_sdk/health_sdk.dart';

Future<void> main() async {
  final client = Client(serverUrl: Platform.environment['SDK_URL']);
  try {
    await client.health();
    try {
      await client.health(
        options: const RequestOptions(
          timeout: Duration(seconds: 2),
          retries: 1,
          headers: {'X-Retry': 'yes'},
        ),
      );
      throw StateError('ignored Retry-After date');
    } on TimeoutException {}
  } finally {
    client.close();
  }
}
