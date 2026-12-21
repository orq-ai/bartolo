using PreviewSdk;

var tool = AgentToolInputCrud.FromProviderToolInput(new ProviderToolInput { Type = "openai:web_search" });
if (tool.AsProviderToolInput().Type != "openai:web_search") throw new Exception("Wrong provider tool");
