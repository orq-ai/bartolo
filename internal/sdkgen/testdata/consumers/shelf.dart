import 'dart:io';

import 'package:shelf_sdk/shelf_sdk.dart';

extension ReadingList on Client {
  Future<Book> add(String title) =>
      books.create(body: CreateBookRequest(title: title));
}

Future<void> main() async {
  final client = Client(serverUrl: Platform.environment['SDK_URL']);
  try {
    final added = await client.add('Dune');
    final Book featured = await client.books.featured();
    assert(featured.id == added.id);
    final found = await client.books.get(id: added.id);
    final books = await client.books.list(limit: 5);
    assert(found.title == 'Dune' && books.first.id == added.id);
  } finally {
    client.close();
  }
}
