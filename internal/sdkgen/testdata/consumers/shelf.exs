defmodule ReadingList do
  alias ShelfSdk.{Books, Models.CreateBookRequest}

  def add(client, title), do: Books.create(client, body: %CreateBookRequest{title: title})
end

alias ShelfSdk.{Books, Client, Models.Book}
client = Client.new(server_url: System.fetch_env!("SDK_URL"))
{:ok, %Book{id: id}} = ReadingList.add(client, "Dune")
{:ok, %Book{id: ^id, title: "Dune"}} = Books.featured(client)
{:ok, %Book{title: "Dune"}} = Books.get(client, id: id)
{:ok, [%Book{id: ^id}]} = Books.list(client, limit: 5)
