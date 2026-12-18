// Check new operations attached to published groups and new subtrees.
import { EventStream } from "./typescript/dist/lib/event-streams.js";
import { HTTPClient, Orq } from "./typescript/dist/index.js";
import {
  type DeliveryOptions,
  deliveryOptionsFromJSON,
  deliveryOptionsToJSON,
} from "./typescript/dist/models/components/deliveryoptions.js";
import {
  SDKValidationError,
  ResponseValidationError,
  RequestAbortedError,
  RequestTimeoutError,
  RetrieveAgentRequestError422,
} from "./typescript/dist/models/errors/index.js";
import type { AgentsStatusResponse } from "./typescript/dist/additional/models.js";

async function cancelIdleStream() {
  let cancelled = false;
  const source = new ReadableStream<Uint8Array>({
    cancel() {
      cancelled = true;
    },
  });
  const reader = EventStream.decode(source, { parse: (value) => value }).getReader();
  const waiting = reader.read();
  await Promise.resolve();
  const timer = setTimeout(() => {
    throw new Error("Cancelling a pending SSE read timed out");
  }, 2000);
  await reader.cancel();
  if (!(await waiting).done || !cancelled || source.locked) throw new Error("SSE reader leaked");
  clearTimeout(timer);
}

async function checkCancellation() {
  for (const abort of [true, false]) {
    const controller = new AbortController();
    const httpClient = new HTTPClient({
      fetcher(input, init) {
        const { signal } = new Request(input, init);
        return new Promise<Response>((_, reject) => {
          signal.throwIfAborted();
          signal.addEventListener("abort", () => reject(signal.reason), { once: true });
          if (abort) controller.abort();
        });
      },
    });
    const sdk = new Orq({ serverURL: "https://test.invalid", apiKey: "test", httpClient });
    const timer = setTimeout(() => {
      throw new Error("Uncancelled HTTP request");
    }, 3000);
    try {
      await sdk.deployments.list(undefined, { signal: controller.signal, timeoutMs: abort ? 1500 : 20 });
      throw new Error("Expected cancellation");
    } catch (error) {
      if (!(error instanceof (abort ? RequestAbortedError : RequestTimeoutError))) throw error;
    } finally {
      clearTimeout(timer);
    }
  }
}

