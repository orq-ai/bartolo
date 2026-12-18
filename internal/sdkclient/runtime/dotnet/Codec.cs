using System;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Linq;
using System.Text;
using System.Text.RegularExpressions;
using Newtonsoft.Json;
using Newtonsoft.Json.Linq;

namespace BartoloSDK
{
    public sealed class ValidationException : ArgumentException
    {
        public ValidationException(string message) : base(message) {}
    }

    public abstract class WireValue<T>
    {
        public T Value { get; }
        protected WireValue(T value) => Value = value;
        public override bool Equals(object? other) => other is WireValue<T> v &&
            v.GetType() == GetType() && EqualityComparer<T>.Default.Equals(Value, v.Value);
        public override int GetHashCode() => Value?.GetHashCode() ?? 0;
    }

    // Concrete converters keep each wrapper's constructor visible to AOT compilers.
    public abstract class WireConverter<T, V> : JsonConverter where T : WireValue<V>
    {
        protected abstract T Wrap(V value);
        public override bool CanConvert(Type type) => type == typeof(T);
        public override object? ReadJson(JsonReader reader, Type type, object? existing, JsonSerializer serializer) =>
            reader.TokenType == JsonToken.Null ? null : Wrap(serializer.Deserialize<V>(reader)!);
        public override void WriteJson(JsonWriter writer, object? value, JsonSerializer serializer)
        {
            if (value is T v) serializer.Serialize(writer, v.Value);
            else writer.WriteNull();
        }
    }

    public static class Codec
    {
        internal static readonly JObject Schema = Load();
        internal static JToken Types => Schema["types"]!;

        private static JObject Load()
        {
            using var bytes = new MemoryStream(Convert.FromBase64String(BartoloSchema.Gzip));
            using var gzip = new GZipStream(bytes, CompressionMode.Decompress);
            using var input = new StreamReader(gzip, Encoding.UTF8);
            return (JObject)Parse(input.ReadToEnd());
        }

        // Do not inherit application-wide JsonConvert settings or interpret
        // arbitrary API fields such as "$type" and "$ref" as metadata.
        private static JsonSerializer Serializer() => new JsonSerializer {
            DateParseHandling = DateParseHandling.None,
            MetadataPropertyHandling = MetadataPropertyHandling.Ignore,
            TypeNameHandling = TypeNameHandling.None
        };

        internal static JToken Parse(string text)
        {
            try
            {
                using var reader = new JsonTextReader(new StringReader(text)) { DateParseHandling = DateParseHandling.None };
                var token = JToken.ReadFrom(reader);
                if (reader.Read()) throw new ValidationException("Trailing JSON");
                return token;
            }
            catch (JsonException) { throw new ValidationException("Invalid JSON"); }
        }

        internal static JToken Tree(object? value) => value == null ? JValue.CreateNull()
            : value is JToken token ? token.DeepClone() : JToken.FromObject(value, Serializer());

        public static T Read<T>(JToken value)
        {
            try { return value.ToObject<T>(Serializer())!; }
            catch (JsonException) { throw new ValidationException("Cannot decode " + typeof(T).Name); }
        }

        internal static T Constant<T>(string name, int index) => Read<T>(Types[name]!["enum"]![index]!);

        internal static JToken Wrap(string name, int index, object? value)
        {
            var node = Tree(value);
            var shape = Types[name]!;
            Check(node, shape["variants"]![index], true, name);
            if (shape["property"] != null && Select(node, shape, true, name) != index)
                throw new ValidationException(name + ": wrong discriminator");
            return node;
        }

        internal static int Selected(string name, JToken value) => Select(value.DeepClone(), Types[name]!, false, name);
        internal static T Variant<T>(string name, int index, JToken value) =>
            Selected(name, value) == index ? Read<T>(value) : throw new ValidationException(name + ": wrong variant");

