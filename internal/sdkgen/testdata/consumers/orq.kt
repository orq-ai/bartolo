import orq.sdk.kotlin.Client
import orq.sdk.kotlin.models.*

suspend fun main() {
    val client = Client(System.getenv("SDK_URL"), "local")
    val keys = mutableListOf<String>()
    client.agents.listPages(limit = 1.0) { keys.add(it.data.first().key) }
    check(keys == listOf("alpha", "beta"))
    val body = CreateResponseRequest("example", CreateResponseRequestInput.ofString("hello"))
    val events = mutableListOf<String>()
    client.router.responses.createStream(body) { events.add(it.data().type) }
    check(events.single() == "response.output_text.delta")
    check(client.router.responses.create(body).id == "r1")
}
