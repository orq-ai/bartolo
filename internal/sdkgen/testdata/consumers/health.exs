alias HealthSdk.{Client, TransportError}
client = Client.new(server_url: System.fetch_env!("SDK_URL"))
{:ok, nil} = Client.health(client)

{:error, %TransportError{message: "request timeout"}} =
  Client.health(client, [], headers: %{"X-Retry" => "yes"}, timeout_ms: 2_000, retries: 1)
