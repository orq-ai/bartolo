---
title: "Kotlin SDK"
description: "Generate a Kotlin/JVM client with data classes, named parameters, and suspending methods. Maven builds the Kotlin and Java sources together."
group: "SDK guides"
order: 27
label: "Kotlin"
---

## Generate the JVM package

Use [Bartolo v0.31.0 or newer](/docs/sdks/#check-your-version), [openapi.yaml](/openapi.yaml), JDK 17, and Maven 3.9 or newer. Maven downloads the Kotlin compiler and coroutines dependencies.

```sh
bartolo sdk generate openapi.yaml --language kotlin \
  --package shelf-sdk-kotlin --namespace shelf.sdk.kotlin
cd sdk/kotlin
```

The package includes the JVM transport. You can build it independently of the [Java SDK](/docs/java/). The default Maven coordinates for a Shelf project are `shelf.sdk.kotlin:shelf-sdk-kotlin:0.1.0`. This target uses the JDK HTTP client and runs on the JVM. It does not target Kotlin Multiplatform or Android.

## Make a suspended call

Start the [local API](/docs/quickstart/#make-a-local-request). For a quick trial, save this as `src/main/kotlin/Read.kt` in the generated project.

```kotlin
import shelf.sdk.kotlin.Client
import shelf.sdk.kotlin.ClientOptions
import shelf.sdk.kotlin.models.CreateBookRequest

suspend fun main() {
    val client = Client(ClientOptions().timeoutMs(5000))
    val book = client.books.get(id = "42")
    println(book.title)

    val created = client.books.create(CreateBookRequest(title = "Dune"))
    println(created.id)
    client.books.list(limit = 2).forEach { println(it.title) }
}
```

Build and run it on macOS or Linux. The first line is `The Left Hand of Darkness`.

```sh
mvn -q package dependency:build-classpath -Dmdep.outputFile=cp.txt
java -cp "target/classes:$(cat cp.txt)" ReadKt
```

Before publishing the library, move the demo into your application and run `mvn clean install`. This keeps `ReadKt` out of the JAR.

## Configure requests

Use `ClientOptions` for the base URL, headers, named credentials, timeout, retries, or a JDK `HttpClient`. Pass `options = RequestOptions(...)` to customize a single call. The suspend functions run blocking HTTP work on the coroutines IO dispatcher. Return `false` from a page or event callback to stop.

Models live under `.models`. Optional constructor arguments default to `null` and are omitted when encoded. For [unions](/docs/unions/), use factories such as `Pet.ofDog(dog)`. Inspect `isDog()` before calling `asDog()`. The raw JSON is available through `value`.

## Handle changes

Catch `ApiException` for HTTP errors and `ValidationException` for schema failures. Let coroutine cancellation propagate. Keep your application extensions in separate files. Configure `sdk.languages.kotlin` in [the project file](/docs/configuration/#sdk-options) and keep the Maven artifact and namespace distinct from any Java client you publish.