async function check() {
  await checkCancellation();
  await cancelIdleStream();
  const paths: string[] = [];
  const calls: Request[] = [];
  const httpClient = new HTTPClient({
    async fetcher(input, init) {
      const request = new Request(input, init);
      const url = new URL(request.url);
      if (request.headers.get("authorization") !== "Bearer test" || url.host !== "test.invalid") {
        throw new Error("Missing credentials, server or parameter");
      }
      if (url.pathname === "/v2/pii/capabilities") {
        return Response.json({ languages: [url.searchParams.get("dry_run") ?? "default"] });
      }
      if (url.pathname === "/v2/agents/demo") {
        if (
          url.searchParams.get("extra_fields") !== "cost,usage" ||
          request.headers.get("x-check") !== "query"
        ) {
          throw new Error("Missing query values or previous request options");
        }
        return Response.json({ detail: "Unsupported fields" }, { status: 422 });
      }
      if (url.pathname === "/v2/deployments/invoke") {
        calls.push(request);
        const body = await request.json();
        const { key, context, delivery_options: options } = body;
        if (
          url.searchParams.get("dry_run") !== (key === "demo" ? "true" : null) ||
          "dry_run" in body ||
          request.headers.get("x-check") !== "evolution" ||
          request.headers.get("x-orq-contact-id") !== "local" ||
          request.headers.has("environment") ||
          context.environments !== "test" ||
          options.client_tag !== "alpha" ||
          options.attemptCount !== 4 ||
          options.mode !== "normal" ||
          options.supported.region_entities.eu.entities[0] !== "email" ||
          options.labels[0] !== "one"
        ) {
          throw new Error("Missing or incorrectly serialized input");
        }
        if (key === "invalid") options.attemptCount = 3;
        return Response.json({
          id: "01ARZ3NDEKTSV4RRFFQ69G5FAV",
          created: "2025-01-01T00:00:00Z",
          object: "chat",
          model: "demo",
          provider: "openai",
          is_final: true,
          telemetry: { trace_id: "t", span_id: "s" },
          choices: [],
          delivery_receipt: options,
        });
      }
      if (url.searchParams.get("filter_string") !== "a+b") throw new Error("Incorrect filter");
      if (url.pathname === "/v2/agents/status" && request.headers.get("x-orq-contact-id") !== "local") {
        throw new Error("New operations must run the application hook");
      }
      if (request.headers.get("accept") === "text/event-stream") {
        if (url.pathname !== "/v2/agents/status") throw new Error("Wrong SSE route");
        return new Response(
          'id: 42\nevent: ready\nretry: 500\ndata: {"is_ready":true}\n\ndata: [DONE]\n\ndata: {}\n\n',
        );
      }
      paths.push(url.pathname);
      return Response.json({ is_ready: true });
    },
  });
  const sdk = new Orq({ serverURL: "https://test.invalid", apiKey: async () => "test", httpClient });
  if (
    (await sdk.pii.capabilities()).languages?.[0] !== "default" ||
    (await sdk.pii.capabilities({ query: { dryRun: false } })).languages?.[0] !== "false"
  ) {
    throw new Error("First optional query parameter changed the original call");
  }
  try {
    await sdk.agents.retrieve("demo", {
      query: { extraFields: ["cost", "usage"] },
      headers: { "x-check": "query" },
    });
    throw new Error("Missing typed error");
  } catch (error) {
    if (!(error instanceof RetrieveAgentRequestError422) || error.data$.detail !== "Unsupported fields")
      throw error;
  }
  const deliveryOptions: DeliveryOptions = {
    clientTag: "alpha",
    attemptCount: 4,
    mode: "normal",
    supported: { regionEntities: { eu: { entities: ["email"] } } },
    labels: ["one"],
  };
  const parsed = deliveryOptionsFromJSON(deliveryOptionsToJSON(deliveryOptions));
  if (!parsed.ok || parsed.value.supported?.regionEntities?.eu.entities?.[0] !== "email") {
    throw new Error("Cannot round-trip a newly bidirectional model");
  }
  // @ts-expect-error The generated enum is closed.
  const unknownMode: DeliveryOptions["mode"] = "slow";
  for (const bad of [
    { clientTag: "x" },
    { clientTag: "testvalue" },
    { clientTag: "123" },
    { attemptCount: 1 },
    { attemptCount: 10 },
    { attemptCount: 3 },
    { mode: unknownMode },
    { labels: [] },
    { labels: ["a", "b", "c"] },
  ]) {
    try {
      await sdk.deployments.invoke({ key: "invalid", deliveryOptions: { ...deliveryOptions, ...bad } });
      throw new Error("Accepted invalid input");
    } catch (error) {
      if (!(error instanceof SDKValidationError)) throw error;
    }
  }
  if (calls.length) throw new Error("Invalid input made a network request");
  const opts = { headers: { "x-check": "evolution", environment: "test", contactId: "local" } };
  const result = await sdk.deployments.invoke(
    { key: "demo", deliveryOptions },
    { ...opts, query: { dryRun: true } },
  );
  if (result?.deliveryReceipt?.clientTag !== "alpha") throw new Error("Response not deserialized");
  try {
    await sdk.deployments.invoke({ key: "invalid", deliveryOptions }, opts);
    throw new Error("Accepted invalid response");
  } catch (error) {
    if (!(error instanceof ResponseValidationError)) throw error;
  }
  if (Number(calls.length) !== 2) throw new Error("Missing network calls");
  const req = { filterString: "a+b" };
  const first: AgentsStatusResponse = await sdk.agents.status(req, opts);
  const events = [];
  for await (const event of await sdk.agents.statusStream(req, opts)) events.push(event);
  if (
    events.length !== 1 ||
    !events[0].data.isReady ||
    events[0].id !== "42" ||
    events[0].event !== "ready" ||
    events[0].retry !== 500
  )
    throw new Error("Invalid SSE envelope");
  if (
    !first.isReady ||
    !(await sdk.agents.responses.status(req)).isReady ||
    !(await sdk.agents.revisions.get(req)).isReady ||
    !(await sdk.history.get(req)).isReady ||
    typeof sdk.agents.list !== "function" ||
    paths.join(",") !==
      "/v2/agents/status,/v2/agents.responses/status,/v2/agents.revisions/get,/v2/history/get"
  ) {
    throw new Error("Unexpected service layout or result");
  }
}

void check();
