using FormsSdk;

using var client = new Client(Environment.GetEnvironmentVariable("SDK_URL"), "optional");
var valid = new Input { Meta = new(), List = new() { "abc" } };
foreach (long attempts in new long[] { 1, 3, 8 }) {
    try {
        await client.Forms.SubmitAsync(valid, attempts);
        throw new Exception("Invalid attempts accepted");
    } catch (ValidationException) {}
}
try {
    await client.Forms.SubmitAsync(new Input { Meta = new(), List = new() { "123" } }, 4);
    throw new Exception("Invalid array member accepted");
} catch (ValidationException) {}
await client.Forms.SubmitAsync(valid, 4);