        internal static void Check(JToken value, JToken? rule, bool write, string path, int depth = 0)
        {
            if (depth > 128) throw new ValidationException(path + ": excessive nesting");
            if (rule == null || rule.Type == JTokenType.Null) return;
            var kind = rule["kind"]!.ToString();
            if (kind == "any" || value.Type == JTokenType.Null && rule.Value<bool>("nullable")) return;
            Require(value.Type != JTokenType.Null, path, "unexpected null");
            var shape = Types[kind];
            if (shape != null)
            {
                if (shape["fields"] is JArray fields)
                {
                    if (value is not JObject obj) throw new ValidationException(path + ": expected an object");
                    var known = new HashSet<string>();
                    foreach (var f in fields)
                    {
                        var key = f["wire"]!.ToString();
                        known.Add(key);
                        if (f.Value<bool>(write ? "readOnly" : "writeOnly")) { obj.Remove(key); continue; }
                        if (obj.TryGetValue(key, out var item)) Check(item, f["type"], write, path + "." + key, depth + 1);
                        else Require(!f.Value<bool>("required"), path + "." + key, "required");
                    }
                    foreach (var prop in obj.Properties().Where(p => !known.Contains(p.Name)))
                    {
                        Require(!shape.Value<bool>("closed"), path + "." + prop.Name, "unexpected field");
                        Check(prop.Value, shape["extra"], write, path + "." + prop.Name, depth + 1);
                    }
                }
                else if (shape["enum"] is JArray members)
                {
                    if (members.Any(v => JToken.DeepEquals(v, value))) return;
                    Require(!write, path, "unknown " + kind + " value");
                    Check(value, new JObject { ["kind"] = shape["base"] }, false, path, depth + 1);
                }
                else if (shape["variants"] != null) Select(value, shape, write, path, depth + 1);
                else Check(value, shape["collection"], write, path, depth + 1);
                return;
            }
            switch (kind)
            {
                case "string":
                    Require(value.Type == JTokenType.String, path, "expected a string");
                    var text = value.ToString();
                    Length(text.Count(c => !char.IsLowSurrogate(c)), rule, path);
                    if (rule["pattern"] is JToken pattern)
                        Require(Regex.IsMatch(text, pattern.ToString(), RegexOptions.CultureInvariant, TimeSpan.FromMilliseconds(100)), path, "pattern mismatch");
                    break;
                case "binary":
                    Require(value.Type == JTokenType.Bytes || value.Type == JTokenType.String, path, "expected bytes");
                    break;
                case "boolean":
                    Require(value.Type == JTokenType.Boolean, path, "expected a boolean");
                    break;
                case "integer":
                case "number":
                    Require(value.Type == JTokenType.Integer || kind == "number" && value.Type == JTokenType.Float, path, "expected " + kind);
                    var n = value.Value<double>();
                    Require(!double.IsInfinity(n) && !double.IsNaN(n), path, "expected a finite number");
                    if (rule["min"] is JToken min)
                        Require(rule.Value<bool>("exclusiveMin") ? n > (double)min : n >= (double)min, path, "below minimum");
                    if (rule["max"] is JToken max)
                        Require(rule.Value<bool>("exclusiveMax") ? n < (double)max : n <= (double)max, path, "above maximum");
                    if (rule["multipleOf"] is JToken step)
                    {
                        double ratio = n / (double)step;
                        Require(Math.Abs(ratio - Math.Round(ratio)) <= 2.23e-16 * Math.Max(1, Math.Abs(ratio)), path, "invalid multiple");
                    }
                    break;
                case "array":
                    if (value is not JArray items) throw new ValidationException(path + ": expected an array");
                    Length(items.Count, rule, path);
                    for (int i = 0; i < items.Count; i++) Check(items[i], rule["item"], write, path + "[" + i + "]", depth + 1);
                    break;
                case "map":
                    if (value is not JObject map) throw new ValidationException(path + ": expected a map");
                    foreach (var p in map.Properties()) Check(p.Value, rule["item"], write, path + "." + p.Name, depth + 1);
                    break;
                default:
                    throw new ValidationException(path + ": unknown schema type " + kind);
            }
        }

        private static int Select(JToken value, JToken shape, bool write, string path, int depth = 0)
        {
            var variants = (JArray)shape["variants"]!;
            if (shape["property"] is JToken property && shape["tags"] is JObject tags && (tags.HasValues || shape["tagPatterns"] != null))
            {
                var tag = (value as JObject)?[property.ToString()];
                var chosen = tag == null || tag.Type == JTokenType.Null ? null :
                    tags[tag.Type == JTokenType.String ? tag.ToString() : tag.ToString(Formatting.None)];
                if (chosen == null && tag?.Type == JTokenType.String && shape["tagPatterns"] is JArray patterns)
                {
                    chosen = patterns.FirstOrDefault(m => Regex.IsMatch(tag.ToString(), m["pattern"]!.ToString(),
                        RegexOptions.CultureInvariant, TimeSpan.FromMilliseconds(100)))?["rule"];
                }
                if (chosen == null)
                {
                    Require(!write, path, "missing or unknown discriminator");
                    return -1;
                }
                Check(value, chosen, write, path, depth + 1);
                return variants.IndexOf(variants.First(v => JToken.DeepEquals(v, chosen)));
            }
            int best = -1, score = -1;
            JToken? winner = null;
            for (int i = 0; i < variants.Count; i++)
            {
                var choice = variants[i];
                var def = Types[choice["kind"]!.ToString()];
                var candidate = value.DeepClone();
                try { Check(candidate, choice, write || def?["enum"] != null, path, depth + 1); }
                catch (ValidationException) { continue; }
                if (best >= 0 && shape.Value<bool>("oneOf"))
                {
                    Require(!write, path, "ambiguous oneOf");
                    return -1;
                }
                int matches = def?["enum"] != null ? int.MaxValue : 0;
                if (def?["fields"] is JArray fields && value is JObject obj)
                    matches = fields.Count(f => obj.ContainsKey(f["wire"]!.ToString()));
                if (matches > score) { best = i; score = matches; winner = candidate; }
            }
            Require(!write || best >= 0, path, "no matching variant");
            if (value is JContainer container && winner is JContainer selected)
                container.ReplaceAll(selected.Children().ToList());
            return best;
        }

        private static void Length(int count, JToken rule, string path)
        {
            Require(count >= rule.Value<long>("minLength"), path, "too short");
            Require(rule["maxLength"] == null || count <= rule.Value<long>("maxLength"), path, "too long");
        }

        private static void Require(bool ok, string path, string message)
        {
            if (!ok) throw new ValidationException(path + ": " + message);
        }
    }
}
