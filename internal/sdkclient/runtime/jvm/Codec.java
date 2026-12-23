import com.fasterxml.jackson.core.type.TypeReference;
import com.fasterxml.jackson.databind.*;
import com.fasterxml.jackson.databind.node.ObjectNode;
import java.io.IOException;
import java.math.BigDecimal;
import java.util.*;
import java.util.regex.Pattern;

/** Format checks run against JSON before Jackson can coerce a scalar value. */
public final class Codec {
    static final ObjectMapper json = new ObjectMapper()
        .disable(DeserializationFeature.FAIL_ON_UNKNOWN_PROPERTIES)
        .disable(SerializationFeature.FAIL_ON_EMPTY_BEANS)
        .enable(DeserializationFeature.FAIL_ON_TRAILING_TOKENS);
    static final JsonNode schema = load();

    private Codec() {}

    private static JsonNode load() {
        try (var in = Codec.class.getResourceAsStream("schema.json")) {
            if (in == null) throw new IllegalStateException("Missing SDK schema resource");
            return json.readTree(in);
        } catch (IOException e) {
            throw new IllegalStateException("Invalid SDK schema", e);
        }
    }

    public static <T> T constant(String name, int index, Class<T> type) {
        return json.convertValue(schema.path("types").path(name).path("enum").get(index), type);
    }

    public static JsonNode tree(Object value) { return json.valueToTree(value); }

    public static JsonNode wrap(String name, int index, Object value) {
        JsonNode node = tree(value);
        var def = schema.path("types").path(name);
        check(node, def.path("variants").get(index), true, name);
        require(!def.has("property") || union(node, def, true, name) == index, name, "wrong discriminator");
        return node;
    }

    public static int selected(String name, JsonNode value) {
        return union(value.deepCopy(), schema.path("types").path(name), false, name);
    }

    public static <T> T variant(String name, int index, JsonNode value, TypeReference<T> type) {
        require(selected(name, value) == index, name, "wrong union variant");
        return read(value, type);
    }

    public static <T> T read(JsonNode value, TypeReference<T> type) {
        try {
            return json.convertValue(value, type);
        } catch (IllegalArgumentException e) {
            throw new ValidationException("Cannot decode response into " + type.getType().getTypeName());
        }
    }

    static void check(JsonNode v, JsonNode rule, boolean write, String path) {
        if (rule == null || rule.isMissingNode()) return;
        String kind = rule.path("kind").asText();
        if (kind.equals("any")) return;
        if (v == null || v.isNull()) {
            require(rule.path("nullable").asBoolean(), path, "unexpected null");
            return;
        }
        JsonNode def = schema.path("types").get(kind);
        if (def != null) {
            if (def.has("fields")) object(v, def, write, path);
            else if (def.has("variants")) union(v, def, write, path);
            else if (def.has("collection")) check(v, def.get("collection"), write, path);
            else {
                for (JsonNode member : def.path("enum")) {
                    if (member.equals(v) || (member.isNumber() && v.isNumber() && member.decimalValue().compareTo(v.decimalValue()) == 0)) return;
                }
                require(!write, path, "unknown " + kind + " value");
                check(v, json.createObjectNode().set("kind", def.path("base")), false, path);
            }
            return;
        }

        switch (kind) {
            case "string" -> {
                require(v.isTextual(), path, "expected a string");
                String text = v.textValue();
                length(text.codePointCount(0, text.length()), rule, path);
                if (rule.has("pattern")) {
                    require(Pattern.compile(rule.get("pattern").asText()).matcher(text).find(), path, "pattern mismatch");
                }
            }
            case "array" -> {
                require(v.isArray(), path, "expected an array");
                length(v.size(), rule, path);
                for (int i = 0; i < v.size(); i++) check(v.get(i), rule.get("item"), write, path + "[" + i + "]");
            }
            case "map" -> {
                require(v.isObject(), path, "expected a map");
                for (var entry : v.properties()) check(entry.getValue(), rule.get("item"), write, path + "." + entry.getKey());
            }
            case "boolean" -> require(v.isBoolean(), path, "expected a boolean");
            case "binary" -> require(v.isBinary() || v.isTextual(), path, "expected bytes");
            case "integer", "number" -> {
                require(kind.equals("integer") ? v.isIntegralNumber() : v.isNumber() && Double.isFinite(v.doubleValue()), path, "expected " + kind);
                BigDecimal value = v.decimalValue();
                if (rule.has("min")) {
                    int cmp = value.compareTo(rule.get("min").decimalValue());
                    require(cmp > 0 || (cmp == 0 && !rule.path("exclusiveMin").asBoolean()), path, "below minimum");
                }
                if (rule.has("max")) {
                    int cmp = value.compareTo(rule.get("max").decimalValue());
                    require(cmp < 0 || (cmp == 0 && !rule.path("exclusiveMax").asBoolean()), path, "above maximum");
                }
                if (rule.has("multipleOf")) {
                    BigDecimal step = rule.get("multipleOf").decimalValue();
                    require(step.signum() > 0 && value.remainder(step).signum() == 0, path, "invalid multiple");
                }
            }
            default -> throw new ValidationException(path + ": unknown schema type " + kind);
        }
    }

