import com.fasterxml.jackson.core.type.TypeReference;
import com.fasterxml.jackson.databind.JsonNode;
import java.io.*;
import java.net.URI;
import java.net.http.*;
import java.time.*;
import java.time.format.DateTimeFormatter;
import java.util.*;
import java.util.concurrent.*;
import java.util.function.Predicate;
import java.util.function.Supplier;

import static java.nio.charset.StandardCharsets.UTF_8;

final class Transport {
    private static final Set<String> SAFE = Set.of("GET", "HEAD", "OPTIONS", "PUT", "DELETE");
    private static final Set<Integer> RETRY = Set.of(408, 429, 500, 502, 503, 504);
    private static final ScheduledThreadPoolExecutor deadlines = new ScheduledThreadPoolExecutor(1, r -> {
        Thread thread = new Thread(r, "sdk-http-deadlines");
        thread.setDaemon(true);
        return thread;
    });
    static { deadlines.setRemoveOnCancelPolicy(true); }

    private final String server, apiKey;
    private final Map<String, String> headers;
    private final Map<String, Supplier<String>> credentials;
    private final Integer retries;
    private final Long timeoutMs;
    private final HttpClient http;

    Transport(ClientOptions opts) {
        String url = opts.serverUrl == null ? Codec.schema.path("server").asText() : opts.serverUrl;
        try {
            var uri = URI.create(url);
            if (uri.getHost() == null || uri.getRawUserInfo() != null || uri.getRawQuery() != null ||
                uri.getRawFragment() != null || !Set.of("http", "https").contains(uri.getScheme()))
                throw new IllegalArgumentException();
        } catch (IllegalArgumentException ex) {
            throw new IllegalArgumentException("Set serverUrl to an HTTP(S) base URL");
        }
        server = url.replaceFirst("/+$", "");
        headers = Map.copyOf(opts.headers);
        credentials = Map.copyOf(opts.credentials);
        apiKey = opts.apiKey;
        retries = opts.retries;
        timeoutMs = opts.timeoutMs;
        http = opts.httpClient == null ? HttpClient.newHttpClient() : opts.httpClient;
        if (http.followRedirects() != HttpClient.Redirect.NEVER)
            throw new IllegalArgumentException("Disable redirects on the supplied HttpClient");
    }

    static Map<String, Object> args(Object... pairs) {
        var args = new LinkedHashMap<String, Object>();
        for (int i = 0; i < pairs.length; i += 2) args.put((String) pairs[i], pairs[i + 1]);
        return args;
    }

    <T> T call(String key, Map<String, Object> args, RequestOptions opts, TypeReference<T> type)
            throws IOException, InterruptedException {
        var op = Codec.schema.path("operations").get(key);
        return Codec.read(execute(op, args, opts, null, null), type);
    }

    <T> void consume(String key, Map<String, Object> args, RequestOptions opts, TypeReference<T> type,
                     Predicate<T> handler, boolean pages) throws IOException, InterruptedException {
        var op = Codec.schema.path("operations").get(key);
        if (!pages) {
            execute(op, args, opts, type, handler);
            return;
        }
        var page = op.get("page");
        String cursor = page.path("cursor").asText();
        if (page.has("before") && args.get(page.get("before").asText()) != null)
            throw new ValidationException("Forward pagination cannot use ending_before");
        var seen = new HashSet<String>();
        if (args.get(cursor) != null) seen.add(args.get(cursor).toString());
        while (true) {
            var value = execute(op, args, opts, null, null);
            if (!handler.test(Codec.read(value, type))) return;
            var more = page.has("more") ? value.get(page.get("more").asText()) : null;
            if (more != null && !more.asBoolean()) return;
            String next = "";
            if (page.has("next")) next = value.path(page.get("next").asText()).asText("");
            else if (more != null) {
                JsonNode items = value.path(page.path("items").asText());
                next = items.path(items.size() - 1).path(page.path("id").asText()).asText("");
            }
            if (more == null && next.isEmpty()) return;
            if (next.isEmpty() || !seen.add(next)) throw new ValidationException("Missing or repeated cursor");
            args.put(cursor, next);
        }
    }

