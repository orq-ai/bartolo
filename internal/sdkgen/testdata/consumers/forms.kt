import forms.sdk.kotlin.*
import forms.sdk.kotlin.models.Input

suspend fun main() {
    val client = Client(System.getenv("SDK_URL"), "optional")
    val valid = Input(emptyMap(), listOf("abc"))
    for (attempts in listOf(1L, 3L, 8L)) {
        check(runCatching { client.forms.submit(valid, attempts) }.exceptionOrNull() is ValidationException)
    }
    check(runCatching { client.forms.submit(Input(emptyMap(), listOf("123")), 4) }.exceptionOrNull() is ValidationException)
    client.forms.submit(valid, 4)
}
