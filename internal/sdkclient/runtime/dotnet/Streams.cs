using System.Collections.Generic;
using System.Globalization;
using Newtonsoft.Json.Linq;

namespace BartoloSDK
{
    public sealed class ServerEvent<T>
    {
        public T Data { get; set; } = default!;
        public string? Event { get; set; }
        public string? Id { get; set; }
        public long? RetryMs { get; set; }
    }

    internal sealed class Streams
    {
        private readonly JToken format;
        private readonly List<string> data = new List<string>();
        private string? id, eventName;
        private long? retry;

        internal Streams(JToken format) => this.format = format;

        // Return true at a sentinel, closing the HTTP response immediately.
        internal bool Feed(string? line, out JToken? item)
        {
            item = null;
            var rule = format["type"];
            if ((string?)format["encoding"] == "json-lines")
            {
                if (string.IsNullOrWhiteSpace(line)) return false;
                item = Codec.Parse(line!);
                Codec.Check(item, rule, false, "item");
                return false;
            }
            if (!string.IsNullOrEmpty(line))
            {
                int i = line!.IndexOf(':');
                var value = i < 0 ? "" : line.Substring(i + 1);
                if (value.StartsWith(" ")) value = value.Substring(1);
                switch (i < 0 ? line : line.Substring(0, i))
                {
                    case "data": data.Add(value); break;
                    case "event": eventName = value; break;
                    case "id": if (!value.Contains("\0")) id = value; break;
                    case "retry":
                        if (long.TryParse(value, NumberStyles.None, CultureInfo.InvariantCulture, out long ms)) retry = ms;
                        break;
                }
                return false;
            }
            if (data.Count > 0)
            {
                var payload = string.Join("\n", data);
                if (payload == (string?)format["sentinel"]) return true;
                JToken parsed;
                try { parsed = Codec.Parse(payload); }
                catch (ValidationException) when ((string?)rule?["kind"] is "string" or "any") { parsed = new JValue(payload); }
                bool envelope = format.Value<bool>("envelope");
                var frame = new JObject { ["data"] = parsed };
                if (id != null) frame["id"] = id;
                if (eventName != null) frame["event"] = eventName;
                if (retry != null) frame[envelope ? "retry" : "retryMs"] = retry;
                Codec.Check(envelope ? frame : parsed, rule, false, "event");
                item = frame;
            }
            data.Clear();
            retry = null;
            eventName = null;
            return false;
        }
    }
}
