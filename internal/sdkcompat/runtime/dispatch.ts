import type { HookContext } from "../hooks/types.js";
import type { APICall } from "../types/async.js";
import { ERR, type Result } from "../types/fp.js";
import { InvalidRequestError, SDKValidationError } from "../models/errors/index.js";
import { bytesToBlob, getContentTypeFromFileName, readableStreamToArrayBuffer } from "./files.js";
import { SDK_METADATA } from "./config.js";
import { env } from "./env.js";
import { EventStream } from "./event-streams.js";
import { resolveGlobalSecurity, extractSecurity } from "./security.js";
import { encodeForm, queryJoin, appendForm } from "./encodings.js";
import { pathToFunc } from "./url.js";
import * as m from "./matchers.js";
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
  query?: { name: string; explode: boolean }[];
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
    } else appendForm(data, k, value);
  }
  return data;
}

type Options = RequestOptions & { acceptHeaderOverride?: string; query?: unknown };
async function build(client: ClientSDK, op: Operation, parsed: unknown, bodyKey: string, opts: Options) {
  const { acceptHeaderOverride, timeoutMs, retries, serverURL, query: _query, ...options } = opts;
  const fields = (parsed ?? {}) as Fields;
  const base = (serverURL ?? client._baseURL)?.toString();
  if (!base) throw new Error("Missing server URL");
  const args = Object.fromEntries(
    (op.pathParams ?? []).map((name) => {
      const value = fields[op.aliases?.[name] ?? name];
      if (value == null) throw new Error("Missing path parameter " + name);
      return [name, String(value)];
    }),
  );
  const path = pathToFunc(op.path, { charEncoding: "percent", rejectDotSegments: true })(args);
  const query = queryJoin(
    ...(op.query ?? []).map(({ name, explode }) =>
      encodeForm(name, fields[op.aliases?.[name] ?? name], { explode, charEncoding: "percent" }),
    ),
  );
  const headers = new Headers({ Accept: acceptHeaderOverride ?? op.accept });
  for (const name of op.headers ?? [])
    if (fields[op.aliases?.[name] ?? name] !== undefined)
      headers.set(name, String(fields[op.aliases?.[name] ?? name]));
  const source = client._options.apiKey ?? env().ORQ_API_KEY;
  const security = op.public ? null : resolveGlobalSecurity({ apiKey: await extractSecurity(source) });
  const value = bodyKey ? fields[bodyKey] : parsed;
  let body: BodyInit | undefined;
  if (op.content === "multipart/form-data") body = await multipart((value ?? {}) as Fields, op.formJSON);
  else if (op.content) {
    headers.set("Content-Type", op.content);
    body = JSON.stringify(value);
  }
  const timeout = timeoutMs ?? client._options.timeoutMs ?? op.timeout;
  const context: HookContext = {
    options: client._options,
    operationID: op.id,
    baseURL: base,
    oAuth2Scopes: null,
    securitySource: client._options.apiKey,
    timeoutMs: timeout,
    retryConfig: retries ?? client._options.retryConfig ?? { strategy: "none" },
    resolvedSecurity: security,
  };
  const created = client._createRequest(
    context,
    {
      method: op.method,
      path,
      query,
      baseURL: base,
      body,
      headers,
      security,
      userAgent: op.userAgent ?? SDK_METADATA.userAgent,
      timeoutMs: timeout,
    },
    options,
  );
  if (!created.ok) throw created.error;
  return { request: created.value, context };
}

function matcher(reply: Reply): m.Matcher<unknown, unknown> {
  if (reply.kind === "empty") return m.nil(reply.status, { parse: () => undefined });
  const options = { ctype: reply.media };
  switch (reply.kind) {
    case "stream":
      return m.sse(
        reply.status,
        {
          parse(body) {
            if (!(body instanceof ReadableStream)) throw new Error("Missing event stream");
            return EventStream.decode(body, reply.parse, reply.sentinel || "[DONE]");
          },
        },
        options,
      );
    case "events":
    case "raw":
      return m.stream(reply.status, reply.parse, options);
    case "headers":
      return m.json(reply.status, reply.parse, { ...options, key: "Result", hdrs: true });
    case "error":
      return m.jsonErr(reply.status, reply.parse, options);
    case "text":
      return m.text(reply.status, reply.parse, options);
    case "json":
      return m.json(reply.status, reply.parse, options);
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
  const res = await client._do(request, {
    context,
    retryConfig: context.retryConfig,
    retryCodes: options.retryCodes ?? ["429", "500", "502", "503", "504"],
    isErrorStatusCode: (status) => status >= 400,
  });
  if (!res.ok) return [ERR(res.error as E), { status: "request-error", request }];
  const response = res.value;
  const [value] = await m.match(...replies.map(matcher), m.fail(["4XX", "5XX"]))(response, request);
  return [value as Result<T, E>, { status: "complete", request, response }];
}
