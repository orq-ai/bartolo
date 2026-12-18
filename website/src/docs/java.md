---
title: "Java SDK"
description: "Generate a Maven project with Java records, Jackson mapping, and a Java 17 HTTP client."
group: "SDK guides"
order: 26
label: "Java"
---

## Build the JAR

Start with [openapi.yaml](/openapi.yaml), [Bartolo v0.31.0 or newer](/docs/sdks/#check-your-version), JDK 17, and Maven 3.9 or newer.

```sh
bartolo sdk generate openapi.yaml --language java \
  --package shelf-sdk --namespace shelf.sdk
cd sdk/java
mvn -q package dependency:build-classpath -Dmdep.outputFile=cp.txt
```

The Maven coordinates are `shelf.sdk:shelf-sdk:0.1.0`. The namespace supplies the group ID and Java package. The package flag sets the artifact ID. To use the client in another Maven project, run `mvn install` and add those coordinates as a dependency.

## Fetch and create a book

Start the [local API](/docs/quickstart/#make-a-local-request). Save this file as `Read.java` in `sdk/java`, beside `pom.xml`.

```java
import shelf.sdk.Client;
import shelf.sdk.ClientOptions;
import shelf.sdk.Models.Book;
import shelf.sdk.Models.CreateBookRequest;

public class Read {
    public static void main(String[] args) throws Exception {
        var client = new Client(new ClientOptions().timeoutMs(5000));
        Book book = client.books().get("42");
        System.out.println(book.title());

        var created = client.books().create(new CreateBookRequest("Dune"));
        System.out.println(created.id());
        for (var item : client.books().list(2L)) {
            System.out.println(item.title());
        }
    }
}
```

Run this command on macOS or Linux. It prints `The Left Hand of Darkness` first.

```sh
java -cp "target/classes:$(cat cp.txt)" Read.java
```

## Work with the client

Models are records nested in `Models`. Use the short constructor for required properties or the full constructor to supply optional fields. For [unions](/docs/unions/), the generated factory validates the discriminator. Check `isDog()` before reading `asDog()`. The original JSON is available through `value()`.

Set `serverUrl`, `apiKey`, `credential`, `header`, `retries`, and `timeoutMs` on `ClientOptions`. Supply a JDK `HttpClient` with `httpClient` to reuse a connection pool. A final `RequestOptions` parameter overrides per-call headers, timeout, and retries.

Catch `ApiException` before `IOException` to inspect `status()`, `headers()`, `body()`, and `detail()`. Propagate `InterruptedException` or restore the interrupted flag. For streams and paginated methods, return `false` from the callback to stop reading.

## Regenerate

Set `sdk.languages.java` in [the project file](/docs/configuration/#sdk-options). Keep custom code outside generated files. Bartolo checks the top-level group and artifact IDs and preserves your `pom.xml` on later runs. For Kotlin data classes and suspend functions, use the [Kotlin target](/docs/kotlin/).
