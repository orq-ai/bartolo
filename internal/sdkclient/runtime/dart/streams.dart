part of 'client.dart';

final class ServerEvent<T> {
  final T data;
  final String? id;
  final String? event;
  final int? retryMs;
  const ServerEvent(this.data, this.id, this.event, this.retryMs);
}

class _Packet {
  final dynamic raw;
  final dynamic value;
  const _Packet(this.raw, this.value);
}

Stream<_Packet> _frames(_Json content, Stream<List<int>> body) async* {
  final sse = content['encoding'] == 'event-stream';
  final data = <String>[];
  String? event, id;
  int? retry;
  _Packet? parse() {
    final text = data.join('\n');
    if (text == (content['sentinel'] ?? '[DONE]')) return null;
    final value = content['type']?['kind'] == 'string' && sse
        ? text
        : jsonDecode(text);
    final envelope = sse && content['envelope'] == true;
    final raw = envelope
        ? {
            'data': value,
            if (event != null) 'event': event,
            if (id != null) 'id': id,
            if (retry != null) 'retry': retry,
          }
        : value;
    final decoded = _decode(content['type'], raw, 'event');
    return _Packet(
      raw,
      sse && !envelope ? ServerEvent(decoded, id, event, retry) : decoded,
    );
  }

  await for (final line
      in body.transform(utf8.decoder).transform(const LineSplitter())) {
    if (!sse) {
      if (line.trim().isEmpty) continue;
      data.add(line);
    } else if (line.isNotEmpty) {
      final at = line.indexOf(':');
      final key = at < 0 ? line : line.substring(0, at);
      final raw = at < 0 ? '' : line.substring(at + 1);
      final value = raw.startsWith(' ') ? raw.substring(1) : raw;
      switch (key) {
        case 'data':
          data.add(value);
        case 'event':
          event = value;
        case 'id':
          if (!value.contains('\x00')) id = value;
        case 'retry':
          retry = int.tryParse(value);
      }
      continue;
    }
    if (data.isNotEmpty) {
      final frame = parse();
      if (frame == null) return;
      yield frame;
      data.clear();
    }
    event = null;
    retry = null;
  }
  if (data.isNotEmpty) {
    final frame = parse();
    if (frame != null) yield frame;
  }
}
