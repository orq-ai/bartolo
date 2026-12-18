using OrqSdk;

using var client = new Client(Environment.GetEnvironmentVariable("SDK_URL"), "local");
var ids = new List<string>();
await foreach (var page in client.Agents.ListPagesAsync(limit: 1)) ids.Add(page.Data.Single().Key);
if (string.Join(",", ids) != "alpha,beta") throw new Exception("Incorrect Orq cursor");
var request = new CreateResponseRequest { Model = "example", Input = CreateResponseRequestInput.FromString("hello") };
var events = new List<string>();
await foreach (var item in client.Router.Responses.CreateStreamAsync(request)) events.Add(item.Data.Type);
if (events.Single() != "response.output_text.delta") throw new Exception("Incorrect stream event");
if ((await client.Router.Responses.CreateAsync(request)).Id != "r1") throw new Exception("Incorrect response");
