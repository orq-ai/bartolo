using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Net.Http;
using System.Runtime.CompilerServices;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using Newtonsoft.Json.Linq;

namespace BartoloSDK
{
    public class RequestOptions
    {
        public int? TimeoutMs { get; set; }
        public int? Retries { get; set; }
        public IDictionary<string, string> Headers { get; } = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
    }

    public sealed class ClientOptions : RequestOptions
    {
        public string? ServerUrl { get; set; }
        public string? ApiKey { get; set; }
        public IDictionary<string, Func<string>> Credentials { get; } = new Dictionary<string, Func<string>>();
        // The caller owns an injected HttpClient and its redirect policy.
        public HttpClient? HttpClient { get; set; }
    }

    public sealed class ApiException : Exception
    {
        public int Status { get; }
        public IReadOnlyDictionary<string, string> Headers { get; }
        public byte[] Body { get; }
        public JToken? Detail { get; }

        internal ApiException(HttpResponseMessage response, byte[] body, JToken? detail)
            : base("HTTP " + (int)response.StatusCode)
        {
            Status = (int)response.StatusCode;
            var headers = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
            foreach (var kv in response.Headers.Concat(response.Content.Headers)) headers[kv.Key] = string.Join(", ", kv.Value);
            Headers = headers;
            Body = body;
            Detail = detail;
        }
    }

    internal sealed class Transport : IDisposable
    {
        private readonly HttpClient http;
        private readonly bool ownsHttp;
        private readonly string server;
        private readonly string? apiKey;
        private readonly int? timeoutMs;
        private readonly int retries;
        private readonly IDictionary<string, string> headers;
        private readonly IDictionary<string, Func<string>> credentials;

        internal Transport(ClientOptions opts)
        {
            var url = opts.ServerUrl ?? Codec.Schema["server"]!.ToString();
            if (!Uri.TryCreate(url, UriKind.Absolute, out var uri) || uri.Scheme != "https" && uri.Scheme != "http" ||
                uri.UserInfo != "" || uri.Query != "" || uri.Fragment != "")
                throw new ArgumentException("Set ServerUrl to an HTTP(S) base URL");
            server = url.TrimEnd('/');
            apiKey = opts.ApiKey;
            timeoutMs = opts.TimeoutMs;
            retries = opts.Retries ?? Codec.Schema.Value<int>("retries");
            headers = new Dictionary<string, string>(opts.Headers);
            credentials = new Dictionary<string, Func<string>>(opts.Credentials);
            ownsHttp = opts.HttpClient == null;
            http = opts.HttpClient ?? new HttpClient(new HttpClientHandler { AllowAutoRedirect = false }) {
                Timeout = Timeout.InfiniteTimeSpan
            };
        }

        public void Dispose() { if (ownsHttp) http.Dispose(); }

        private CancellationTokenSource Deadline(JToken op, RequestOptions? options, CancellationToken token)
        {
            var ms = options?.TimeoutMs ?? timeoutMs ?? op.Value<int?>("timeout") ?? Codec.Schema.Value<int>("timeout");
            if (ms < 0) throw new ArgumentOutOfRangeException(nameof(options));
            var source = CancellationTokenSource.CreateLinkedTokenSource(token);
            if (ms > 0) source.CancelAfter(ms);
            return source;
        }

        internal async Task<T> Call<T>(string key, Dictionary<string, object?> args, RequestOptions? options, CancellationToken token)
        {
            var node = await Fetch(key, args, options, token).ConfigureAwait(false);
            return node == null ? default! : Codec.Read<T>(node);
        }

        private async Task<JToken?> Fetch(string key, Dictionary<string, object?> args, RequestOptions? options, CancellationToken token)
        {
            var op = Codec.Schema["operations"]![key]!;
            using var deadline = Deadline(op, options, token);
            using var response = await Send(op, args, options, deadline.Token).ConfigureAwait(false);
            using var registration = deadline.Token.Register(response.Dispose);
            var format = await Content(op, response, deadline.Token).ConfigureAwait(false);
            if (format == null) return null;
            var bytes = await response.Content.ReadAsByteArrayAsync().ConfigureAwait(false);
            deadline.Token.ThrowIfCancellationRequested();
            return Parse(format, bytes);
        }

        internal async IAsyncEnumerable<T> Pages<T>(string key, Dictionary<string, object?> args, RequestOptions? options,
                                                    [EnumeratorCancellation] CancellationToken token)
        {
            var page = Codec.Schema["operations"]![key]!["page"]!;
            string cursor = page["cursor"]!.ToString();
            if (page["before"] is JToken before && args[before.ToString()] != null)
                throw new ValidationException("Forward pagination cannot use ending_before");
            var seen = new HashSet<string>();
            if (args[cursor] is string current) seen.Add(current);
            while (true)
            {
                var value = await Fetch(key, args, options, token).ConfigureAwait(false);
                if (value == null) throw new ValidationException("Missing page");
                yield return Codec.Read<T>(value);
                bool? more = page["more"] is JToken field ? value.Value<bool?>(field.ToString()) : null;
                if (more == false) yield break;
                string? next = null;
                if (page["next"] is JToken keyName) next = (string?)value[keyName.ToString()];
                else if (more == true) next = (string?)value[page["items"]!.ToString()]?.Last?[page["id"]!.ToString()];
                if (more == null && string.IsNullOrEmpty(next)) yield break;
                if (string.IsNullOrEmpty(next) || !seen.Add(next!)) throw new ValidationException("Missing or repeated cursor");
                args[cursor] = next;
            }
        }

