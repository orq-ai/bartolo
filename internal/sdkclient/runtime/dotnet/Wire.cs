using System;
using System.Collections.Generic;
using System.Linq;
using System.Net.Http;
using System.Net.Http.Headers;
using System.Text;
using Newtonsoft.Json;
using Newtonsoft.Json.Linq;

namespace BartoloSDK
{
    internal sealed class Wire
    {
        private readonly Dictionary<string, string> headers = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
        private readonly List<string> query = new List<string>(), cookies = new List<string>();
        private string path = "";

        internal HttpRequestMessage Prepare(string server, JToken op, Dictionary<string, object?> args,
            IDictionary<string, string> defaults, RequestOptions? options,
            IDictionary<string, Func<string>> credentials, string? apiKey)
        {
            path = op["path"]!.ToString();
            headers["User-Agent"] = Codec.Schema["userAgent"]!.ToString();
            foreach (var kv in defaults) headers[kv.Key] = kv.Value;
            if (op["accept"] is JToken accept) headers["Accept"] = accept.ToString();
            if (op["params"] is JArray parameters)
            {
                foreach (var p in parameters)
                {
                    var arg = args[p["key"]!.ToString()];
                    if (arg == null && !p.Value<bool>("required")) continue;
                    var value = Codec.Tree(arg);
                    Codec.Check(value, p["type"], true, p["name"]!.ToString());
                    Parameter(p, value);
                }
            }
            if (op["security"] is JArray groups) Authorize(groups, credentials, apiKey);
            if (cookies.Count != 0) headers["Cookie"] = string.Join("; ", cookies);
            if (options != null) foreach (var kv in options.Headers) headers[kv.Key] = kv.Value;
            var url = server + path + (query.Count == 0 ? "" : "?" + string.Join("&", query));
            var request = new HttpRequestMessage(new HttpMethod(op["method"]!.ToString()), url);
            try
            {
                if (op["body"] is JToken body && args.TryGetValue("body", out var input) &&
                    (input != null || op.Value<bool>("required") || op.Value<bool>("stream")))
                {
                    JToken value = Codec.Tree(input);
                    if (op.Value<bool>("stream"))
                    {
                        if (value.Type == JTokenType.Null) value = new JObject();
                        value["stream"] = true;
                    }
                    Codec.Check(value, body["type"], true, "body");
                    request.Content = Encode(body, value);
                }
                foreach (var kv in headers)
                {
                    if (kv.Key.IndexOfAny(new[] {'\r','\n'}) >= 0 || kv.Value.IndexOfAny(new[] {'\r','\n'}) >= 0)
                        throw new ValidationException("Invalid header");
                    if (request.Headers.TryAddWithoutValidation(kv.Key, kv.Value)) continue;
                    if (request.Content == null) throw new ValidationException("Invalid request header");
                    request.Content.Headers.Remove(kv.Key);
                    request.Content.Headers.Add(kv.Key, kv.Value);
                }
                return request;
            }
            catch { request.Dispose(); throw; }
        }

        private void Authorize(JArray groups, IDictionary<string, Func<string>> credentials, string? apiKey)
        {
            foreach (var group in groups.Children<JArray>())
            {
                if (group.Count == 0) continue;
                var tokens = new List<string>();
                foreach (var cred in group)
                {
                    var token = credentials.TryGetValue(cred["id"]!.ToString(), out var provider) ?
                        provider() : group.Count == 1 ? apiKey : null;
                    if (string.IsNullOrEmpty(token) || cred["in"] == null) break;
                    var scheme = (string?)cred["scheme"];
                    if (scheme == "Basic") token = Convert.ToBase64String(Encoding.UTF8.GetBytes(token!));
                    tokens.Add(scheme == null ? token! : scheme + " " + token);
                }
                if (tokens.Count != group.Count) continue;
                for (int i = 0; i < group.Count; i++)
                    Put(group[i]["in"]!.ToString(), group[i]["name"]!.ToString(), tokens[i]);
                return;
            }
            if (groups.Count != 0 && groups.All(g => g.HasValues))
                throw new ValidationException("Missing required credentials");
        }

        private static string Text(JToken item) => item.Type == JTokenType.String ? item.ToString() : item.ToString(Formatting.None);

        private void Put(string location, string key, string value)
        {
            switch (location)
            {
                case "path":
                    if (value == "." || value == "..") throw new ValidationException("Invalid path segment");
                    path = path.Replace("{" + key + "}", Uri.EscapeDataString(value));
                    break;
                case "header": headers[key] = value; break;
                case "query": query.Add(Uri.EscapeDataString(key) + "=" + Uri.EscapeDataString(value)); break;
                case "cookie": cookies.Add(Uri.EscapeDataString(key) + "=" + Uri.EscapeDataString(value)); break;
                default: throw new ValidationException("Invalid parameter location");
            }
        }

        private void Parameter(JToken p, JToken value)
        {
            string key = p["name"]!.ToString(), location = p["in"]!.ToString();
            var style = (string?)p["style"];
            bool explode = p.Value<bool>("explode");
            bool expand = explode && (location == "cookie" || location == "query");
            if (value is JArray items)
            {
                if (expand) foreach (var item in items) Put(location, key, Text(item));
                else Put(location, key, string.Join(style == "pipeDelimited" ? "|" : style == "spaceDelimited" ? " " : ",", items.Select(Text)));
            }
            else if (value is JObject obj)
            {
                if (style == "deepObject")
                    foreach (var item in obj.Properties()) Put(location, key + "[" + item.Name + "]", Text(item.Value));
                else if (expand)
                    foreach (var item in obj.Properties()) Put(location, item.Name, Text(item.Value));
                else Put(location, key, string.Join(",", obj.Properties().Select(item => item.Name + (explode ? "=" : ",") + Text(item.Value))));
            }
            else Put(location, key, Text(value));
        }

        private static IEnumerable<KeyValuePair<string,JToken>> Entries(JToken value)
        {
            foreach (var p in ((JObject)value).Properties())
            {
                if (p.Value is JArray array)
                    foreach (var item in array) yield return new KeyValuePair<string, JToken>(p.Name, item);
                else yield return new KeyValuePair<string, JToken>(p.Name, p.Value);
            }
        }

        private static HttpContent Encode(JToken body, JToken value)
        {
            HttpContent result;
            switch ((string?)body["encoding"])
            {
                case "binary": result = new ByteArrayContent(value.Value<byte[]>()!); break;
                case "text": result = new StringContent(Text(value), Encoding.UTF8); break;
                case "form":
                    result = new FormUrlEncodedContent(Entries(value).Select(kv => new KeyValuePair<string, string>(kv.Key, Text(kv.Value))));
                    break;
                case "multipart":
                    var multipart = new MultipartFormDataContent();
                    foreach (var kv in Entries(value))
                    {
                        var key = kv.Key.Replace("\"", "%22").Replace("\r", "%0D").Replace("\n", "%0A");
                        if (kv.Value.Type == JTokenType.Bytes)
                            multipart.Add(new ByteArrayContent(kv.Value.Value<byte[]>()!), key, "upload");
                        else multipart.Add(new StringContent(Text(kv.Value), Encoding.UTF8), key);
                    }
                    return multipart;
                default: result = new StringContent(value.ToString(Formatting.None), Encoding.UTF8); break;
            }
            result.Headers.ContentType = MediaTypeHeaderValue.Parse(body["media"]!.ToString());
            return result;
        }
    }
}
