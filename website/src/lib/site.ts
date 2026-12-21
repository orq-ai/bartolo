import { getCollection } from "astro:content";

export const repo = "https://github.com/orq-ai/bartolo";
export const install = "go install github.com/orq-ai/bartolo@latest";
export const infrastructure = [
  { title: "Terraform providers", label: "Terraform", icon: "simple-icons:terraform", path: "terraform", href: "/docs/terraform/" },
  { title: "Kubernetes operators", label: "Kubernetes", icon: "simple-icons:kubernetes", path: "operator", href: "/docs/operator/" },
] as const;
export const generators = [
  { title: "Command-line interfaces", icon: "ph:terminal-window", href: "/docs/cli/" },
  { title: "MCP servers", icon: "simple-icons:modelcontextprotocol", href: "/docs/mcp/" },
  { title: "Client SDKs", icon: "ph:package", href: "/docs/sdks/" },
  ...infrastructure,
];
export const outputs = [
  { label: "CLI", icon: "ph:terminal-window", lang: "sh", path: "cli", category: "Commands", code: "./shelf books get 42" },
  { label: "MCP", icon: "simple-icons:modelcontextprotocol", lang: "json", path: "mcp", category: "Tools", code: '{ "name": "books_get", "arguments": { "id": "42" } }' },
  { label: "Go", icon: "simple-icons:go", lang: "go", path: "go", category: "Module", code: 'book, err := client.Books.Get(ctx, shelf.BooksGetParams{ID: "42"})' },
  { label: "TypeScript", icon: "simple-icons:typescript", lang: "ts", path: "typescript", category: "npm", code: 'const book = await client.books.get({ id: "42" });' },
  { label: "Python", icon: "simple-icons:python", lang: "python", path: "python", category: "Wheel", code: 'book = client.books.get(id="42")' },
  { label: "Rust", icon: "simple-icons:rust", lang: "rust", path: "rust", category: "Crate", code: 'let book = client.books().get(BooksGetParams::new("42")).send().await?;' },
  { label: "Ruby", icon: "simple-icons:ruby", lang: "ruby", path: "ruby", category: "Gem", code: 'book = client.books.get(id: "42")' },
  { label: "PHP", icon: "simple-icons:php", lang: "php", path: "php", category: "Composer", code: '$book = $client->books->get("42");' },
  { label: "Java", icon: "simple-icons:openjdk", lang: "java", path: "java", category: "Maven", code: 'var book = client.books().get("42");' },
  { label: "Kotlin", icon: "simple-icons:kotlin", lang: "kotlin", path: "kotlin", category: "Maven", code: 'val book = client.books.get("42")' },
  { label: "C#", icon: "simple-icons:csharp", lang: "csharp", path: "csharp", category: "NuGet", code: 'var book = await client.Books.GetAsync("42");' },
  { label: "Unity", icon: "simple-icons:unity", lang: "csharp", path: "unity", category: "UPM", code: 'var book = await client.Books.GetAsync("42", cancellationToken: destroyCancellationToken);' },
  { label: "Swift", icon: "simple-icons:swift", lang: "swift", path: "swift", category: "SwiftPM", code: 'let book = try await client.books.get(id: "42")' },
  { label: "Dart", icon: "simple-icons:dart", lang: "dart", path: "dart", category: "Pub", code: 'final book = await client.books.get(id: "42");' },
  { label: "Elixir", icon: "simple-icons:elixir", lang: "elixir", path: "elixir", category: "Mix", code: '{:ok, book} = ShelfSdk.Books.get(client, id: "42")' },
] as const;
const split = Math.ceil(outputs.length / 2);
export const outputRows = [outputs.slice(0, split), outputs.slice(split)];
export const sdkLanguages = outputs.filter(({ path }) => path !== "cli" && path !== "mcp");
export const releases = [
  { version: "v0.32.0", title: "Dart, Elixir, Terraform and Kubernetes" },
  { version: "v0.31.0", title: "Six new SDK targets and discriminated unions" },
  { version: "v0.30.0", title: "Generate Rust crates and Ruby gems" },
  { version: "v0.29.0", title: "Generate Go, TypeScript, and Python SDKs" },
  { version: "v0.28.0", title: "Stream server-sent events in the CLI" },
  { version: "v0.27.1", title: "Clarify how MCP credentials work" },
  { version: "v0.27.0", title: "Save file responses with --output-file" },
];

export function docURL(id: string) {
  return id === "overview" ? "/docs/" : `/docs/${id}/`;
}

export async function allDocs() {
  const pages = await getCollection("docs");
  return pages.sort((a, b) => a.data.order - b.data.order);
}
