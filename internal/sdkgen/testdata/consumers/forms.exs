alias FormsSdk.{Client, Forms, Models.Input, ValidationError}
client = Client.new(server_url: System.fetch_env!("SDK_URL"), api_key: "optional")
input = %Input{meta: %{}, list: ["abc"]}

for attempts <- [1, 3, 8] do
  {:error, %ValidationError{}} = Forms.submit(client, body: input, attempts: attempts)
end

{:error, %ValidationError{}} = Forms.submit(client, body: %{input | list: ["123"]}, attempts: 4)
{:ok, _} = Forms.submit(client, body: input, attempts: 4)
