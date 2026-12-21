---
title: "Unions and discriminators"
description: "Generate discriminated unions and untagged alternatives from oneOf and anyOf. Select a model by its tag and handle new server variants."
group: "Generators"
order: 13
label: "Unions"
---

## Try the shared example

Download [unions.yaml](/unions.yaml). This is the OpenAPI 3.1 file used by Bartolo’s consumer tests across all 13 SDK targets. In an empty directory, inspect it and generate a client.

```sh
bartolo sdk model unions.yaml
bartolo sdk generate unions.yaml --language typescript --package unions-sdk
```

The example has its own `/echo` and `/future` endpoints. The Shelf sample server only handles books. To see the requests and responses, read the [local test server](https://github.com/orq-ai/bartolo/blob/main/internal/sdkgen/packages_integration_test.go) and [consumer examples](https://github.com/orq-ai/bartolo/tree/main/internal/sdkgen/testdata/consumers).

## Map a tag to a model

`Cat` and `Dog` have the same fields. A decoder cannot distinguish them by looking for `name`. Give each branch a stable tag and declare the mapping on the union.

```yaml
Pet:
  oneOf:
    - $ref: "#/components/schemas/Cat"
    - $ref: "#/components/schemas/Dog"
  discriminator:
    propertyName: pet-kind
    mapping:
      cat: "#/components/schemas/Cat"
      kitten: "#/components/schemas/Cat"
      dog: "#/components/schemas/Dog"
```

Both `cat` and `kitten` select `Cat`. The wire key remains `pet-kind` even though the example uses `x-sdk-name: tag` on each branch. The client sends the original key, including the hyphen.

```json
{ "pet-kind": "kitten", "name": "Spot" }
```

For new APIs, make the tag required on every branch and constrain it to the allowed values with `const` or `enum`. This also helps tools that validate `oneOf` without consulting the discriminator. A discriminator guides decoding. It does not change JSON Schema’s definition of a match.

## Branch selection for oneOf and anyOf

- **Explicit mapping.** Exact tags win. Several tags can select the same branch.
- **Implicit mapping.** For an unmapped reference with a plain string discriminator, use the original component name. In `ByName` the tag is `Dog`, even if the SDK renames the class.
- **Inferred discriminator.** Without a declared discriminator, Bartolo looks for a property required on every branch with a distinct constant on each. In `Units`, `day` selects `Days` and `hour` selects `Hours`.
- **Pattern-based selection.** An unmapped branch can constrain the discriminator with a string pattern. In `Tool`, `lookup` selects the built-in tool and `openai:web_search` selects the provider tool. Use portable patterns and avoid overlapping branches.
- **Untagged alternatives.** Use `oneOf` when exactly one shape should match and `anyOf` when several can match. `Scalar` accepts a string, integer, or boolean. `Detail` distinguishes `Note` from `Score` by required properties.
- **Different constraints on the same type.** The `Color` union accepts a lowercase name like `red` or a hex code like `#ff0000`. Both are ordinary strings in application code. Bartolo keeps both patterns in the model. The Go client uses native strings without pattern validation.

The example also nests `Pet` inside the optional `friends` array on each pet. A known and an unknown tag can appear side by side. For recursive data, always recurse through a field, array, or map. A union that directly lists itself as an alternative would keep decoding the same JSON, so Bartolo rejects it.

If alternatives overlap, the SDK may keep raw JSON, pick a compatible model, or report a validation error. Avoid relying on branch order. Use a discriminator when two object shapes can look identical. Generated clients cover common OpenAPI schemas and do not implement every JSON Schema constraint.

## Read and write a variant

Construct a dog with the tag `dog`. The examples below assume the generated types are imported. For a response called `pet`, check its branch before reading branch-specific properties.

| Target | Construct or pass a dog | Read the result |
| --- | --- | --- |
| [Go](/docs/go/) | `Pet{AsDog: &Dog{Tag: "dog", Name: "Spot"}}` | Check `pet.AsDog != nil` |
| [TypeScript](/docs/typescript/) | `{ tag: "dog", name: "Spot" }` | Narrow on `pet.tag === "dog"` |
| [Python](/docs/python/) | `models.Dog(tag="dog", name="Spot")` | `isinstance(pet, models.Dog)` |
| [Rust](/docs/rust/) | `Pet::Dog(Box::new(Dog::new("dog", "Spot")))` | Match `Pet::Dog(dog)` |
| [Ruby](/docs/ruby/) | `Models::Dog.new(tag: "dog", name: "Spot")` | `pet.is_a?(Models::Dog)` |
| [PHP](/docs/php/) | `Pet::fromDog(new Dog("dog", "Spot"))` | `$pet->isDog()` then `$pet->asDog()` |
| [Java](/docs/java/) | `Pet.ofDog(new Dog("dog", "Spot"))` | `pet.isDog()` then `pet.asDog()` |
| [Kotlin](/docs/kotlin/) | `Pet.ofDog(Dog("dog", "Spot"))` | `pet.isDog()` then `pet.asDog()` |
| [C#](/docs/csharp/) and [Unity](/docs/unity/) | `Pet.FromDog(new Dog { Tag = "dog", Name = "Spot" })` | `pet.IsDog` then `pet.AsDog()` |
| [Swift](/docs/swift/) | `Pet.dog(Dog(tag: "dog", name: "Spot"))` | Match `case .dog(let dog)` |
| [Dart](/docs/dart/) | `Pet.dog(Dog(tag: "dog", name: "Spot"))` | Check `pet is PetDog` and use `pet.value` |
| [Elixir](/docs/elixir/) | `Pet.dog(%Dog{tag: "dog", name: "Spot"})` | Match `%Pet{variant: :dog, value: dog}` |

## Handle a new server tag

The test server returns `{"pet-kind":"ferret","name":"New","future":true}`. The native clients keep the unknown response available without constructing a cat or a dog. Inspect the raw value before deciding whether to display it, store it, or report an unsupported variant.

| Target | Unknown response |
| --- | --- |
| Go | `pet.Raw` as `json.RawMessage` |
| TypeScript | Check `"$unknown" in pet` and read `pet.$value` |
| Python | `models.UnknownVariant` with `pet.root` |
| Rust and Swift | `Pet::Unknown(value)` or `.unknown(let value)` |
| Ruby | A hash with wire keys |
| PHP, Kotlin | `$pet->value` or `pet.value` |
| Java | `pet.value()` |
| C# and Unity | `pet.Value` |
| Dart | Match `PetUnknown` and use `pet.value` |
| Elixir | Match `%Pet{variant: :unknown, value: raw}` |

An unknown response is not a request template. When sending data, choose a declared case with a matching tag. The [compatibility workflow](/docs/migration/) for TypeScript and Python keeps the published contract, which may have different handling of unknown tags and unmapped branches.

## Validate resource inputs

[Terraform and OpenTofu](/docs/terraform/) accept union inputs as JSON strings. Use `jsonencode` with the API's exact field names. In a [Kubernetes resource](/docs/operator/), use the original YAML value. The controller checks the union before calling the API. Both generators reject missing or unsupported discriminator values on writes.

## Check for breaking changes

Run `bartolo sdk diff old.yaml new.yaml --fail-on-breaking` before releasing. Removing or reassigning a tag can break existing consumers. Add an alias first, migrate writers, then retire the old tag in a breaking release. Include a request and response for each branch in your integration tests.
