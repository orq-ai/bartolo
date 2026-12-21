import formats.sdk.kotlin.*
import formats.sdk.kotlin.models.*
import com.fasterxml.jackson.core.type.TypeReference

suspend fun main() {
    val url = System.getenv("SDK_URL")
    val client = Client(ClientOptions().serverUrl(url).credential("project", "project")
        .credential("token", "token").credential("session", "session"))
    val result = client.legacy.submit("a/b", Input("demo", false), 7, "header", "blue",
        listOf("a", "b"), mapOf("part" to 42L))
    val job = Codec.read(result, object : TypeReference<Job>() {})
    check(job.apiKey == "a" && job.apiKey2 == "b" && job.jobKind == "batch")
    check(client.search().data?.isEmpty() == true)
    Client(ClientOptions().serverUrl(url).credential("basic", "user:pass")).private_()
    check(client.save("file\u0000data".toByteArray()) == "ok" && client.saveText("café") == "ok")

    val input = WatchRequest(stream = false, channel = "logs")
    val ids = mutableListOf<String>()
    client.watchStream(input) { ids.add(it.data().id); false }
    check(input.stream == false && client.watch(input).id == "snapshot")
    client.framesStream { ids.add(it.data.id) }
    client.payloadsStream { ids.add(it.data().data.id) }
    check(ids == listOf("stream", "job", "nested"))
}
