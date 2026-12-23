# frozen_string_literal: true

require "shelf-sdk"
client = ShelfSDK::Client.new(server_url: ENV.fetch("SDK_URL"))
book = client.books.featured
raise "wrong book" unless book.is_a?(ShelfSDK::Models::Book) && book.id == "b1" && book.title == "Dune"
