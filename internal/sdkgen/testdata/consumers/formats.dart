import 'dart:io';
import 'dart:typed_data';

import 'package:formats_sdk/formats_sdk.dart';

Future<void> main() async {
  final url = Platform.environment['SDK_URL'];
  final c = Client(
    serverUrl: url,
    credentials: {'project': 'project', 'token': 'token', 'session': 'session'},
  );
  final private = Client(serverUrl: url, credentials: {'basic': 'user:pass'});
  try {
    final job = await c.legacy.submit(
      id: 'a/b',
      body: const Input(name: 'demo', silent: false),
      id2: 7,
      id3: 'header',
      stage: 'blue',
      parts: ['a', 'b'],
      filter: {'part': 42},
    ) as Job;
    assert(job.apiKey == 'a' && job.apiKey2 == 'b' && job.jobKind == 'batch');
    final result = await c.search();
    assert(result.data!.isEmpty);
    await private.private();
    final bytes = await c.save(
      body: Uint8List.fromList('file\x00data'.codeUnits),
    );
    final text = await c.saveText(body: 'café');
    assert(bytes == 'ok' && text == 'ok');
    const input = WatchRequest(stream: false, channel: 'logs');
    final first = await c.watchStream(body: input).first;
    final snapshot = await c.watch(body: input);
    final frame = await c.framesStream().single;
    final payload = await c.payloadsStream().single;
    assert(
      first.data.id == 'stream' &&
          snapshot.id == 'snapshot' &&
          input.stream == false,
    );
    assert(frame.data.id == 'job' && payload.data.data.id == 'nested');
  } finally {
    c.close();
    private.close();
  }
}