    private static void object(JsonNode v, JsonNode def, boolean write, String path) {
        require(v.isObject(), path, "expected an object");
        Set<String> known = new HashSet<>();
        for (JsonNode field : def.path("fields")) {
            String key = field.path("wire").asText();
            known.add(key);
            if (field.path(write ? "readOnly" : "writeOnly").asBoolean()) {
                ((ObjectNode) v).remove(key);
                continue;
            }
            if (v.has(key)) check(v.get(key), field.get("type"), write, path + "." + key);
            else require(!field.path("required").asBoolean(), path + "." + key, "required");
        }
        for (var entry : v.properties()) {
            if (known.contains(entry.getKey())) continue;
            require(!def.path("closed").asBoolean(), path + "." + entry.getKey(), "unexpected field");
            check(entry.getValue(), def.get("extra"), write, path + "." + entry.getKey());
        }
    }

    private static int union(JsonNode v, JsonNode def, boolean write, String path) {
        JsonNode choices = def.path("variants");
        if (def.has("property") && (!def.path("tags").isEmpty() || def.has("tagPatterns"))) {
            JsonNode tag = v.get(def.get("property").asText());
            JsonNode rule = tag == null || tag.isNull() || tag.isContainerNode() ? null : def.path("tags").get(tag.asText());
            if (rule == null && tag != null && tag.isTextual()) {
                for (var match : def.path("tagPatterns")) {
                    if (Pattern.compile(match.path("pattern").asText()).matcher(tag.asText()).find()) {
                        rule = match.get("rule");
                        break;
                    }
                }
            }
            if (rule == null) {
                require(!write, path, "missing or unknown discriminator");
                return -1;
            }
            check(v, rule, write, path);
            for (int i = 0; i < choices.size(); i++) if (rule.equals(choices.get(i))) return i;
        }
        int best = -1, score = -1;
        JsonNode winner = null;
        for (int i = 0; i < choices.size(); i++) {
            JsonNode choice = choices.get(i);
            JsonNode candidate = v.deepCopy();
            var shape = schema.path("types").path(choice.path("kind").asText());
            try {
                check(candidate, choice, write || shape.has("enum"), path);
            } catch (ValidationException ignored) {
                continue;
            }
            if (best >= 0 && def.path("oneOf").asBoolean()) {
                require(!write, path, "ambiguous oneOf");
                return -1;
            }
            int matches = shape.has("enum") ? Integer.MAX_VALUE : 0;
            for (var field : shape.path("fields")) if (v.has(field.path("wire").asText())) matches++;
            if (matches > score) {
                score = matches;
                best = i;
                winner = candidate;
            }
        }
        require(!write || best >= 0, path, "no matching variant");
        if (v instanceof ObjectNode obj && winner instanceof ObjectNode fields) obj.removeAll().setAll(fields);
        if (v instanceof com.fasterxml.jackson.databind.node.ArrayNode array
                && winner instanceof com.fasterxml.jackson.databind.node.ArrayNode items) array.removeAll().addAll(items);
        return best;
    }

    private static void length(int n, JsonNode rule, String path) {
        require(n >= rule.path("minLength").asLong(), path, "too short");
        require(!rule.has("maxLength") || n <= rule.get("maxLength").asLong(), path, "too long");
    }

    private static void require(boolean ok, String path, String message) {
        if (!ok) throw new ValidationException(path + ": " + message);
    }
}
