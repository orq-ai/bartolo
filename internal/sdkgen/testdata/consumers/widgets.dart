import 'dart:async';
import 'dart:io';
import 'dart:typed_data';

import 'package:widgets_sdk/widgets_sdk.dart';

Future<void> main() async {
  final c = Client(
    serverUrl: Platform.environment['SDK_URL'],
    apiKey: 'secret',
  );
  try {
    final w = await c.widgets.get(
      widgetId: 'a b+c/d',
      verbose: 'true',
      options: const RequestOptions(headers: {'X-Call': 'yes'}),
    );
    assert(w.id == 'w+1' && w.source == 'API' && w.kind.value == 'new-value');
    assert((w.shape as ShapeCircle).value.radius == 2);
    try {
      await c.widgets.get(widgetId: 'malformed', verbose: 'true');
      throw StateError('wrong enum type accepted');
    } on ValidationException {}
    try {
      await c.widgets.get(
        widgetId: 'timeout',
        verbose: 'true',
        options: const RequestOptions(
          timeout: Duration(seconds: 1),
          retries: 1,
        ),
      );
      throw StateError('ignored retry deadline');
    } on TimeoutException {}
    final pages = await c.widgets
        .listPages(limit: 2, tags: ['a', 'b'])
        .toList();
    assert(pages.length == 2 && !pages.last.hasMore);
    try {
      await c.widgets.listPages(limit: 3, tags: ['a', 'b']).toList();
      throw StateError('cursor loop accepted');
    } on ValidationException {}
    const retry = WidgetInput(name: 'retry');
    try {
      await c.widgets.create(body: retry);
      throw StateError('unkeyed POST retried');
    } on ApiException catch (e) {
      assert(e.status == 503);
    }
    final created = await c.widgets.create(
      body: retry,
      options: const RequestOptions(headers: {'Idempotency-Key': 'order-1'}),
    );
    assert(created.id == 'w+1');
    try {
      await c.widgets.create(body: const WidgetInput(name: 'bad'));
      throw StateError('missing error');
    } on ApiException catch (e) {
      assert(e.status == 422 && e.headers['x-request-id'] == 'request');
      assert((e.detail as CreateWidgetError422).fields!['name'] == 'invalid');
    }
    final event = await c.widgets.events.stream(widgetId: '42').single;
    assert(
      event.data.type == 'café' &&
          event.id == '42' &&
          event.event == 'update' &&
          event.retryMs == 200,
    );
    final file = UploadFileRequest(
      file: Uint8List.fromList('file\x00data'.codeUnits),
    );
    final lines = await c.files.upload(body: file).map((x) => x.type).join(',');
    final download = await c.files.uploadDownload(body: file);
    assert(
      lines == 'one,two' && String.fromCharCodes(download) == 'binary\x00data',
    );
  } finally {
    c.close();
  }
}
