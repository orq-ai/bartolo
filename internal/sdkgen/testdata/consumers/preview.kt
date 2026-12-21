import preview.sdk.kotlin.models.AgentToolInputCrud
import preview.sdk.kotlin.models.ProviderToolInput

fun main() {
    val tool = AgentToolInputCrud.ofProviderToolInput(ProviderToolInput("openai:web_search"))
    check(tool.asProviderToolInput().type == "openai:web_search")
}
