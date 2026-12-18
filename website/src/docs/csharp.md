---
title: "C# SDK"
description: "Build a .NET Standard 2.1 library with asynchronous C# methods, typed models, and a NuGet package."
group: "SDK guides"
order: 28
label: "C#"
---

## Generate a .NET library

Start with [openapi.yaml](/openapi.yaml) and [Bartolo v0.31.0 or newer](/docs/sdks/#check-your-version). The commands below use the .NET 10 SDK. The generated library targets .NET Standard 2.1 and uses Newtonsoft.Json.

```sh
bartolo sdk generate openapi.yaml --language csharp \
  --package Shelf.Sdk --namespace ShelfSdk
dotnet pack sdk/csharp/Sdk.csproj -c Release -o packages
```

`Shelf.Sdk` is the NuGet package ID. `ShelfSdk` is the C# namespace. To use the client in a Unity project, generate the [Unity package](/docs/unity/) instead.

## Call Shelf from a console app

Start the [local API](/docs/quickstart/#make-a-local-request) in another terminal. In the directory containing `openapi.yaml`, create a consumer beside the generated library.

```sh
dotnet new console -n Reader
dotnet add Reader/Reader.csproj reference sdk/csharp/Sdk.csproj
```

Replace `Reader/Program.cs` with the following code.

```csharp
using ShelfSdk;

using var client = new Client(new ClientOptions { TimeoutMs = 5000 });
using var deadline = new CancellationTokenSource(TimeSpan.FromSeconds(10));
var book = await client.Books.GetAsync("42", cancellationToken: deadline.Token);
Console.WriteLine(book.Title);

var created = await client.Books.CreateAsync(new CreateBookRequest { Title = "Dune" });
Console.WriteLine(created.Id);
var books = await client.Books.ListAsync(limit: 2);
foreach (var item in books) Console.WriteLine(item.Title);
```

Run `dotnet run --project Reader`. The first line is `The Left Hand of Darkness`. The sample uses a local project reference. To distribute the SDK, use the `.nupkg` in `packages/`.

## Tune the HTTP client

Supply `ServerUrl`, `ApiKey`, `Credentials`, `Headers`, `TimeoutMs`, or `Retries` on `ClientOptions`. If you inject an `HttpClient`, you own its lifetime and redirect policy. Pass `RequestOptions` and a cancellation token to override one call. Use `await foreach` on page and stream methods.

Catch `ApiException` to inspect `Status`, `Headers`, `Body`, and `Detail`. Catch `ValidationException` for a schema mismatch. For a [union](/docs/unions/) such as `Pet`, construct a case with `Pet.FromDog(dog)`. Check `pet.IsDog` before calling `pet.AsDog()`.

## Regenerate safely

Set `sdk.languages.csharp` in [the project file](/docs/configuration/#sdk-options). Keep handwritten partial classes outside `Generated/`. Bartolo checks `PackageId` and `RootNamespace` in the existing `Sdk.csproj` and preserves your dependency and publishing settings.
