using WidgetsSdk;
using System.Text;

using var client = new Client(Environment.GetEnvironmentVariable("SDK_URL"), "secret");
var options = new RequestOptions { Headers = { ["X-Call"] = "yes" } };
var item = await client.Widgets.GetAsync("a b+c/d", "true", options);
if (item.Id != "w+1" || item.Source != "API" || item.Kind.Value != "new-value" || item.Shape.AsCircle().Radius != 2)
    throw new Exception("Invalid widget");
try {
    await client.Widgets.GetAsync("malformed", "true");
    throw new Exception("Wrong enum type accepted");
} catch (ValidationException) {}
try {
    await client.Widgets.GetAsync("timeout", "true", new RequestOptions { TimeoutMs = 250, Retries = 1 });
    throw new Exception("Ignored retry deadline");
} catch (OperationCanceledException) {}

var tags = new List<string> { "a", "b" };
var pages = new List<ListWidgetsResponse>();
await foreach (var page in client.Widgets.ListPagesAsync(limit: 2, tags: tags)) pages.Add(page);
if (pages.Count != 2 || pages.Last().HasMore) throw new Exception("Pagination failed");
try {
    await foreach (var page in client.Widgets.ListPagesAsync(limit: 3, tags: tags)) {}
    throw new Exception("Repeated cursor accepted");
} catch (ValidationException) {}
var retry = new WidgetInput { Name = "retry" };
try {
    await client.Widgets.CreateAsync(retry);
    throw new Exception("Replayed an unkeyed write");
} catch (ApiException ex) when (ex.Status == 503) {}
var keyed = new RequestOptions { Headers = { ["Idempotency-Key"] = "order-1" } };
if ((await client.Widgets.CreateAsync(retry, keyed)).Id != "w+1") throw new Exception("Missing retry");
try {
    await client.Widgets.CreateAsync(new WidgetInput { Name = "bad" });
    throw new Exception("Missing API error");
} catch (ApiException ex) when (ex.Status == 422) {
    if (ex.Headers["X-Request-ID"] != "request" || Codec.Read<CreateWidgetError422>(ex.Detail!).Fields?["name"] != "invalid")
        throw new Exception("Error metadata");
}

var events = new List<ServerEvent<Event>>();
await foreach (var frame in client.Widgets.Events.StreamAsync("42")) events.Add(frame);
var e = events.Single();
if (e.Id != "42" || e.Event != "update" || e.RetryMs != 200 || e.Data.Type != "café") throw new Exception("SSE");
var upload = new UploadFileRequest { File = Encoding.UTF8.GetBytes("file\0data") };
var lines = new List<string>();
await foreach (var line in client.Files.UploadAsync(upload)) lines.Add(line.Type);
if (string.Join(",", lines) != "one,two" || Encoding.UTF8.GetString(await client.Files.UploadDownloadAsync(upload)) != "binary\0data")
    throw new Exception("Upload");
