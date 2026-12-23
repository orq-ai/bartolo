import preview.sdk.Models.AgentToolInputCrud;
import preview.sdk.Models.ProviderToolInput;

public class Consumer {
    public static void main(String[] args) {
        var tool = AgentToolInputCrud.ofProviderToolInput(new ProviderToolInput("openai:web_search"));
        assert tool.asProviderToolInput().type().equals("openai:web_search");
    }
}
