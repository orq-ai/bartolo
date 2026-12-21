alias PreviewSdk.Models.{AgentToolInputCrud, ProviderToolInput}

tool = AgentToolInputCrud.provider_tool_input(%ProviderToolInput{type: "openai:web_search"})
wire = tool |> AgentToolInputCrud.to_wire() |> Jason.encode!() |> Jason.decode!()

%AgentToolInputCrud{
  variant: :provider_tool_input,
  value: %ProviderToolInput{type: "openai:web_search"}
} =
  AgentToolInputCrud.from_wire(wire)
