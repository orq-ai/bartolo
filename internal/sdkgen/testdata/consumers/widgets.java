import widgets.sdk.*;
import widgets.sdk.Models.*;
import java.util.*;

public class Consumer {
    public static void main(String[] args) throws Exception {
        var client = new Client(System.getenv("SDK_URL"), "secret");
        var options = new RequestOptions(Map.of("X-Call", "yes"));
        var item = client.widgets().get("a b+c/d", "true", options);
        assert item.id().equals("w+1") && item.source().equals("API");
        assert item.kind().value().equals("new-value") && item.shape().asCircle().radius() == 2;
        try {
            client.widgets().get("malformed", "true");
            throw new AssertionError("Wrong enum type accepted");
        } catch (ValidationException expected) {}
        try {
            client.widgets().get("timeout", "true", new RequestOptions(Map.of(), 1000L, 1));
            throw new AssertionError("Ignored retry deadline");
        } catch (java.net.http.HttpTimeoutException expected) {}

        var pages = new ArrayList<ListWidgetsResponse>();
        client.widgets().listPages(pages::add, 2, null, null, null, List.of("a", "b"));
        assert pages.size() == 2 && !pages.get(1).hasMore();
        try {
            client.widgets().listPages(p -> true, 3, null, null, null, List.of("a", "b"));
            throw new AssertionError("Repeated cursor accepted");
        } catch (ValidationException expected) {}

        try {
            client.widgets().create(new WidgetInput("retry"));
            throw new AssertionError("Replayed an unkeyed write");
        } catch (ApiException e) { assert e.status() == 503; }
        var keyed = new RequestOptions(Map.of("Idempotency-Key", "order-1"));
        assert client.widgets().create(new WidgetInput("retry"), keyed).id().equals("w+1");
        try {
            client.widgets().create(new WidgetInput("bad"));
            throw new AssertionError("Missing API error");
        } catch (ApiException e) {
            assert e.status() == 422 && e.headers().firstValue("X-Request-ID").orElseThrow().equals("request");
            assert e.detail(CreateWidgetError422.class).fields().get("name").equals("invalid");
        }

        var events = new ArrayList<ServerEvent<Event>>();
        client.widgets().events().stream(events::add, "42");
        assert events.size() == 1;
        var event = events.get(0);
        assert event.id().equals("42") && event.event().equals("update") && event.retryMs() == 200;
        assert event.data().type().equals("café");
        var upload = new UploadFileRequest("file\0data".getBytes());
        var lines = new ArrayList<Event>();
        client.files().upload(lines::add, upload);
        assert lines.size() == 2 && lines.get(1).type().equals("two");
        assert Arrays.equals(client.files().uploadDownload(upload), "binary\0data".getBytes());
    }
}
