import unions.sdk.*;
import unions.sdk.Models.*;
import java.util.List;

public class Consumer {
    public static void main(String[] args) throws Exception {
        var client = new Client(System.getenv("SDK_URL"), null);
        var request = new Message(Pet.ofDog(new Dog("dog", "Spot")),
            List.of(Scalar.ofString("seven"), Scalar.ofInteger(7L), Scalar.ofBoolean(false)),
            Units.ofHours(new Hours(HoursUnit.HOUR, 2L)), ByName.ofDog(new Dog("Dog", "Scout")),
            Detail.ofScore(new Score(42L)), Tool.ofProviderTool(new ProviderTool("openai:web_search")), "red");
        var result = client.messages().echo(request);
        assert result.pet().isCat() && result.pet().asCat().tag().equals("kitten");
        var friends = result.pet().asCat().friends();
        assert result.color().equals("#ff0000") && friends.get(0).asDog().name().equals("Jo");
        assert !friends.get(1).isCat() && !friends.get(1).isDog() && friends.get(1).value().path("future").asBoolean();
        assert !result.pet().isDog() && result.implicit().asDog().name().equals("Scout");
        assert result.values().get(0).asString().equals("seven");
        assert result.values().get(1).asInteger() == 7 && !result.values().get(2).asBoolean();
        assert result.units().asHours().amount() == 2 && result.detail().asScore().points() == 42;
        assert result.tool().asProviderTool().kind().equals("openai:web_search");
        var future = client.messages().future();
        assert !future.isCat() && !future.isDog() && future.value().path("future").asBoolean();
        try {
            Pet.ofDog(new Dog("cat", "Spot"));
            throw new AssertionError("Mismatched tag accepted");
        } catch (ValidationException expected) {}
    }
}