        internal async IAsyncEnumerable<T> Stream<T>(string key, Dictionary<string, object?> args, RequestOptions? options,
                                                     [EnumeratorCancellation] CancellationToken token)
        {
            var op = Codec.Schema["operations"]![key]!;
            using var deadline = Deadline(op, options, token);
            using var response = await Send(op, args, options, deadline.Token).ConfigureAwait(false);
            using var registration = deadline.Token.Register(response.Dispose);
            var format = await Content(op, response, deadline.Token).ConfigureAwait(false);
            if (format == null) yield break;
            using var input = await response.Content.ReadAsStreamAsync().ConfigureAwait(false);
            using var reader = new StreamReader(input, Encoding.UTF8);
            var frames = new Streams(format);
            while (true)
            {
                string? line = await reader.ReadLineAsync().ConfigureAwait(false);
                deadline.Token.ThrowIfCancellationRequested();
                if (frames.Feed(line, out var item)) yield break;
                if (item != null) yield return Codec.Read<T>(item);
                if (line == null) yield break;
            }
        }

        private async Task<HttpResponseMessage> Send(JToken op, Dictionary<string, object?> args, RequestOptions? options,
                                                      CancellationToken token)
        {
            int remaining = options?.Retries ?? retries;
            if (remaining < 0) throw new ArgumentOutOfRangeException(nameof(options));
            for (int attempt = 0; ; attempt++)
            {
                token.ThrowIfCancellationRequested();
                using var request = new Wire().Prepare(server, op, args, headers, options, credentials, apiKey);
                bool safe = request.Method.Method is "GET" or "HEAD" or "PUT" or "DELETE" or "OPTIONS" ||
                    request.Headers.TryGetValues("Idempotency-Key", out var keys) && keys.Any(s => !string.IsNullOrWhiteSpace(s));
                var delay = TimeSpan.FromMilliseconds(100 << Math.Min(attempt, 6));
                try
                {
                    var response = await http.SendAsync(request, HttpCompletionOption.ResponseHeadersRead, token).ConfigureAwait(false);
                    if (!safe || attempt >= remaining || (int)response.StatusCode is not (408 or 429 or 500 or 502 or 503 or 504))
                        return response;
                    using (response)
                    {
                        var retry = response.Headers.RetryAfter;
                        delay = retry?.Delta ?? retry?.Date - DateTimeOffset.UtcNow ?? delay;
                    }
                }
                catch (HttpRequestException) when (safe && attempt < remaining && !token.IsCancellationRequested) {}
                if (delay > TimeSpan.Zero) await Task.Delay(delay, token).ConfigureAwait(false);
            }
        }

        private static JToken? Find(JToken? choices, int status) =>
            choices?[status.ToString()] ?? choices?[status / 100 + "XX"] ?? choices?["default"];

        private static async Task<JToken?> Content(JToken op, HttpResponseMessage response, CancellationToken token)
        {
            int status = (int)response.StatusCode;
            if (!response.IsSuccessStatusCode)
            {
                var input = await response.Content.ReadAsStreamAsync().ConfigureAwait(false);
                byte[] body = new byte[65536];
                int offset = 0;
                while (offset < body.Length)
                {
                    int n = await input.ReadAsync(body, offset, body.Length - offset, token).ConfigureAwait(false);
                    if (n == 0) break;
                    offset += n;
                }
                Array.Resize(ref body, offset);
                JToken? detail = null;
                var error = Find(op["errors"], status);
                if (error != null && error.Type != JTokenType.Null)
                {
                    try { detail = Parse(error, body); } catch (ValidationException) {}
                }
                throw new ApiException(response, body, detail);
            }
            var format = Find(op["results"], status);
            if (format == null && op["results"]!.HasValues) throw new ValidationException("Unexpected HTTP status " + status);
            return format?.Type == JTokenType.Null ? null : format;
        }

        private static JToken Parse(JToken format, byte[] bytes)
        {
            JToken result = (string?)format["encoding"] switch
            {
                "binary" => new JValue(bytes),
                "text" => new JValue(Encoding.UTF8.GetString(bytes)),
                _ => Codec.Parse(Encoding.UTF8.GetString(bytes))
            };
            Codec.Check(result, format["type"], false, "response");
            return result;
        }
    }
}
