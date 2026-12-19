part of 'client.dart';

final class RequestOptions {
  final Map<String, String> headers;
  final Duration? timeout;
  final int? retries;
  final Future<void>? abortTrigger;

  const RequestOptions({
    this.headers = const {},
    this.timeout,
    this.retries,
    this.abortTrigger,
  });
}

String _string(dynamic v) {
  if (v is Map || v is List) return jsonEncode(v);
  return v.toString();
}

void _query(List<String> query, String key, dynamic v) {
  query.add(
    '${Uri.encodeQueryComponent(key)}=${Uri.encodeQueryComponent(_string(v))}',
  );
}

void _addQuery(List<String> query, String key, dynamic value, _Json p) {
  final explode = p['explode'] == true;
  if (value is List) {
    if (explode) {
      for (final item in value) {
        _query(query, key, item);
      }
    } else {
      final sep = switch (p['style']) {
        'pipeDelimited' => '|',
        'spaceDelimited' => ' ',
        _ => ',',
      };
      _query(query, key, value.map(_string).join(sep));
    }
  } else if (value is Map && (explode || p['style'] == 'deepObject')) {
    for (final e in value.entries) {
      _query(
        query,
        p['style'] == 'deepObject' ? '$key[${e.key}]' : e.key,
        e.value,
      );
    }
  } else {
    _query(query, key, _simple(value, false));
  }
}

String _simple(dynamic v, bool explode) {
  if (v is List) return v.map(_string).join(',');
  if (v is Map)
    return v.entries
        .map((e) => '${e.key}${explode ? "=" : ","}${_string(e.value)}')
        .join(',');
  return _string(v);
}

class _Transport {
  final String base;
  final String? apiKey;
  final Map<String, String> credentials;
  final FutureOr<String?> Function(String)? credential;
  final Map<String, String> headers;
  final http.Client client;
  final bool ownsClient;
  final Duration? timeout;
  final int? retries;

  _Transport(
    String? url,
    this.apiKey,
    this.credentials,
    this.credential,
    this.headers,
    http.Client? httpClient,
    this.timeout,
    this.retries,
  ) : base = ((url ?? _schema['server']) as String).replaceFirst(
        RegExp(r'/+$'),
        '',
      ),
      client = httpClient ?? http.Client(),
      ownsClient = httpClient == null {
    final uri = Uri.tryParse(base);
    if (uri == null ||
        !{'https', 'http'}.contains(uri.scheme) ||
        uri.host.isEmpty ||
        uri.userInfo.isNotEmpty ||
        uri.hasQuery ||
        uri.hasFragment) {
      throw const ValidationException(
        'Set serverUrl to an absolute HTTP(S) URL',
      );
    }
  }

  void close() {
    if (ownsClient) client.close();
  }

  Future<void> _auth(
    _Json op,
    Map<String, String> h,
    List<String> q,
    List<String> cookies,
  ) async {
    final List groups = op['security'] ?? [];
    var optional = groups.isEmpty;
    for (final List group in groups) {
      if (group.isEmpty) {
        optional = true;
        continue;
      }
      final values = <String>[];
      for (final item in group) {
        final String id = item['id'];
        final v =
            credentials[id] ??
            await credential?.call(id) ??
            (group.length == 1 ? apiKey : null);
        if (v == null || v.isEmpty || item['in'] == null) break;
        values.add(v);
      }
      if (values.length != group.length) continue;
      for (var i = 0; i < group.length; i++) {
        final item = group[i];
        final String key = item['name'];
        var v = values[i];
        if (item['scheme'] == 'Basic') v = base64Encode(utf8.encode(v));
        if (item['scheme'] != null) v = '${item["scheme"]} $v';
        switch (item['in']) {
          case 'query':
            _query(q, key, v);
          case 'cookie':
            cookies.add('$key=${Uri.encodeComponent(v)}');
          case 'header':
            h[key] = v;
        }
      }
      return;
    }
    if (!optional)
      throw const ValidationException('Missing required API credentials');
  }

