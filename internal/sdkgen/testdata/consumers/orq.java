import orq.sdk.*;
import orq.sdk.Models.*;
import java.util.ArrayList;
import java.util.List;

public class Consumer {
    public static void main(String[] args) throws Exception {
        var client = new Client(System.getenv("SDK_URL"), "local");
        var keys = new ArrayList<String>();
        client.agents().listPages(page -> keys.add(page.data().get(0).key()), 1.0, null, null, null);
        assert keys.equals(List.of("alpha", "beta"));
        var body = new CreateResponseRequest("example", CreateResponseRequestInput.ofString("hello"));
        var events = new ArrayList<String>();
        client.router().responses().createStream(e -> events.add(e.data().type()), body);
        assert events.equals(List.of("response.output_text.delta"));
        assert client.router().responses().create(body).id().equals("r1");
    }
}
