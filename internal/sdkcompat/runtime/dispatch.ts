import type { HookContext } from "../hooks/types.js";
import type { APICall } from "../types/async.js";
import { ERR, OK, type Result } from "../types/fp.js";
import {
  APIError,
  ConnectionError,
  InvalidRequestError,
  RequestAbortedError,
  RequestTimeoutError,
  ResponseValidationError,
  SDKValidationError,
} from "../models/errors/index.js";
import { bytesToBlob, getContentTypeFromFileName, readableStreamToArrayBuffer } from "./files.js";
import { SDK_METADATA } from "./config.js";
import { env } from "./env.js";
import { EventStream } from "./event-streams.js";
import { retry } from "./retries.js";
import type { ClientSDK, RequestOptions } from "./sdks.js";

interface Operation {
  method: string;
  path: string;
  id: string;
  timeout: number;
  userAgent?: string;
  content?: string;
  formJSON?: string[];
  required?: boolean;
  public?: boolean;
  pathParams?: string[];
  query?: string[];
  headers?: string[];
  aliases?: Record<string, string>;
  accept: string;
}

type Fields = Record<string, unknown>;
type Parser = { parse(value: unknown): unknown };
type Reply = { status: number } & (
  | { kind: "empty" }
  | {
      kind: "json" | "stream" | "events" | "raw" | "text" | "headers" | "error";
      media: string;
      parse: Parser;
      sentinel: string;
    }
);

async function multipart(input: Fields, json: string[] = []) {
  const data = new FormData();
  for (const [k, value] of Object.entries(input)) {
    if (value == null) continue;
    if (json.includes(k)) {
      data.append(k, JSON.stringify(value));
    } else if (value instanceof Blob) {
      data.append(k, value);
    } else if (typeof value === "object" && "fileName" in value && "content" in value) {
      const file = value as {
        fileName: string;
        content: Blob | ArrayBuffer | Uint8Array | ReadableStream<Uint8Array>;
      };
      const content =
        file.content instanceof ReadableStream
          ? await readableStreamToArrayBuffer(file.content)
          : file.content;
      const mime = getContentTypeFromFileName(file.fileName) ?? "application/octet-stream";
      data.append(k, bytesToBlob(content, mime), file.fileName);
    } else data.append(k, String(value));
  }
  return data;
}

type Options = RequestOptions & { acceptHeaderOverride?: string };
async function build(client: ClientSDK, op: Operation, parsed: unknown, bodyKey: string, opts: Options) {
  const { acceptHeaderOverride, timeoutMs, retries, retryCodes, serverURL, fetchOptions, ...init } = opts;
  const fields = (parsed ?? {}) as Fields;
  const base = (serverURL ?? client._baseURL)?.toString();
  if (!base) throw new Error("Missing server URL");
  let path = op.path;
  for (const name of op.pathParams ?? []) {
    const value = fields[op.aliases?.[name] ?? name];
    if (value == null) throw new Error("Missing path parameter " + name);
    path = path.replaceAll("{" + name + "}", encodeURIComponent(String(value)));
  }
  const url = new URL(base.replace(/\/$/, "") + path);
  for (const name of op.query ?? []) {
    const value = fields[op.aliases?.[name] ?? name];
    if (value == null) continue;
    for (const item of Array.isArray(value) ? value : [value]) {
      if (item !== null && typeof item === "object") {
        for (const [key, val] of Object.entries(item)) url.searchParams.append(key, String(val));
      } else url.searchParams.append(name, String(item));
    }
  }
  // Match the Node client's default header set, including the empty
  // cookie field visible to custom fetchers. Explicit headers win below.
  const headers = new Headers({ Accept: acceptHeaderOverride ?? op.accept, Cookie: "" });
  for (const name of op.headers ?? [])
    if (fields[op.aliases?.[name] ?? name] !== undefined)
      headers.set(name, String(fields[op.aliases?.[name] ?? name]));
  const agent = client._options.userAgent ?? op.userAgent ?? SDK_METADATA.userAgent;
  if (agent) headers.set("User-Agent", agent);
  if (!op.public) {
    const source = client._options.apiKey ?? env().ORQ_API_KEY;
    const token = typeof source === "function" ? await source() : source;
    if (token) headers.set("Authorization", "Bearer " + token);
  }
  const value = bodyKey ? fields[bodyKey] : parsed;
  let body: BodyInit | undefined;
  if (op.content === "multipart/form-data") body = await multipart((value ?? {}) as Fields, op.formJSON);
  else if (op.content) {
    headers.set("Content-Type", op.content);
    body = JSON.stringify(value);
  }
  for (const extra of [fetchOptions?.headers, init.headers]) {
    new Headers(extra).forEach((value, name) => headers.set(name, value));
  }
  const timeout = timeoutMs ?? client._options.timeoutMs ?? op.timeout;
  const signal =
    init.signal ?? fetchOptions?.signal ?? (timeout > 0 ? AbortSignal.timeout(timeout) : undefined);
  const context: HookContext = {
    options: client._options,
    operationID: op.id,
    baseURL: base,
    oAuth2Scopes: null,
    securitySource: client._options.apiKey,
    timeoutMs: timeout,
    retryConfig: retries ?? client._options.retryConfig ?? { strategy: "none" },
    resolvedSecurity: op.public ? null : { headers: { authorization: headers.get("authorization") ?? "" } },
  };
  const input = client._options.hooks.beforeCreateRequest(context, {
    url,
    options: { ...fetchOptions, ...init, method: op.method, headers, body, signal },
  });
  const request = await client._options.hooks.beforeRequest(context, new Request(input.url, input.options));
  return { request, context };
}

