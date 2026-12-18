import com.fasterxml.jackson.databind.JsonNode;
import java.io.IOException;
import java.net.http.HttpHeaders;

public final class ApiException extends IOException {
    private final int status;
    private final HttpHeaders headers;
    private final byte[] body;
    private final JsonNode detail;

    ApiException(int status, HttpHeaders headers, byte[] body, JsonNode detail) {
        super("HTTP " + status);
        this.status = status;
        this.headers = headers;
        this.body = body;
        this.detail = detail;
    }

    public int status() { return status; }
    public HttpHeaders headers() { return headers; }
    /** At most 64 KiB of the response, even for an unrecognized error. */
    public byte[] body() { return body.clone(); }
    public JsonNode detail() { return detail; }
    public <T> T detail(Class<T> type) { return Codec.json.convertValue(detail, type); }
}
