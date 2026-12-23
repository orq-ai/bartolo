import formats.sdk.*;
import formats.sdk.Models.*;
import java.util.List;
import java.util.Map;

public class Consumer {
    public static void main(String[] args) throws Exception {
        String url = System.getenv("SDK_URL");
        var client = new Client(new ClientOptions().serverUrl(url)
            .credential("project", "project").credential("token", "token").credential("session", "session"));
        var result = client.legacy().submit("a/b", new Input("demo", false, null), 7L, "header", "blue",
            List.of("a", "b"), Map.of("part", 42L));
        var job = Codec.read(result, new com.fasterxml.jackson.core.type.TypeReference<Job>() {});
        assert job.apiKey().equals("a") && job.apiKey2().equals("b") && job.jobKind().equals("batch");
        assert client.search().data().isEmpty();
        new Client(new ClientOptions().serverUrl(url).credential("basic", "user:pass")).private_();
        assert client.save("file\0data".getBytes()).equals("ok");
        assert client.saveText("café").equals("ok");

        var input = new WatchRequest(false, "logs");
        var ids = new java.util.ArrayList<String>();
        client.watchStream(e -> { ids.add(e.data().id()); return false; }, input);
        assert !input.stream() && client.watch(input).id().equals("snapshot");
        client.framesStream(e -> { ids.add(e.data().id()); return true; });
        client.payloadsStream(e -> { ids.add(e.data().data().id()); return true; });
        assert ids.equals(List.of("stream", "job", "nested"));
    }
}
