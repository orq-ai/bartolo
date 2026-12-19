import shelf.sdk.Client;
import shelf.sdk.Models.CreateBookRequest;

public class Consumer {
    public static void main(String[] args) throws Exception {
        var client = new Client(System.getenv("SDK_URL"), null);
        var book = client.books().create(new CreateBookRequest("Dune"));
        assert client.books().featured().equals(book);
        assert client.books().get(book.id()).title().equals("Dune");
        assert client.books().list(5L).get(0).equals(book);
    }
}
