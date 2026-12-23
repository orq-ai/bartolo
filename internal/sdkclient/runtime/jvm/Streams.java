import com.fasterxml.jackson.core.type.TypeReference;
import com.fasterxml.jackson.databind.JsonNode;
import java.io.*;
import java.util.ArrayList;
import java.util.function.Predicate;

import static java.nio.charset.StandardCharsets.UTF_8;

final class Streams {
    private Streams() {}

    static <T> void consume(InputStream body, JsonNode format, TypeReference<T> type,
                            Predicate<T> handler) throws IOException {
        var reader = new BufferedReader(new InputStreamReader(body, UTF_8));
        boolean sse = format.path("encoding").asText().equals("event-stream");
        var data = new ArrayList<String>();
        String id = null, event = null;
        Long retry = null;
        for (;;) {
            String line = reader.readLine();
            if (!sse) {
                if (line == null) return;
                if (!line.isBlank() && !emit(line, format, type, handler, null, null, null, false)) return;
            } else if (line == null || line.isEmpty()) {
                if (!data.isEmpty()) {
                    String payload = String.join("\n", data);
                    if (payload.equals(format.path("sentinel").asText(null)) ||
                        !emit(payload, format, type, handler, event, id, retry, true)) return;
                }
                if (line == null) return;
                data.clear();
                event = null;
                retry = null;
            } else {
                int i = line.indexOf(':');
                String key = i == -1 ? line : line.substring(0, i);
                String value = i == -1 ? "" : line.substring(i + 1);
                if (value.startsWith(" ")) value = value.substring(1);
                switch (key) {
                    case "data" -> data.add(value);
                    case "event" -> event = value;
                    case "id" -> { if (!value.contains("\0")) id = value; }
                    case "retry" -> {
                        if (value.matches("[0-9]+")) {
                            try { retry = Long.valueOf(value); } catch (NumberFormatException ignored) {}
                        }
                    }
                }
            }
        }
    }

    private static <T> boolean emit(String payload, JsonNode format, TypeReference<T> type, Predicate<T> handler,
                                    String event, String id, Long retry, boolean sse) {
        JsonNode value;
        String kind = format.path("type").path("kind").asText();
        try {
            value = Codec.json.readTree(payload);
            if (value == null || value.isMissingNode()) throw new IOException();
        } catch (IOException ex) {
            if (!sse || !(kind.equals("string") || kind.equals("any")))
                throw new ValidationException("Invalid JSON in stream");
            value = Codec.tree(payload);
        }
        if (sse) {
            boolean envelope = format.path("envelope").asBoolean();
            var frame = Codec.json.createObjectNode();
            if (event != null) frame.put("event", event);
            if (id != null) frame.put("id", id);
            if (retry != null) frame.put(envelope ? "retry" : "retryMs", retry);
            frame.set("data", value);
            Codec.check(envelope ? frame : value, format.get("type"), false, "event");
            value = frame;
        } else Codec.check(value, format.get("type"), false, "item");
        return handler.test(Codec.read(value, type));
    }
}
