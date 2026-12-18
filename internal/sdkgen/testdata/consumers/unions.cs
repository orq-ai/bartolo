using UnionsSdk;

using var client = new Client(Environment.GetEnvironmentVariable("SDK_URL"));
var message = new Message {
    Pet = Pet.FromDog(new Dog { Tag = "dog", Name = "Spot" }),
    Values = new() { Scalar.FromString("seven"), Scalar.FromInteger(7), Scalar.FromBoolean(false) },
    Units = Units.FromHours(new Hours { Unit = HoursUnit.Hour, Amount = 2 }),
    Implicit = ByName.FromDog(new Dog { Tag = "Dog", Name = "Scout" }),
    Detail = Detail.FromScore(new Score { Points = 42 }),
    Color = "red",
    Tool = Tool.FromProviderTool(new ProviderTool { Kind = "openai:web_search" })
};
var result = await client.Messages.EchoAsync(message);
if (!result.Pet.IsCat || result.Pet.IsDog || result.Pet.AsCat().Tag != "kitten" ||
    result.Values[0].AsString() != "seven" || result.Values[1].AsInteger() != 7 || result.Values[2].AsBoolean() ||
    result.Units.AsHours().Amount != 2 || result.Implicit.AsDog().Name != "Scout" ||
    result.Tool.AsProviderTool().Kind != "openai:web_search" ||
    result.Detail.AsScore().Points != 42) throw new Exception("Incorrect union branch");
var friends = result.Pet.AsCat().Friends!;
if (result.Color != "#ff0000" || friends[0].AsDog().Name != "Jo" || friends[1].IsCat ||
    friends[1].IsDog || (bool?)friends[1].Value["future"] != true) throw new Exception("Nested variants");
var future = await client.Messages.FutureAsync();
if (future.IsCat || future.IsDog || (bool?)future.Value["future"] != true) throw new Exception("Lost unknown variant");
try {
    Pet.FromDog(new Dog { Name = "Spot", Tag = "cat" });
    throw new Exception("Mismatched tag accepted");
} catch (ValidationException) {}
