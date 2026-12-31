---
title: "Generate an MCP server"
description: "Expose API operations as Model Context Protocol tools. Run the server as a CLI subcommand or build a dedicated executable."
group: "Generators"
order: 11
label: "MCP server"
---

## Choose a server

The [quickstart](/docs/quickstart/) creates a combined binary. Run `./shelf mcp` to serve over standard input and output (stdio). Run `./shelf mcp list` to inspect tools without opening a session.

For a **standalone server**, start in a new directory with the [Shelf schema](/openapi.yaml).

```sh
bartolo init shelf --targets mcp
bartolo generate openapi.yaml
go build -o shelf ./cmd/shelf
./shelf mcp list
```

Running `./shelf` without arguments now starts the stdio server. The inspection subcommand remains available.

## Connect over stdio

Start the [local API](/docs/quickstart/#make-a-local-request) for the example. Give your MCP client the absolute path to the combined binary. Replace the example path with the path on your machine.

```json
{
  "mcpServers": {
    "shelf": {
      "command": "/absolute/path/to/shelf",
      "args": ["mcp"]
    }
  }
}
```

For a standalone server you can omit `args`. Ask the client to call `books_get` with `{"id":"42"}`. Bartolo validates the tool input before calling the API and returns the book as structured content.

## Limit available tools

```sh
./shelf mcp list --read-only
./shelf mcp list --tools books_get,books_list
./shelf mcp --groups books --read-only
```

`--tools` takes exact tool names. `--groups` selects command groups. `--read-only` selects tools with a read-only hint. The flags combine and work for both serving and listing tools. Shelf’s create operation drops out of the read-only list.

> Tool selection controls discovery. The API credential determines which actions the upstream API permits.

For a permanent filter, use [commands.mcp](/docs/filtering/#choose-mcp-tools) or `x-bartolo-mcp-ignore`. The generator omits operations it cannot represent as tools, including unsupported upload shapes. Always inspect the generated list.

## Code mode for large APIs

Choose a default in the `mcp` block of `.bartolo.json`. Run `bartolo generate openapi.yaml` and rebuild after changing it.

| Mode | Default tool list | HTTP endpoints |
| --- | --- | --- |
| `normal` | Individual tools | Primary path |
| `code` | `search` and `execute` | Primary path |
| `both` | Individual tools over stdio and in `mcp list` | Primary path for individual tools and a separate path for `search` and `execute` |

Use `both` when some clients already run code locally and others benefit from server-side execution. Give each client one URL. This configuration serves normal tools at `/mcp` and code mode at `/mcp/code`.

```json
{
  "mcp": {
    "mode": "both",
    "title": "Shelf",
    "description": "Search the library and manage books.",
    "setup_page": true,
    "server_card": {
      "name": "example.library/shelf",
      "endpoint": "/mcp",
      "public_url": "https://library.example/mcp"
    }
  }
}
```

Both paths share HTTP authentication, origin checks, middleware, resources and operation filters. Forward both paths and their `/server-card` routes at the proxy. The paths must be distinct, literal paths without a trailing slash. Override the second path with `mcp.code_mode_endpoint` or `--code-mode-endpoint /compact`. A custom path is relative to the public origin. Without a card, the primary path is `/mcp`.

With `setup_page` enabled, a browser GET that accepts HTML shows that endpoint's connection URL and a copyable `mcpServers` entry. Set `server_card.public_url` to the canonical primary URL behind a proxy. Without it, the page uses the request host. Authenticated requests, event streams and JSON requests stay on the MCP transport.

`code` and `both` include the JavaScript runtime. To keep normal tools by default and choose at launch, set `"code_mode": true`. Use `--mode normal`, `--mode code` or `--mode both --http 127.0.0.1:8484`. The existing `--code-mode` flag means `--mode code`. Inspect the two manifests with `mcp list --mode normal` and `mcp list --mode code`.

```sh
bartolo generate openapi.yaml
go build -o shelf ./cmd/shelf
./shelf mcp list --code-mode
./shelf mcp --code-mode --read-only
```

1. Call `search` with `{}` to list groups. Pass `{"query":"books"}` to find operations. Continue with `offset` set to the returned `next_offset`.
2. Call `search` with `{"name":"books_list"}` to see the argument schema and side effects.
3. Give `execute` an async JavaScript function body. Only the returned JSON value goes back to the model, under `result`.

```json
{
  "code": "const page = await call('books_list', {limit: 5}); return page.result.map(book => book.title)"
}
```

The same flag works over HTTP. Each script starts in a fresh interpreter with no filesystem, network API or module loader. The only host function, `call(name, arguments)`, runs one operation at a time using the request's credentials and normal schema validation. Filters apply to the underlying operation names. `WrapAll` runs on the outer tool and each nested operation. MCP receiving middleware sees the outer request only. With `KeepTools`, hidden operations are available only when the server also enables `DiscoverTools`.

Use `--read-only` to exclude writes. Otherwise list each approved operation name once in `write_operations`, for example `["books_create"]`. The server rejects duplicate names before starting the script. Review every action, including loop iterations. A script can run the same write more than once, and earlier writes persist after errors or timeouts. The API still checks permissions.

Each execution has a 15-second deadline including API calls, eight calls, a 16 KiB source limit, a 16 MiB interpreter heap budget and a 256 KiB limit per JSON argument object, operation result and returned value. At most four scripts run concurrently per server. The interpreter runs in the server process. Use process-level resource limits and isolation for untrusted tenants.

## Serve Agent Skills

An Agent Skill is a directory with instructions in a `SKILL.md` and any files they refer to. The server offers skills to MCP clients that support the Skills extension (`io.modelcontextprotocol/skills`). Clients find them with `skills/list` and `skills/get`, then read each file as a `skill://` resource.

Put each skill in its own directory. This project has two.

```text
.agents/skills/
  find-books/
    SKILL.md
    references/criteria.md
  weed-catalog/
    SKILL.md
```

Start each `SKILL.md` with YAML frontmatter. This is `find-books/SKILL.md`.

```md
---
name: find-books
description: Find books in the library. Use when asked for a title or a recommendation.
---

List books with `books_list`. Rank them with [the criteria](references/criteria.md).
To remove a book, follow the `weed-catalog` [skill](../weed-catalog/SKILL.md).
```

Set the directory in the `mcp` block of `.bartolo.json`.

```json
{
  "mcp": {
    "skills": { "dir": ".agents/skills" }
  }
}
```

```sh
bartolo generate openapi.yaml
go build -o shelf ./cmd/shelf
./shelf mcp list --skills
```

If the project already depends on go-sdk `v1.9.1`, the build needs one more step. See [Upgrading Bartolo in a generated project](https://github.com/orq-ai/bartolo#upgrading-bartolo-in-a-generated-project).

`bartolo generate` validates the skills before it writes anything, so an invalid skill leaves the project unchanged. It then copies the skill files to `cli/generated/_skills` and embeds them in the binary. Edit the source directory, not the copy, and generate again after each change. The copy does not keep executable bits.

When skills are configured, `bartolo generate` also writes `cli/generated/.gitignore`, which keeps everything under `_skills` out of reach of ignore patterns such as `*.so`, so you can commit the whole copy. The source directory still follows your project's ignore rules. The scaffolded `.gitignore` excludes `*.exe`, `*.exe~`, `*.dll`, `*.so`, `*.dylib`, `*.test` and `*.out` in every directory. If you do not commit `cli/generated` and regenerate in CI, an ignored source file is missing from a clean clone, and the CI build serves the skill without it.

`mcp list` prints the tools only. `mcp list --skills` prints a JSON array with one object per skill, or `[]` when the server has no skills. `files` counts every file in the skill, including `SKILL.md`. The `--tools`, `--groups` and `--read-only` filters do not apply to skills.

```json
[
  {
    "name": "find-books",
    "description": "Find books in the library. Use when asked for a title or a recommendation.",
    "uri": "skill://shelf/find-books/SKILL.md",
    "files": 2
  }
]
```

### Fetch skills from another repository

If the skills live in another git repository, add it as `source`. Replace the example values with your repository, a tag, branch or commit SHA, and the directory in the repository that holds the skills.

```json
{
  "mcp": {
    "skills": {
      "dir": ".agents/skills",
      "source": {
        "repo": "https://github.com/acme/agent-skills",
        "ref": "v1.4.0",
        "path": "skills"
      }
    }
  }
}
```

Fetch the skills, then regenerate.

```sh
bartolo skills fetch
bartolo sync
```

In a project that has not been generated yet, run `bartolo generate openapi.yaml` instead of `bartolo sync`.

`skills fetch` replaces everything in `dir` with the files from `path`, and records the commit in `.bartolo-lock.json` in the same directory. If the directory already holds your own skills, the command stops. Move them elsewhere, or pass `--force` to replace them.

Commit the fetched directory with its `.bartolo-lock.json`, and `cli/generated/_skills`. A clone then builds and regenerates without access to the other repository.

To update, change `ref` in `.bartolo.json` and run the same two commands. If `ref` is a branch, running them again takes its latest commit. Change fetched skills in their own repository: after a local edit, the next fetch stops unless you pass `--force`, which discards the edit.

`bartolo generate` and `bartolo sync` never contact the repository. They print a warning if the lock is missing or `source` differs from it. They cannot tell whether a branch has moved.

The fetched directory must contain regular files only. A symbolic link or a submodule anywhere in it is an error. Files stored with Git LFS arrive as their pointer files, not their contents.

### Skill URIs

Each file is served as `skill://<server-name>/<skill-path>/<file>`. The skill path is the path of the skill directory inside the configured directory. `<server-name>` comes from the name the server advertises, which is the app name (`shelf` here). It is lowercased, each run of characters other than `a-z`, `0-9`, `.`, `_` and `-` becomes one `-`, and `.`, `_` and `-` are removed from both ends. If you rename the server, for example when you rename the brand, every skill URI changes.

Within a skill, write relative links from the directory that holds the `SKILL.md`. The extension resolves them against that directory, so `references/criteria.md` above becomes `skill://shelf/find-books/references/criteria.md`. All skills of a server share the `skill://shelf/` prefix, so a link between skills also resolves under standard URL rules. `../weed-catalog/SKILL.md` in `find-books/SKILL.md` becomes `skill://shelf/weed-catalog/SKILL.md`, which the server serves.

### Skill rules

`bartolo generate` and the server at startup both check these rules. An error names the problem skill, file or folder.

- A `SKILL.md` starts with YAML frontmatter, without a byte order mark. The frontmatter needs a `name` and a `description` of at most 1,024 characters. The YAML parser rejects nested alias expansion with `document contains excessive aliasing`.
- The `name` must equal the name of the directory that holds the `SKILL.md`. It takes up to 64 lowercase letters, numbers and single hyphens.
- Names must be unique, even for skills in different parent directories.
- Skills can sit in parent directories and inside other skills. The files of a nested skill also belong to the skill around it and count towards its limits.
- Each skill can have up to 512 files and 16 MiB in total.
- A skill must live in its own directory, so a `SKILL.md` directly in the configured directory is an error. A file name that differs from `SKILL.md` only in letter case, such as `skill.md` or `Skill.md`, is an error in every directory, inside a skill too.
- Files and directories whose name starts with a dot are never served. Files outside every skill, such as a README next to the skill directories, are ignored, including a symbolic link to a file.
- A symbolic link inside a skill is an error. Outside every skill, a symbolic link that resolves to a directory is an error too.
- The server name needs at least one letter `a-z` or digit. Otherwise startup fails, for example with `skills: server name "--" has no letter a-z or digit to use in skill:// URIs`.

A resource registered with `mcpserver.AddResource` under the path of a served skill is rejected at startup, because the skill's file list would not include it.

`bartolo generate` also applies the Go module zip rules to the copied files, because `go install` and `go:embed` would leave some of them out or fail on them. It rejects:

- a `go.mod` inside a skill, in any letter case
- two names that differ only by case
- names that Go cannot embed, such as `a:b.md`
- files that Go treats as vendored. A file in a subdirectory of a `vendor` directory is rejected. A file directly in a `vendor` directory inside a skill is accepted if the `go` line in your `go.mod` is 1.24 or later, and rejected for earlier versions.

If a skill contains `.go` files, keep the source under a directory that starts with a dot or an underscore, such as `.agents/skills`. Otherwise `go mod tidy` and `go vet ./...` treat those files as part of your project.

A server can offer skills without any tools, but code mode needs at least one. Without tools, `"mode": "code"` (or `--mode code`, or `--code-mode`) makes both `mcp list` and the server fail with `no operations available for code mode`. With `"mode": "both"`, `mcp list` and stdio work, and only `--http` fails with that error.

### Access and memory

With `--http-auth bearer` or `oauth`, a skill request with a missing or invalid token is rejected. With `--http-auth forward`, the server only checks that the request has a non-empty bearer value. The upstream API validates it on tool calls, and skill requests never reach that API. Anyone who sends such a value can list and read every skill file, so treat skills on this server as public unless a `ForwardOAuth` handler or an `mcpserver.HTTPMiddleware` validates the caller.

The server reads all skill files into memory at startup. The limits of 512 files and 16 MiB apply to each skill. There is no limit on the total across skills.

### Add skills from Go

Use `skills.Add` from `github.com/orq-ai/bartolo/mcpserver/skills` in `cli/custom` when your project embeds or transforms skills itself. It accepts any `fs.FS` with one directory per skill at its root. This `cli/custom/register.go` serves the skills in `cli/custom/skills`.

```go
package custom

import (
    "embed"
    "io/fs"

    "github.com/orq-ai/bartolo/mcpserver"
    "github.com/orq-ai/bartolo/mcpserver/skills"
    "github.com/spf13/cobra"
)

//go:embed all:skills
var skillFiles embed.FS

func Register(root *cobra.Command) {
    dir, err := fs.Sub(skillFiles, "skills")
    if err != nil {
        panic(err)
    }
    mcpserver.Use(skills.Add(dir))
}
```

These skills are added to the ones from `.bartolo.json`. You can call `skills.Add` more than once. A name that occurs in two sets is an error. A skill nested in a skill from another set is also an error: `skill "x": nested with skill "y" from another skills.Add call`. The server reads and checks the files once at startup. To check them in a Go test, call `skills.Validate(dir)`. It runs the startup checks on that one file system, returns the first problem, and also rejects a file system without any skills.

## Run over HTTP

Use stateless Streamable HTTP when a client connects over the network. Start with a loopback listener for local development.

```sh
./shelf mcp --http 127.0.0.1:8484 --read-only
```

Point your MCP client at `http://127.0.0.1:8484/mcp`. With the [local API](/docs/quickstart/#make-a-local-request) running, you can also check readiness and call `books_get` from a second terminal.

```sh
curl -fsS http://127.0.0.1:8484/readyz
curl -fsS http://127.0.0.1:8484/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{
    "jsonrpc": "2.0",
    "id": 1,
    "method": "tools/call",
    "params": { "name": "books_get", "arguments": { "id": "42" } }
  }'
```

The readiness endpoint returns `ok`. The response to `tools/call` includes the title `The Left Hand of Darkness` in `result.structuredContent`.

## Authenticate HTTP clients

Before exposing the server, choose how it authenticates inbound calls with `--http-auth`.

| Mode | Behavior |
| --- | --- |
| `none` | Default on loopback. Keep this local. |
| `bearer` | Checks a static token from `SHELF_MCP_TOKEN` for this project. |
| `oauth` | Validates inbound JWTs. Set the issuer and audience with `--http-oauth-issuer` and `--http-oauth-audience`. |
| `forward` | Passes the caller’s bearer credential through to the upstream API. Use only if that API issued the credential for this purpose. |

With `bearer` or `oauth`, the upstream API receives the server’s own credentials. Use `--http-allowed-origins` to list trusted browser origins when the client and server run on different origins.

## Tune the tool catalog

Use the [MCP configuration fields](/docs/configuration/#mcp-options) to set the server title, metadata, advertised protocols, or tool list cache lifetime. Register [custom MCP tools and patches](/docs/custom-code/#modify-an-mcp-tool) in Go when annotations are insufficient.
