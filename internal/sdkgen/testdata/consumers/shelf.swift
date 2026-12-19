import Foundation
import ShelfSdk

let client = Client(serverURL: ProcessInfo.processInfo.environment["SDK_URL"])
let book = try await client.books.create(body: CreateBookRequest(title: "Dune"))
let featured: Book = try await client.books.featured()
let found = try await client.books.get(id: book.id)
let books = try await client.books.list(limit: 5)
precondition(featured.id == book.id && found.title == "Dune" && books.first?.id == book.id)
