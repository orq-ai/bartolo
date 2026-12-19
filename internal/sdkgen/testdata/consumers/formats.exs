alias FormatsSdk.{Client, Legacy, Models.Input, Models.Job, Models.WatchRequest}
url = System.fetch_env!("SDK_URL")

client =
  Client.new(
    server_url: url,
    credentials: %{"project" => "project", "token" => "token", "session" => "session"}
  )

basic = Client.new(server_url: url, credentials: %{"basic" => "user:pass"})

{:ok, %Job{api_key: "a", api_key2: "b", job_kind: "batch"}} =
  Legacy.submit(client,
    id: "a/b",
    body: %Input{name: "demo", silent: false},
    id2: 7,
    id3: "header",
    stage: "blue",
    parts: ["a", "b"],
    filter: %{"part" => 42}
  )

{:ok, %{data: []}} = Client.search(client)
{:ok, _} = Client.private(basic)
{:ok, "ok"} = Client.save(client, body: "file\0data")
{:ok, "ok"} = Client.save_text(client, body: "café")
input = %WatchRequest{stream: false, channel: "logs"}
{:ok, events} = Client.watch_stream(client, body: input)
[%{data: %Job{id: "stream"}}] = Enum.take(events, 1)
{:ok, %Job{id: "snapshot"}} = Client.watch(client, body: input)
{:ok, frames} = Client.frames_stream(client)
[%{data: %Job{id: "job"}}] = Enum.to_list(frames)
{:ok, payloads} = Client.payloads_stream(client)
[%{data: %{data: %Job{id: "nested"}}}] = Enum.to_list(payloads)
