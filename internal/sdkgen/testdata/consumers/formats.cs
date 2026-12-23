using FormatsSdk;
using System.Text;

var url = Environment.GetEnvironmentVariable("SDK_URL");
using var client = new Client(new ClientOptions {
    ServerUrl = url, Credentials = { ["project"] = () => "project", ["token"] = () => "token", ["session"] = () => "session" }
});
var result = await client.Legacy.SubmitAsync("a/b", new Input { Name = "demo", Silent = false },
    7, "header", "blue", new() { "a", "b" }, new() { ["part"] = 42 });
var job = Codec.Read<Job>(result!);
if (job.ApiKey != "a" || job.ApiKey2 != "b" || job.JobKind != "batch") throw new Exception("Wrong field aliases");
if ((await client.SearchAsync()).Data?.Count != 0) throw new Exception("Search");
using var basic = new Client(new ClientOptions { ServerUrl = url, Credentials = { ["basic"] = () => "user:pass" } });
await basic.PrivateAsync();
if (await client.SaveAsync(Encoding.UTF8.GetBytes("file\0data")) != "ok" || await client.SaveTextAsync("café") != "ok")
    throw new Exception("File");
var input = new WatchRequest { Stream = false, Channel = "logs" };
var ids = new List<string>();
await foreach (var e in client.WatchStreamAsync(input)) { ids.Add(e.Data.Id); break; }
if (input.Stream != false || (await client.WatchAsync(input)).Id != "snapshot") throw new Exception("Mutated body");
await foreach (var e in client.FramesStreamAsync()) ids.Add(e.Data.Id);
await foreach (var e in client.PayloadsStreamAsync()) ids.Add(e.Data.Data.Id);
if (string.Join(",", ids) != "stream,job,nested") throw new Exception("SSE envelopes");
