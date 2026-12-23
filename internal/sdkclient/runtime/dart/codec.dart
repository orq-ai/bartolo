part of 'client.dart';

abstract interface class WireValue {
  Object? toJson();
}

final class ValidationException implements Exception {
  final String message;
  const ValidationException(this.message);
  @override
  String toString() => 'ValidationException: $message';
}

final class ApiException implements Exception {
  final int status;
  final Map<String, String> headers;
  final Uint8List body;
  final Object? detail;
  const ApiException(this.status, this.headers, this.body, this.detail);
  @override
  String toString() => 'API returned HTTP $status';
}

typedef _Json = Map<String, dynamic>;

dynamic _wire(dynamic value) {
  if (value is WireValue) return value.toJson();
  if (value is Uint8List) return value;
  if (value is List) return value.map(_wire).toList();
  if (value is Map) return _wireMap(value);
  return value;
}

_Json _wireMap(Map map) => {for (final e in map.entries) e.key: _wire(e.value)};
Never _invalid(String path, String reason) =>
    throw ValidationException('$path: $reason');

_Json? _tagged(_Json spec, dynamic v) {
  if (v is! Map || spec['property'] == null) return null;
  final tag = v[spec['property']];
  if (tag is! String) return null;
  final exact = spec['tags']?[tag];
  if (exact != null) return exact;
  for (final p in spec['tagPatterns'] ?? const []) {
    if (RegExp(p['pattern']).hasMatch(tag)) return p['rule'];
  }
  return null;
}

// Always use wire names for validation. "input" forbids sending a future
// discriminator from a response as if it were a supported request shape.
dynamic _decode(
  _Json? rule,
  dynamic v,
  String path, {
  bool input = false,
  bool trial = false,
}) {
  if (rule == null || rule['kind'] == 'any') return v;
  if (v == null && rule['nullable'] == true) return null;
  final String kind = rule['kind'];
  final _Json? spec = _schema['types'][kind];
  dynamic child(_Json? r, dynamic data, String at) =>
      _decode(r, data, at, input: input, trial: trial);

  if (spec != null) {
    final make = _builders[kind];
    if (spec['variants'] != null) {
      final tag = _tagged(spec, v);
      if (tag != null) {
        final decoded = child(tag, v, path);
        return input ? v : make!(decoded, tag['branch']);
      }
      if (spec['tagged'] == true) {
        final key = spec['property'];
        if (input || trial || v is! Map || v[key] is! String) {
          _invalid(path, 'unknown or missing discriminator $key');
        }
        return make!(v, -1);
      }
      final variants = spec['variants'] as List;
      int? selected;
      dynamic decoded;
      for (final r in variants) {
        dynamic item;
        try {
          item = _decode(r, v, path, input: input, trial: true);
        } on ValidationException {
          continue;
        }
        if (selected != null) _invalid(path, 'ambiguous oneOf');
        selected = r['branch'];
        decoded = item;
        if (spec['oneOf'] != true) break;
      }
      if (selected == null) _invalid(path, 'no matching union variant');
      return input || spec['scalar'] == true ? v : make!(decoded, selected);
    }
    if (spec['enum'] != null) {
      child({'kind': spec['base']}, v, path);
      if ((input || trial) && !(spec['enum'] as List).contains(v)) {
        _invalid(path, 'unknown enumeration value');
      }
      return input ? v : make!(v, 0);
    }
    if (spec['collection'] != null) {
      final decoded = child(spec['collection'], v, path);
      return input ? v : make!(decoded, 0);
    }
    if (v is! Map) _invalid(path, 'expected an object');
    final fields = <String>{};
    final out = <String, dynamic>{};
    for (final f in spec['fields']) {
      final String key = f['wire'];
      fields.add(key);
      if (input && f['readOnly'] == true) {
        if (v.containsKey(key)) _invalid('$path.$key', 'read-only property');
        continue;
      }
      if (!input && f['writeOnly'] == true) continue;
      if (v.containsKey(key)) {
        out[key] = child(f['type'], v[key], '$path.$key');
      } else if (f['required'] == true) {
        _invalid('$path.$key', 'missing required property');
      }
    }
    for (final e in v.entries) {
      if (fields.contains(e.key)) continue;
      if (spec['closed'] == true) _invalid(path, 'unexpected property');
      out[e.key] = child(spec['extra'], e.value, '$path.' + e.key);
    }
    return input ? v : make!(out, 0);
  }

  int? length;
  switch (kind) {
    case 'integer':
    case 'number':
      if (v is! num ||
          !v.isFinite ||
          (kind == 'integer' && v != v.truncate())) {
        _invalid(path, 'expected $kind');
      }
      final num? min = rule['min'],
          max = rule['max'],
          multiple = rule['multipleOf'];
      if (min != null &&
          (v < min || (v == min && rule['exclusiveMin'] == true))) {
        _invalid(path, 'below minimum');
      }
      if (max != null &&
          (v > max || (v == max && rule['exclusiveMax'] == true))) {
        _invalid(path, 'above maximum');
      }
      if (multiple != null && multiple > 0) {
        final q = v / multiple;
        if ((q - q.round()).abs() > 1e-8)
          _invalid(path, 'not a multiple of $multiple');
      }
      return kind == 'integer' ? v.toInt() : v;
    case 'boolean':
      if (v is! bool) _invalid(path, 'expected boolean');
      return v;
    case 'string':
      if (v is! String) _invalid(path, 'expected string');
      if (rule['pattern'] != null && !RegExp(rule['pattern']).hasMatch(v)) {
        _invalid(path, 'pattern mismatch');
      }
      length = v.runes.length;
    case 'array':
      if (v is! List) _invalid(path, 'expected array');
      length = v.length;
      v = [
        for (var i = 0; i < length; i++) child(rule['item'], v[i], '$path[$i]'),
      ];
    case 'map':
      if (v is! Map) _invalid(path, 'expected map');
      return <String, dynamic>{
        for (final e in v.entries)
          e.key: child(rule['item'], e.value, '$path.' + e.key),
      };
    case 'binary':
      if (v is! Uint8List) _invalid(path, 'expected bytes');
      return v;
    default:
      _invalid(path, 'unsupported type $kind');
  }
  if ((rule['minLength'] != null && length < rule['minLength']) ||
      (rule['maxLength'] != null && length > rule['maxLength'])) {
    _invalid(path, 'invalid length');
  }
  return v;
}
