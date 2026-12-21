import 'dart:convert';

import 'package:preview_sdk/preview_sdk.dart';

void main() {
  const tool = AgentToolInputCrud.providerToolInput(
    ProviderToolInput(type: 'openai:web_search'),
  );
  final decoded = AgentToolInputCrud.fromJson(jsonDecode(jsonEncode(tool)));
  assert(
    (decoded as AgentToolInputCrudProviderToolInput).value.type ==
        'openai:web_search',
  );
}