  Future<http.BaseRequest> _request(
    _Json op,
    _Json args,
    RequestOptions opts,
    Future<void> abort,
  ) async {
    final h = <String, String>{'User-Agent': _schema['userAgent'], ...headers};
    if (op['accept'] != null) h['Accept'] = op['accept'];
    final query = <String>[], cookies = <String>[];
    String path = op['path'];
    for (final p in op['params'] ?? []) {
      final String key = p['key'], name = p['name'];
      if (!args.containsKey(key)) {
        if (p['required'] == true) _invalid(key, 'required');
        continue;
      }
      final v = _wire(args[key]);
      _decode(p['type'], v, key, input: true);
      final raw = _simple(v, p['explode'] == true);
      switch (p['in']) {
        case 'path':
          if (raw == '.' || raw == '..') _invalid(key, 'unsafe path component');
          path = path.replaceAll('{$name}', Uri.encodeComponent(raw));
        case 'query':
          _addQuery(query, name, v, p);
        case 'header':
          h[name] = raw;
        case 'cookie':
          cookies.add('$name=${Uri.encodeComponent(raw)}');
      }
    }
    await _auth(op, h, query, cookies);
    if (cookies.isNotEmpty) h['Cookie'] = cookies.join('; ');
    final url = Uri.parse(
      base + path + (query.isEmpty ? '' : '?${query.join("&")}'),
    );
    final _Json? content = op['body'];
    final hasBody = args.containsKey('body');
    if (!hasBody && op['required'] == true) _invalid('body', 'required');
    dynamic body = _wire(args['body']);
    if (content != null && hasBody) {
      if (op['stream'] == true && body is Map) body = {...body, 'stream': true};
      _decode(content['type'], body, 'body', input: true);
    }
    http.BaseRequest request;
    if (content?['encoding'] == 'multipart' && hasBody) {
      final form = http.AbortableMultipartRequest(
        op['method'],
        url,
        abortTrigger: abort,
      );
      for (final e in (body as Map).entries) {
        if (e.value is Uint8List) {
          form.files.add(
            http.MultipartFile.fromBytes(e.key, e.value, filename: 'upload'),
          );
        } else {
          form.fields[e.key] = _string(e.value);
        }
      }
      request = form;
    } else {
      final req = http.AbortableRequest(op['method'], url, abortTrigger: abort);
      if (hasBody && content != null) {
        h['Content-Type'] = content['media'];
        switch (content['encoding']) {
          case 'binary':
            req.bodyBytes = body as Uint8List;
          case 'text':
            req.bodyBytes = utf8.encode(body);
          case 'form':
            final fields = <String>[];
            for (final e in (body as Map).entries) {
              _addQuery(fields, e.key, e.value, {'explode': true});
            }
            req.bodyBytes = utf8.encode(fields.join('&'));
          default:
            req.bodyBytes = utf8.encode(jsonEncode(body));
        }
      }
      request = req;
    }
    request.followRedirects = false;
    request.headers.addAll(h);
    request.headers.addAll(opts.headers);
    return request;
  }

