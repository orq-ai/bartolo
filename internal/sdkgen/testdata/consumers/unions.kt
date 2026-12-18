import unions.sdk.kotlin.*
import unions.sdk.kotlin.models.*

suspend fun main() {
    val client = Client(System.getenv("SDK_URL"))
    val request = Message(
        Pet.ofDog(Dog("dog", "Spot")),
        listOf(Scalar.ofString("seven"), Scalar.ofInteger(7), Scalar.ofBoolean(false)),
        Units.ofHours(Hours(HoursUnit.HOUR, 2)), ByName.ofDog(Dog("Dog", "Scout")),
        Detail.ofScore(Score(42)), Tool.ofProviderTool(ProviderTool("openai:web_search")), "red"
    )
    val result = client.messages.echo(request)
    check(result.pet.isCat() && result.pet.asCat().tag == "kitten")
    val friends = result.pet.asCat().friends!!
    check(result.color == "#ff0000" && friends[0].asDog().name == "Jo")
    check(!friends[1].isCat() && !friends[1].isDog() && friends[1].value.path("future").asBoolean())
    check(!result.pet.isDog() && result.implicit.asDog().name == "Scout")
    check(result.values[0].asString() == "seven")
    check(result.values[1].asInteger() == 7L && !result.values[2].asBoolean())
    check(result.units.asHours().amount == 2L && result.detail.asScore().points == 42L)
    check(result.tool.asProviderTool().kind == "openai:web_search")
    val future = client.messages.future()
    check(!future.isCat() && !future.isDog() && future.value.path("future").asBoolean())
    check(runCatching { Pet.ofDog(Dog("cat", "Spot")) }.exceptionOrNull() is ValidationException)
}
