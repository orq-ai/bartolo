using ShelfSdk;

using var client = new Client(Environment.GetEnvironmentVariable("SDK_URL"));
var book = await client.Books.CreateAsync(new CreateBookRequest { Title = "Dune" });
Book featured = await client.Books.FeaturedAsync();
var found = await client.Books.GetAsync(book.Id);
var books = await client.Books.ListAsync(limit: 5);
if (featured.Id != book.Id || found.Title != "Dune" || books.Single().Id != book.Id) throw new Exception("Shelf mismatch");