  Stream<_Packet> _execute(String key, _Json args, RequestOptions opts) async* {
    final _Json op = _schema['operations'][key];
    final Duration budget =
        opts.timeout ??
        timeout ??
        Duration(milliseconds: op['timeout'] ?? _schema['timeout']);
    final int maxRetries = opts.retries ?? retries ?? _schema['retries'];
    if (budget.isNegative || maxRetries < 0)
      _invalid(key, 'negative timeout or retries');
    final clock = Stopwatch()..start();
    final abort = Completer<void>();
    void cancel() {
      if (!abort.isCompleted) abort.complete();
    }

    final timer = budget == Duration.zero ? null : Timer(budget, cancel);
    opts.abortTrigger?.then((_) => cancel());
    try {
      for (var attempt = 0; ; attempt++) {
        final req = await Future.any<http.BaseRequest>([
          _request(op, args, opts, abort.future),
          abort.future.then<http.BaseRequest>(
            (_) => throw http.RequestAbortedException(Uri.parse(base)),
          ),
        ]);
        if (abort.isCompleted) throw http.RequestAbortedException(req.url);
        final resp = await client.send(req);
        final code = resp.statusCode;
        final retrySafe =
            const {
              'GET',
              'HEAD',
              'OPTIONS',
              'PUT',
              'DELETE',
            }.contains(req.method) ||
            (req.headers['Idempotency-Key']?.trim().isNotEmpty ?? false);
        if (retrySafe &&
            attempt < maxRetries &&
            const {408, 429, 500, 502, 503, 504}.contains(code)) {
          await resp.stream.drain<void>();
          final delay = _delay(resp.headers['retry-after'], attempt);
          if (budget != Duration.zero && delay >= budget - clock.elapsed) {
            throw TimeoutException(
              'Retry exceeds the remaining timeout',
              budget,
            );
          }
          final wake = Completer<void>();
          final retryTimer = Timer(delay, wake.complete);
          try {
            await Future.any([wake.future, abort.future]);
          } finally {
            retryTimer.cancel();
          }
          if (abort.isCompleted) throw http.RequestAbortedException(req.url);
          continue;
        }
        final ok = code >= 200 && code < 300;
        final _Json? cases = ok ? op['results'] : op['errors'];
        final _Json? c =
            cases?['$code'] ?? cases?['${code ~/ 100}XX'] ?? cases?['default'];
        if (!ok) {
          final bytes = await resp.stream.toBytes();
          dynamic detail;
          try {
            detail = _payload(c, bytes);
            detail = _decode(c?['type'], detail, 'error');
          } on Exception {
            // Unexpected error bodies remain available on ApiException.
          }
          throw ApiException(code, resp.headers, bytes, detail);
        }
        if (c?['encoding'] == 'event-stream' ||
            c?['encoding'] == 'json-lines') {
          yield* _frames(c!, resp.stream);
        } else {
          final bytes = await resp.stream.toBytes();
          final raw = c == null || code == 204 ? null : _payload(c, bytes);
          yield _Packet(
            raw,
            c == null ? null : _decode(c['type'], raw, 'response'),
          );
        }
        return;
      }
    } on http.RequestAbortedException {
      if (budget != Duration.zero && clock.elapsed >= budget)
        throw TimeoutException('Request timed out', budget);
      rethrow;
    } finally {
      timer?.cancel();
      cancel();
    }
  }

  Future<dynamic> call(String key, _Json args, RequestOptions opts) async =>
      (await _execute(key, args, opts).single).value;

  Stream<dynamic> stream(String key, _Json args, RequestOptions opts) =>
      _execute(key, args, opts).map((packet) => packet.value);

  Stream<dynamic> pages(String key, _Json args, RequestOptions opts) async* {
    final _Json page = _schema['operations'][key]['page'];
    final cursor = page['cursor'];
    if (args[page['before']] != null)
      _invalid(key, 'cannot auto-paginate backwards');
    final seen = <String>{if (args[cursor] != null) _string(args[cursor])};
    while (true) {
      final packet = await _execute(key, args, opts).single;
      yield packet.value;
      final data = packet.raw;
      if (data is! Map || page['more'] != null && data[page['more']] != true)
        return;
      dynamic next;
      if (page['next'] != null) {
        next = data[page['next']];
      } else {
        final items = data[page['items']];
        if (items is List && items.isNotEmpty) next = items.last[page['id']];
      }
      if (next == null || next == '') {
        if (page['more'] != null && data[page['more']] == true)
          _invalid(key, 'missing cursor');
        return;
      }
      if (!seen.add(_string(next))) _invalid(key, 'repeated cursor');
      args[cursor] = next;
    }
  }
}

Duration _delay(String? header, int attempt) {
  final seconds = int.tryParse(header ?? '');
  if (seconds != null && seconds >= 0) {
    return Duration(seconds: seconds.clamp(0, 2147483647));
  }
  if (header != null) {
    try {
      final wait = parser
          .parseHttpDate(header)
          .difference(DateTime.now().toUtc());
      return wait.isNegative ? Duration.zero : wait;
    } on FormatException {
      // Invalid Retry-After, fall back to exponential backoff.
    }
  }
  return Duration(milliseconds: 200 << attempt.clamp(0, 5));
}

dynamic _payload(_Json? content, Uint8List bytes) {
  switch (content?['encoding']) {
    case 'binary':
      return bytes;
    case 'text':
      return utf8.decode(bytes);
    default:
      return jsonDecode(utf8.decode(bytes));
  }
}
