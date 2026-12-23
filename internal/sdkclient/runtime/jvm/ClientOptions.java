import java.net.http.HttpClient;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.function.Supplier;

/** Settings are copied when a client is created. Credential suppliers run per request. */
public final class ClientOptions {
    String serverUrl, apiKey;
    Long timeoutMs;
    Integer retries;
    HttpClient httpClient;
    final Map<String, String> headers = new LinkedHashMap<>();
    final Map<String, Supplier<String>> credentials = new LinkedHashMap<>();

    public ClientOptions serverUrl(String value) { serverUrl = value; return this; }
    public ClientOptions apiKey(String value) { apiKey = value; return this; }
    public ClientOptions timeoutMs(long value) { timeoutMs = value; return this; }
    public ClientOptions retries(int value) { retries = value; return this; }
    public ClientOptions httpClient(HttpClient client) { httpClient = client; return this; }
    public ClientOptions header(String name, String value) { headers.put(name, value); return this; }
    public ClientOptions credential(String name, String value) { return credential(name, () -> value); }
    public ClientOptions credential(String name, Supplier<String> value) { credentials.put(name, value); return this; }
}
