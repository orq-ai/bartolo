import widgets.sdk.kotlin.*
import widgets.sdk.kotlin.models.*

suspend fun main() {
    val client = Client(System.getenv("SDK_URL"), "secret")
    val options = RequestOptions(mapOf("X-Call" to "yes"))
    val item = client.widgets.get("a b+c/d", "true", options)
    check(item.id == "w+1" && item.source == "API")
    check(item.kind.value == "new-value" && item.shape.asCircle().radius == 2.0)
    check(runCatching { client.widgets.get("malformed", "true") }.exceptionOrNull() is ValidationException)
    check(runCatching { client.widgets.get("timeout", "true", RequestOptions(emptyMap(), 1000, 1)) }
        .exceptionOrNull() is java.net.http.HttpTimeoutException)
    val pages = mutableListOf<ListWidgetsResponse>()
    client.widgets.listPages(limit = 2, tags = listOf("a", "b")) { pages.add(it) }
    check(pages.size == 2 && !pages.last().hasMore)
    check(runCatching { client.widgets.listPages(limit = 3, tags = listOf("a", "b")) { true } }
        .exceptionOrNull() is ValidationException)

    val retry = WidgetInput("retry")
    check((runCatching { client.widgets.create(retry) }.exceptionOrNull() as ApiException).status() == 503)
    val keyed = RequestOptions(mapOf("Idempotency-Key" to "order-1"))
    check(client.widgets.create(retry, keyed).id == "w+1")
    val error = runCatching { client.widgets.create(WidgetInput("bad")) }.exceptionOrNull() as ApiException
    check(error.status() == 422 && error.headers().firstValue("X-Request-ID").get() == "request")
    check(error.detail(CreateWidgetError422::class.java).fields?.get("name") == "invalid")

    val events = mutableListOf<ServerEvent<Event>>()
    client.widgets.events.stream("42") { events.add(it) }
    val event = events.single()
    check(event.id() == "42" && event.event() == "update" && event.retryMs() == 200L)
    check(event.data().type == "café")
    val upload = UploadFileRequest("file\u0000data".toByteArray())
    val lines = mutableListOf<Event>()
    client.files.upload(upload) { lines.add(it) }
    check(lines.map { it.type } == listOf("one", "two"))
    check(client.files.uploadDownload(upload).contentEquals("binary\u0000data".toByteArray()))
}