    private <T> JsonNode execute(JsonNode op, Map<String, Object> args, RequestOptions options,
                                 TypeReference<T> type, Predicate<T> handler) throws IOException, InterruptedException {
        var opts = options == null ? new RequestOptions(Map.of()) : options;
        int attempts = opts.retries() != null ? opts.retries() : retries != null ? retries : Codec.schema.path("retries").asInt();
        long timeout = opts.timeoutMs() != null ? opts.timeoutMs() : timeoutMs != null ? timeoutMs :
            op.path("timeout").asLong(Codec.schema.path("timeout").asLong());
        if (attempts < 0 || timeout < 0) throw new IllegalArgumentException("Negative timeout or retries");
        long start = System.nanoTime();
        var request = new Wire().prepare(server, op, args, headers, opts.headers(), credentials, apiKey);
        if (!SAFE.contains(request.method()) && request.headers().firstValue("Idempotency-Key").orElse("").isBlank())
            attempts = 0;

        for (int i = 0; ; i++) {
            long delay = 100L << Math.min(i, 6);
            long left = remaining(timeout, start);
            var current = timeout == 0 ? request : HttpRequest.newBuilder(request, (k, v) -> true)
                .timeout(Duration.ofMillis(left)).build();
            HttpResponse<InputStream> response = null;
            try {
                response = http.send(current, HttpResponse.BodyHandlers.ofInputStream());
            } catch (IOException failure) {
                if (i >= attempts || failure instanceof HttpTimeoutException) throw failure;
            }
            if (response != null) {
                try (var body = response.body()) {
                    if (i >= attempts || !RETRY.contains(response.statusCode())) {
                        // HttpRequest.timeout ends at headers for ofInputStream. The
                        // same deadline must cover reading the body and stream events.
                        ScheduledFuture<?> timer = timeout == 0 ? null : deadlines.schedule(() -> {
                            try { body.close(); } catch (IOException ignored) {}
                        }, remaining(timeout, start), TimeUnit.MILLISECONDS);
                        try {
                            var result = decode(op, response, type, handler);
                            remaining(timeout, start);
                            return result;
                        } finally {
                            if (timer != null) timer.cancel(false);
                        }
                    }
                    delay = retryAfter(response.headers().firstValue("Retry-After").orElse(""), delay);
                }
            }
            if (delay >= remaining(timeout, start)) throw new HttpTimeoutException("Retry exceeds request timeout");
            Thread.sleep(delay);
        }
    }

    private static long remaining(long timeout, long start) throws HttpTimeoutException {
        if (timeout == 0) return Long.MAX_VALUE;
        long ms = timeout - TimeUnit.NANOSECONDS.toMillis(System.nanoTime() - start);
        if (ms <= 0) throw new HttpTimeoutException("Request timed out");
        return ms;
    }

    private static long retryAfter(String header, long fallback) {
        try {
            if (header.matches("[0-9]+")) return TimeUnit.SECONDS.toMillis(Long.parseLong(header));
            return Math.max(0, Duration.between(Instant.now(),
                ZonedDateTime.parse(header, DateTimeFormatter.RFC_1123_DATE_TIME)).toMillis());
        } catch (DateTimeException | NumberFormatException | ArithmeticException e) {
            return fallback;
        }
    }

    private static JsonNode content(JsonNode choices, int status) {
        String code = Integer.toString(status), group = status / 100 + "XX";
        if (choices.has(code)) return choices.get(code);
        return choices.has(group) ? choices.get(group) : choices.get("default");
    }

    private static <T> JsonNode decode(JsonNode op, HttpResponse<InputStream> response,
                                       TypeReference<T> type, Predicate<T> handler) throws IOException {
        int status = response.statusCode();
        var body = response.body();
        if (status < 200 || status >= 300) {
            byte[] raw = body.readNBytes(65536);
            var error = content(op.path("errors"), status);
            JsonNode detail = null;
            if (error != null) {
                try { detail = parse(raw, error); } catch (ValidationException ignored) {}
            }
            throw new ApiException(status, response.headers(), raw, detail);
        }
        var format = content(op.path("results"), status);
        if (format == null && !op.path("results").isEmpty())
            throw new ValidationException("Unexpected HTTP status " + status);
        if (format == null || format.isNull()) return null;
        if (handler != null) {
            Streams.consume(body, format, type, handler);
            return null;
        }
        return parse(body.readAllBytes(), format);
    }

    private static JsonNode parse(byte[] raw, JsonNode format) {
        JsonNode value;
        try {
            value = switch (format.path("encoding").asText()) {
                case "binary" -> Codec.tree(raw);
                case "text" -> Codec.tree(new String(raw, UTF_8));
                default -> Codec.json.readTree(raw);
            };
        } catch (IOException ex) {
            throw new ValidationException("Invalid JSON response");
        }
        if (value == null || value.isMissingNode()) throw new ValidationException("Missing response");
        Codec.check(value, format.get("type"), false, "response");
        return value;
    }
}
