alias UnionsSdk.{Client, Messages, ValidationError}

alias UnionsSdk.Models.{
  ByName,
  Cat,
  Detail,
  Dog,
  Hours,
  Message,
  Pet,
  ProviderTool,
  Scalar,
  Score,
  Tool,
  Units
}

client = Client.new(server_url: System.fetch_env!("SDK_URL"))

message = %Message{
  pet: Pet.dog(%Dog{tag: "dog", name: "Spot"}),
  values: [Scalar.string("seven"), Scalar.integer(7), Scalar.boolean(false)],
  implicit: ByName.dog(%Dog{tag: "Dog", name: "Scout"}),
  units: Units.hours(%Hours{unit: "hour", amount: 2}),
  tool: Tool.provider_tool(%ProviderTool{kind: "openai:web_search"}),
  detail: Detail.score(%Score{points: 42}),
  color: "red"
}

{:ok, %Message{color: "#ff0000"} = result} = Messages.echo(client, body: message)
%Pet{variant: :cat, value: %Cat{tag: "kitten", friends: [first, last]}} = result.pet
%Pet{variant: :dog, value: %Dog{name: "Jo"}} = first
%Pet{variant: :unknown, value: %{"future" => true}} = last
%ByName{variant: :dog, value: %Dog{name: "Scout"}} = result.implicit
%Units{variant: :hours, value: %Hours{amount: 2}} = result.units
%Tool{variant: :provider_tool, value: %ProviderTool{kind: "openai:web_search"}} = result.tool
%Detail{variant: :score, value: %Score{points: 42}} = result.detail

[
  %Scalar{variant: :string, value: "seven"},
  %Scalar{variant: :integer, value: 7},
  %Scalar{variant: :boolean, value: false}
] = result.values

{:ok, %Pet{variant: :unknown, value: %{"future" => true}}} = Messages.future(client)

try do
  Pet.dog(%Dog{tag: "cat", name: "Spot"}) |> Pet.to_wire()
  raise "wrong discriminator accepted"
rescue
  ValidationError -> :ok
end
