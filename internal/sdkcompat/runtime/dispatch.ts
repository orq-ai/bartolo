// The contract supplies model codecs. Operation URLs and parameter locations
// come from the schema at generation time.
import type { HookContext } from "../hooks/types.js";
import { appendForm, encodeFormQuery, encodeJSON, encodeSimple, normalizeBlob } from "./encodings.js";
import { bytesToBlob, getContentTypeFromFileName, readableStreamToArrayBuffer } from "./files.js";
import type { MatchFunc } from "./matchers.js";
import { safeParse } from "./schemas.js";
import { ClientSDK, encodePath, RequestOptions } from "./sdks.js";
import { extractSecurity, resolveGlobalSecurity } from "./security.js";
import type { APICall } from "../types/async.js";
import { isBlobLike } from "../types/blobs.js";
import type { Result } from "../types/fp.js";
import { isReadableStream } from "../types/streams.js";

interface Operation {
  method: string;
  path: string;
  id: string;
  timeout: number;
  userAgent?: string;
  content?: string;
  formJSON?: string[];
  httpMeta?: boolean;
  required?: boolean;
  public?: boolean;
  pathParams?: string[];
  query?: string[];
  headers?: string[];
  aliases?: Record<string, string>;
  accept: string;
}

type Fields = Record<string, unknown>;

async function multipart(input: Fields, jsonFields: string[] = []): Promise<FormData> {
  const data = new FormData();
  for (const [key, value] of Object.entries(input)) {
    if (value == null) continue;
    if (jsonFields.includes(key)) {
      appendForm(data, key, encodeJSON(key, value, { explode: true }));
    } else if (isBlobLike(value)) {
      appendForm(data, key, await normalizeBlob(value), "name" in value ? String(value.name) : undefined);
    } else if (value && typeof value === "object" && "fileName" in value && "content" in value) {
      const file = value as {
        fileName: string;
        content: Blob | ArrayBuffer | Uint8Array | ReadableStream<Uint8Array>;
      };
      const content = isReadableStream(file.content)
        ? await readableStreamToArrayBuffer(file.content)
        : file.content;
      const mime = getContentTypeFromFileName(file.fileName) ?? "application/octet-stream";
      appendForm(data, key, bytesToBlob(content, mime), file.fileName);
    } else {
      appendForm(data, key, value);
    }
  }
  return data;
}

export async function dispatch<T, E>(
  client: ClientSDK,
  operation: Operation,
  input: unknown,
  schema: { parse(value: unknown): unknown } | undefined,
  bodyKey: string,
  match: MatchFunc<T, E>,
  options?: RequestOptions & { acceptHeaderOverride?: string },
): Promise<[Result<T, E>, APICall]> {
  const parsed = safeParse(
    input,
    (value) => (schema ? schema.parse(value) : value),
    "Input validation failed",
  );
  if (!parsed.ok) return [parsed as Result<T, E>, { status: "invalid" }];
  const fields = (parsed.value ?? {}) as Fields;
  const field = (key: string) => fields[operation.aliases?.[key] ?? key];
  const pathParams = Object.fromEntries(
    (operation.pathParams ?? []).map((key) => [
      key,
      encodeSimple(key, field(key), { explode: false, charEncoding: "percent" }),
    ]),
  );
  const path = encodePath(operation.path, pathParams);
  if (!path.ok) return [path as Result<T, E>, { status: "invalid" }];
  const query = encodeFormQuery(
    Object.fromEntries((operation.query ?? []).map((key) => [key, field(key)])),
  );
  const headers = new Headers({ Accept: options?.acceptHeaderOverride ?? operation.accept });
  for (const name of operation.headers ?? []) {
    if (field(name) !== undefined) headers.set(name, String(field(name)));
  }
  const value = bodyKey ? fields[bodyKey] : parsed.value;
  let body: BodyInit | null = null;
  if (operation.content === "multipart/form-data") {
    body = await multipart(value as Fields, operation.formJSON);
  } else if (operation.content) {
    headers.set("Content-Type", operation.content);
    body = encodeJSON("body", value, { explode: true }) ?? null;
  }
  const source = operation.public ? undefined : client._options.apiKey;
  const key = await extractSecurity(source);
  const security = operation.public ? null : resolveGlobalSecurity(key == null ? {} : { apiKey: key });
  const context: HookContext & { retryCodes: string[] } = {
    options: client._options,
    baseURL: options?.serverURL ?? client._baseURL ?? "",
    operationID: operation.id,
    oAuth2Scopes: null,
    resolvedSecurity: security,
    securitySource: source,
    retryConfig: options?.retries ?? client._options.retryConfig ?? { strategy: "none" },
    retryCodes: options?.retryCodes ?? ["429", "500", "502", "503", "504"],
  };
  const built = client._createRequest(
    context,
    {
      method: operation.method,
      path: path.value,
      baseURL: options?.serverURL,
      query,
      headers,
      body,
      security,
      userAgent: client._options.userAgent ?? operation.userAgent,
      timeoutMs: options?.timeoutMs || client._options.timeoutMs || operation.timeout,
    },
    options,
  );
  if (!built.ok) return [built as Result<T, E>, { status: "invalid" }];
  const request = built.value;
  const sent = await client._do(request, {
    context,
    isErrorStatusCode: (code) => code >= 400 && code < 600,
    retryConfig: context.retryConfig,
    retryCodes: context.retryCodes,
  });
  if (!sent.ok) return [sent as Result<T, E>, { status: "request-error", request }];
  const response = sent.value;
  const metadata = operation.httpMeta
    ? { extraFields: { HttpMeta: { Response: response, Request: request } } }
    : undefined;
  const [result] = await match(response, request, metadata);
  return [result, { status: "complete", request, response }];
}
