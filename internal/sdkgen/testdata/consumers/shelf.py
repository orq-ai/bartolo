import os
from shelf_sdk import Client, models

with Client(server_url=os.environ["SDK_URL"]) as client:
    book = client.books.featured()
    assert isinstance(book, models.Book) and book.id == "b1" and book.title == "Dune"