async function decode(response: Response, request: Request, replies: Reply[]) {
  const media = response.headers.get("content-type")?.split(";")[0]?.trim().toLowerCase();
  const reply = replies.find(
    (r) =>
      r.status === response.status &&
      (r.kind === "empty" ||
        r.media === media ||
        (r.media === "application/json" && media?.endsWith("+json"))),
  );
  if (reply?.kind === "empty") return OK(undefined);
  const meta = { response, request, body: "" };
  try {
    if (reply?.kind === "stream" && response.body) {
      return OK(EventStream.decode(response.body, reply.parse, reply.sentinel || "[DONE]"));
    }
    if (reply?.kind === "events" || reply?.kind === "raw") return OK(reply.parse.parse(response.body));
    meta.body = await response.text();
    if (!reply) {
      if (response.ok) throw new Error("Unexpected response status or media type");
      const message = "API error occurred: Status " + response.status + ". Body: " + meta.body;
      return ERR(new APIError(message, meta));
    }
    if (reply.kind === "text") return OK(meta.body);
    const value = JSON.parse(meta.body);
    if (reply.kind === "error") {
      return ERR(reply.parse.parse({ ...value, request$: request, response$: response, body$: meta.body }));
    }
    if (reply.kind === "headers") {
      const headers = Object.fromEntries([...response.headers].map(([key, val]) => [key, [val]]));
      return OK(reply.parse.parse({ Headers: headers, Result: value }));
    }
    return OK(reply.parse.parse(value));
  } catch (cause) {
    return ERR(
      new ResponseValidationError("Response validation failed", {
        ...meta,
        cause,
        rawMessage: String(cause),
        rawValue: meta.body,
      }),
    );
  }
}

export async function dispatch<T, E>(
  client: ClientSDK,
  op: Operation,
  input: unknown,
  schema: Parser | undefined,
  bodyKey: string,
  replies: Reply[],
  options: Options = {},
): Promise<[Result<T, E>, APICall]> {
  let parsed: unknown;
  try {
    parsed = schema ? schema.parse(input) : input;
  } catch (error) {
    return [
      ERR(new SDKValidationError("Input validation failed", error, input) as E),
      { status: "invalid" },
    ];
  }
  let request: Request, context: HookContext;
  try {
    ({ request, context } = await build(client, op, parsed, bodyKey, options));
  } catch (cause) {
    return [ERR(new InvalidRequestError("Invalid request", { cause }) as E), { status: "invalid" }];
  }
  const config = options.retries ?? client._options.retryConfig ?? { strategy: "none" };
  const statuses = options.retryCodes ?? ["429", "500", "502", "503", "504"];
  try {
    let response = await retry(
      () => client._options.httpClient!.request(config.strategy === "none" ? request : request.clone()),
      config,
      statuses,
      request.signal,
    );
    const hooks = client._options.hooks;
    if (response.ok) response = await hooks.afterSuccess(context, response);
    else {
      const handled = await hooks.afterError(context, response, undefined);
      if (handled.error) throw handled.error;
      response = handled.response ?? response;
    }
    const value = await decode(response, request, replies);
    return [value as Result<T, E>, { status: "complete", request, response }];
  } catch (cause) {
    const name = cause instanceof Error ? cause.name : request.signal.reason?.name;
    const ErrorType =
      name === "TimeoutError"
        ? RequestTimeoutError
        : name === "AbortError" || request.signal.aborted
          ? RequestAbortedError
          : ConnectionError;
    return [ERR(new ErrorType(String(cause), { cause }) as E), { status: "request-error", request }];
  }
}
