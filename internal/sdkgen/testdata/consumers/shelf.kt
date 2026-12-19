import shelf.sdk.kotlin.Client
import shelf.sdk.kotlin.models.CreateBookRequest

suspend fun main() {
    val client = Client(System.getenv("SDK_URL"))
    val book = client.books.create(CreateBookRequest("Dune"))
    check(client.books.featured() == book)
    check(client.books.get(book.id).title == "Dune")
    check(client.books.list(limit = 5).single() == book)
}
