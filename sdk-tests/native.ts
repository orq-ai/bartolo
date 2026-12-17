// Compiled as a consumer of the generated package, with no request to a real API.
import { APIError, Demo, type ListWidgetsResponse, type WidgetInput } from "./typescript/dist/index.js";
import { FormsClient } from "./forms/dist/index.js";

function ensure(condition: unknown, detail: string): asserts condition {
  if (!condition) throw new Error(detail);
}

let attempts = 0;
let limited = 0;
const widget = { id: "x", kind: "gizmo", shape: { type: "circle", radius: 2 }, from: "wire", future: "ok" };

const client = new Demo({
  serverURL: "https://local.invalid/v1",
  apiKey: async () => "fake",
  fetch: async (target, options) => {
    const url = new URL(String(target));
    const headers = new Headers(options?.headers);
    if (url.pathname === "/v1/widgets/a%2Fb") {
      ensure(
        !headers.has("authorization") && url.searchParams.get("verbose") === "yes",
        "public operation",
      );
      return Response.json(widget);
    }
    ensure(headers.get("authorization") === "Bearer fake", "bearer token");
    if (url.pathname === "/v1/widgets/x/events") {
      ensure(headers.get("accept") === "text/event-stream", "stream accept");
      return new Response('event: message\r\ndata: {"type":"ready"}\r\n\r\ndata: [DONE]\n\ndata: {}\n\n');
    }
    if (url.pathname === "/v1/files") {
      ensure(options?.body instanceof FormData && options.body.get("file") instanceof Blob, "multipart");
      return new Response('{"type":"a"}\n{"type":"b"}');
    }
    ensure(url.pathname === "/v1/widgets", "base path");
    if (options?.method === "POST") {
      const body = JSON.parse(String(options.body));
      ensure(body.webhook_url === "https://local.invalid/" && !("webhookUrl" in body), "body aliases");
      return Response.json(widget, { status: 201 });
    }
    if (url.searchParams.get("limit") === "0")
      return Response.json({ message: "invalid" }, { status: 422 });
    if (url.searchParams.get("limit") === "99") {
      limited++;
      return Response.json({ message: "slow down" }, { status: 429, headers: { "retry-after": "100000" } });
    }
    if (url.searchParams.get("limit") === "1") {
      const last = url.searchParams.get("starting_after") === "x";
      ensure(url.searchParams.get("tags") === "a,b", "page filters");
      return Response.json({ data: [widget], has_more: !last });
    }
    ensure(
      url.searchParams.get("starting_after") === "a+b" && url.searchParams.get("tags") === "a,b",
      "query",
    );
    if (++attempts === 1) return new Response("", { status: 503 });
    return Response.json({ data: [widget], has_more: false });
  },
});

async function run() {
  for (const apiKey of [undefined, "K"]) {
    const forms = new FormsClient({
      serverURL: "https://local.invalid",
      apiKey,
      fetch: async (_, options) => {
        ensure(new Headers(options?.headers).get("X-Key") === (apiKey ?? null), "optional credentials");
        const form = new URLSearchParams(String(options?.body));
        ensure(form.get("meta") === '{"k":"v"}' && form.getAll("list").join(",") === "a,b", "form");
        return new Response(null, { status: 204 });
      },
    });
    await forms.forms.submit({ body: { meta: { k: "v" }, list: ["a", "b"] } });
  }
  const page: ListWidgetsResponse = await client.widgets.list({ startingAfter: "a+b", tags: ["a", "b"] });
  ensure(
    attempts === 2 && page.hasMore === false && page.data[0]?.source === "wire",
    "response aliases and retry",
  );
  ensure(page.data[0]?.future === "ok", "unknown response key");
  const pages = [];
  for await (const item of client.widgets.listPages({ limit: 1, tags: ["a", "b"] })) {
    pages.push(item.hasMore);
    ensure(pages.length <= 2, "looping cursor");
  }
  ensure(pages.join(",") === "true,false", "cursor pagination");
  try {
    await client.widgets.list({ limit: 99 });
    throw new Error("expected rate limit");
  } catch (e) {
    ensure(e instanceof APIError && e.status === 429 && limited === 1, "excessive Retry-After");
  }
  const body: WidgetInput = { name: "demo", webhookUrl: "https://local.invalid/" };
  ensure((await client.widgets.create({ body })).id === "x", "create");
  ensure((await client.widgets.get({ widgetId: "a/b", verbose: "yes" })).kind === "gizmo", "get");
  const events: string[] = [];
  for await (const event of await client.widgets.events.stream({ widgetId: "x" })) events.push(event.type);
  ensure(events.join(",") === "ready", "stream sentinel");
  const upload = await client.files.upload({ body: { file: new Blob(["x"]) } });
  for await (const event of upload) events.push(event.type);
  ensure(events.join(",") === "ready,a,b", "JSON lines");
  try {
    await client.widgets.list({ limit: 0 });
    throw new Error("expected APIError");
  } catch (e) {
    ensure(e instanceof APIError && e.status === 422, "typed error");
  }
}

void run();
