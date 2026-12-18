import java.util.Map;

public record RequestOptions(Map<String, String> headers, Long timeoutMs, Integer retries) {
    public RequestOptions(Map<String, String> headers) { this(headers, null, null); }
    public RequestOptions {
        headers = headers == null ? Map.of() : Map.copyOf(headers);
    }

    @Override public String toString() { return "RequestOptions"; }
}
