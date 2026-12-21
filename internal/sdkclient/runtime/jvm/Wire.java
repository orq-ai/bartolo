import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.ObjectNode;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.net.URI;
import java.net.URLEncoder;
import java.net.http.HttpRequest;
import java.util.*;
import java.util.function.Supplier;

import static java.nio.charset.StandardCharsets.UTF_8;

/** One instance per call. No credentials or mutable request data are shared. */
final class Wire {
    private final Map<String, String> headers = new TreeMap<>(String.CASE_INSENSITIVE_ORDER);
    private final List<String> query = new ArrayList<>(), cookies = new ArrayList<>();
    private String path;

    HttpRequest prepare(String server, JsonNode op, Map<String, Object> args,
                        Map<String, String> defaults, Map<String, String> overrides,
                        Map<String, Supplier<String>> credentials, String apiKey) throws IOException {
        path = op.path("path").asText();
        headers.put("User-Agent", Codec.schema.path("userAgent").asText());
        headers.putAll(defaults);
        if (op.has("accept")) headers.put("Accept", op.get("accept").asText());
        for (var p : op.path("params")) {
            Object arg = args.get(p.path("key").asText());
            if (arg == null && !p.path("required").asBoolean()) continue;
            JsonNode v = Codec.tree(arg);
            Codec.check(v, p.get("type"), true, p.path("name").asText());
            parameter(p, v);
        }
        authorize(op.path("security"), credentials, apiKey);
        if (!cookies.isEmpty()) headers.put("Cookie", String.join("; ", cookies));

        HttpRequest.BodyPublisher body = HttpRequest.BodyPublishers.noBody();
        if (op.has("body") && (args.get("body") != null || op.path("required").asBoolean() || op.has("stream"))) {
            var value = Codec.tree(args.get("body")).deepCopy();
            if (op.path("stream").asBoolean()) {
                if (value.isNull()) value = Codec.json.createObjectNode();
                ((ObjectNode) value).put("stream", true);
            }
            JsonNode content = op.get("body");
            Codec.check(value, content.get("type"), true, "body");
            headers.put("Content-Type", content.path("media").asText());
            byte[] data = switch (content.path("encoding").asText()) {
                case "text" -> scalar(value).getBytes(UTF_8);
                case "binary" -> value.binaryValue();
                case "form" -> form(value, null);
                case "multipart" -> form(value, UUID.randomUUID().toString());
                default -> Codec.json.writeValueAsBytes(value);
            };
            body = HttpRequest.BodyPublishers.ofByteArray(data);
        }
        headers.putAll(overrides);
        try {
            var uri = URI.create(server + path + (query.isEmpty() ? "" : "?" + String.join("&", query)));
            var request = HttpRequest.newBuilder(uri).method(op.path("method").asText(), body);
            headers.forEach(request::setHeader);
            return request.build();
        } catch (IllegalArgumentException ex) {
            // JDK errors may echo a credential in the URL or in header values.
            throw new ValidationException("Invalid request URL, method or header");
        }
    }

    private void authorize(JsonNode choices, Map<String, Supplier<String>> credentials, String apiKey) {
        boolean optional = choices.isEmpty();
        groups: for (JsonNode group : choices) {
            if (group.isEmpty()) { optional = true; continue; }
            var tokens = new ArrayList<String>();
            for (JsonNode c : group) {
                if (!c.has("in")) continue groups;
                var provider = credentials.get(c.path("id").asText());
                String token = provider != null ? provider.get() : group.size() == 1 ? apiKey : null;
                if (token == null || token.isEmpty()) continue groups;
                String scheme = c.path("scheme").asText("");
                if (scheme.equals("Basic")) token = Base64.getEncoder().encodeToString(token.getBytes(UTF_8));
                tokens.add(scheme.isEmpty() ? token : scheme + " " + token);
            }
            for (int i = 0; i < group.size(); i++) {
                JsonNode c = group.get(i);
                put(c.path("in").asText(), c.path("name").asText(), tokens.get(i));
            }
            return;
        }
        if (!optional) throw new ValidationException("Missing required credentials");
    }

    private static String escape(String text) {
        return URLEncoder.encode(text, UTF_8).replace("+", "%20").replace("%7E", "~").replace("*", "%2A");
    }

    private static String scalar(JsonNode v) { return v.isTextual() ? v.textValue() : v.toString(); }

    private void put(String location, String key, String value) {
        switch (location) {
            case "path" -> {
                if (value.equals(".") || value.equals("..")) throw new ValidationException("Invalid path segment");
                path = path.replace("{" + key + "}", escape(value));
            }
            case "header" -> headers.put(key, value);
            case "query" -> query.add(escape(key) + "=" + escape(value));
            case "cookie" -> cookies.add(escape(key) + "=" + escape(value));
            default -> throw new ValidationException("Invalid parameter location");
        }
    }

    private void parameter(JsonNode p, JsonNode v) {
        String name = p.path("name").asText(), where = p.path("in").asText(), style = p.path("style").asText();
        boolean explode = p.path("explode").asBoolean();
        boolean expand = explode && (where.equals("query") || where.equals("cookie"));
        if (v.isArray()) {
            String sep = switch (style) {
                case "spaceDelimited" -> " ";
                case "pipeDelimited" -> "|";
                default -> ",";
            };
            var parts = new StringJoiner(sep);
            for (JsonNode item : v) {
                if (expand) put(where, name, scalar(item));
                else parts.add(scalar(item));
            }
            if (!expand) put(where, name, parts.toString());
        } else if (v.isObject()) {
            var parts = new StringJoiner(",");
            for (var entry : v.properties()) {
                String key = entry.getKey(), value = scalar(entry.getValue());
                if (style.equals("deepObject")) put(where, name + "[" + key + "]", value);
                else if (expand) put(where, key, value);
                else parts.add(key + (explode ? "=" : ",") + value);
            }
            if (!expand && !style.equals("deepObject")) put(where, name, parts.toString());
        } else put(where, name, scalar(v));
    }

    private byte[] form(JsonNode v, String boundary) throws IOException {
        var encoded = new StringJoiner("&");
        var parts = new ByteArrayOutputStream();
        for (var entry : v.properties()) {
            String name = entry.getKey();
            JsonNode values = entry.getValue();
            for (JsonNode item : values.isArray() ? values : List.of(values)) {
                if (boundary == null) {
                    encoded.add(escape(name) + "=" + escape(scalar(item)));
                    continue;
                }
                String key = name.replace("%", "%25").replace("\"", "%22").replace("\r", "%0D").replace("\n", "%0A");
                String prefix = "--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + key + "\"";
                if (item.isBinary()) prefix += "; filename=\"upload\"\r\nContent-Type: application/octet-stream";
                parts.write((prefix + "\r\n\r\n").getBytes(UTF_8));
                parts.write(item.isBinary() ? item.binaryValue() : scalar(item).getBytes(UTF_8));
                parts.write("\r\n".getBytes(UTF_8));
            }
        }
        if (boundary == null) return encoded.toString().getBytes(UTF_8);
        headers.put("Content-Type", "multipart/form-data; boundary=" + boundary);
        parts.write(("--" + boundary + "--\r\n").getBytes(UTF_8));
        return parts.toByteArray();
    }
}
