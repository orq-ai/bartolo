export interface RequestOptions {
  serverURL?: string;
  headers?: HeadersInit;
  timeoutMs?: number;
  retries?: number;
  signal?: AbortSignal;
}

export interface ClientOptions extends RequestOptions {
  apiKey?: string | (() => string | Promise<string>);
  credentials?: Record<string, string>;
  userAgent?: string;
  fetch?: typeof globalThis.fetch;
}

export class APIError extends Error {
  constructor(
    readonly status: number,
    readonly body: unknown,
    readonly headers: Headers,
  ) {
    super(`HTTP ${status}`);
    this.name = "APIError";
  }
}

interface Codec {
  fields?: [string, string, string][];
  variants?: string[];
  property?: string;
  tags?: Record<string, string>;
  collection?: string;
}
export type Codecs = Record<string, Codec>;

interface Parameter {
  key: string;
  name: string;
  in: string;
  style?: string;
  explode: boolean;
  type?: string;
  required?: boolean;
}

interface Media {
  media: string;
  encoding: string;
  type?: string;
  sentinel?: string;
  envelope?: boolean;
}

interface Operation {
  method: string;
  path: string;
  params?: Parameter[];
  body?: Media;
  required?: boolean;
  accept?: string;
  results: Record<string, Media | null>;
  security?: { id: string; in: string; name: string; scheme?: string }[][];
  timeout?: number;
}

type Values = Record<string, unknown>;

function record(value: unknown): value is Values {
  return typeof value === "object" && value !== null && !Array.isArray(value) && !(value instanceof Blob);
}

// Map only declared keys. Preserve extra keys and unknown union variants.
function convert(codecs: Codecs, type: string, value: unknown, outbound: boolean): unknown {
  if (!type || value == null) return value;
  const codec = Object.hasOwn(codecs, type) ? codecs[type] : undefined;
  if (codec?.collection) type = codec.collection;
  if (type.startsWith("[]") && Array.isArray(value)) {
    return value.map((item) => convert(codecs, type.slice(2), item, outbound));
  }
  if (type.startsWith("{}") && record(value)) {
    return Object.fromEntries(
      Object.entries(value).map(([k, v]) => [k, convert(codecs, type.slice(2), v, outbound)]),
    );
  }
  if (!codec) return value;
  if (codec.variants) {
    if (Array.isArray(value)) {
      const array = codec.variants.find((v) => v.startsWith("[]"));
      return array ? convert(codecs, array, value, outbound) : value;
    }
    if (!record(value)) return value;
    let best = "",
      score = 0;
    for (const variant of codec.variants) {
      const fields = codecs[variant]?.fields;
      if (!fields) continue;
      const key = fields.find((f) => f[1] === codec.property)?.[outbound ? 0 : 1];
      if (key && codec.tags && Object.hasOwn(codec.tags, String(value[key]))) {
        best = codec.tags[String(value[key])]!;
        break;
      }
      const hits = fields.filter((f) => Object.hasOwn(value, f[outbound ? 0 : 1])).length;
      if (hits > score) {
        score = hits;
        best = variant;
      }
    }
    return best ? convert(codecs, best, value, outbound) : value;
  }
  if (!codec.fields || !record(value)) return value;
  const output: Values = Object.create(null);
  const fields = new Map(codec.fields.map((f) => [f[outbound ? 0 : 1], f]));
  for (const [k, v] of Object.entries(value)) {
    const field = fields.get(k);
    if (field) output[field[outbound ? 1 : 0]] = convert(codecs, field[2], v, outbound);
    else output[k] = v;
  }
  return { ...output };
}

function scalar(value: unknown): string {
  return typeof value === "object" ? JSON.stringify(value) : String(value);
}

function entries(p: Parameter, value: unknown): [string, string][] {
  if (Array.isArray(value)) {
    if (p.explode && (p.in === "query" || p.in === "cookie")) {
      return value.map((item) => [p.name, scalar(item)]);
    }
    const sep = p.style === "pipeDelimited" ? "|" : p.style === "spaceDelimited" ? " " : ",";
    return [[p.name, value.map(scalar).join(sep)]];
  }
  if (record(value)) {
    const parts = Object.entries(value);
    if (p.style === "deepObject") return parts.map(([k, v]) => [`${p.name}[${k}]`, scalar(v)]);
    if (p.explode && (p.in === "query" || p.in === "cookie")) return parts.map(([k, v]) => [k, scalar(v)]);
    return [
      [p.name, parts.flatMap(([k, v]) => (p.explode ? [k + "=" + scalar(v)] : [k, scalar(v)])).join(",")],
    ];
  }
  return [[p.name, scalar(value)]];
}

function encodeBody(media: Media, value: unknown, headers: Headers): BodyInit {
  if (media.encoding === "multipart") {
    const form = new FormData();
    for (const [key, item] of Object.entries(value as Values)) {
      for (const v of Array.isArray(item) ? item : [item]) {
        if (v !== undefined) form.append(key, v instanceof Blob ? v : scalar(v));
      }
    }
    headers.delete("Content-Type");
    return form;
  }
  headers.set("Content-Type", media.media);
  if (media.encoding === "json") return JSON.stringify(value);
  if (media.encoding === "form") {
    const form = new URLSearchParams();
    for (const [k, v] of Object.entries(value as Values)) {
      for (const item of Array.isArray(v) ? v : [v]) if (item !== undefined) form.append(k, scalar(item));
    }
    return form;
  }
  if (media.encoding === "text") return String(value);
  return value as Blob;
}

async function* lines(response: Response): AsyncGenerator<string> {
  if (!response.body) return;
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  try {
    for (;;) {
      const { value, done } = await reader.read();
      buffer += decoder.decode(value, { stream: !done });
      const parts = buffer.split("\n");
      buffer = parts.pop()!;
      for (const line of parts) yield line.replace(/\r$/, "");
      if (done) break;
    }
    if (buffer) yield buffer.replace(/\r$/, "");
    yield "";
  } finally {
    await reader.cancel();
    reader.releaseLock();
  }
}

async function* events(response: Response, media: Media, codecs: Codecs) {
  let data: string[] = [];
  let event: string | undefined, id: string | undefined;
  let retry: number | undefined;
  for await (const line of lines(response)) {
    if (media.encoding === "json-lines") {
      if (!line.trim()) continue;
      data.push(line);
    } else if (line) {
      const i = line.indexOf(":");
      const key = i < 0 ? line : line.slice(0, i);
      const value = i < 0 ? "" : line.slice(i + 1).replace(/^ /, "");
      if (key === "data") data.push(value);
      if (key === "event") event = value;
      if (key === "id" && !value.includes("\0")) id = value;
      if (key === "retry" && /^\d+$/.test(value)) retry = Number(value);
      continue;
    }
    if (data.length === 0) {
      event = undefined;
      continue;
    }
    const raw = data.join("\n");
    if (media.sentinel && raw === media.sentinel) return;
    let parsed: unknown;
    try {
      parsed = JSON.parse(raw);
    } catch (error) {
      if (media.encoding === "json-lines") throw error;
      parsed = raw;
    }
    // An envelope schema already describes the full frame. Decode it once,
    // including the event discriminator and the wire keys inside data.
    if (media.envelope) {
      const frame: Values = { data: parsed };
      if (event) frame.event = event;
      if (id) frame.id = id;
      if (retry !== undefined) frame.retry = retry;
      parsed = frame;
    }
    yield convert(codecs, media.type ?? "", parsed, false);
    data = [];
    event = undefined;
  }
}

function retryDelay(response: Response, attempt: number): number | undefined {
  if (![408, 429, 500, 502, 503, 504].includes(response.status)) return;
  const header = response.headers.get("retry-after")?.trim();
  if (header) {
    const delay = /^\d+$/.test(header) ? Number(header) * 1000 : Date.parse(header) - Date.now();
    if (!Number.isNaN(delay)) return delay > 60000 ? undefined : Math.max(0, delay);
  }
  return Math.min(100 * 2 ** attempt, 5000);
}

function wait(delay: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    signal?.throwIfAborted();
    const abort = () => {
      clearTimeout(timer);
      reject(signal?.reason);
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", abort);
      resolve();
    }, delay);
    signal?.addEventListener("abort", abort, { once: true });
  });
}

export class Runtime {
  constructor(
    private readonly options: ClientOptions,
    private readonly codecs: Codecs,
    private readonly defaults: Required<
      Pick<ClientOptions, "serverURL" | "userAgent" | "timeoutMs" | "retries">
    >,
  ) {}

  async call<T>(op: Operation, input: Values, options: RequestOptions): Promise<T> {
    const base = options.serverURL ?? this.options.serverURL ?? this.defaults.serverURL;
    if (!base) throw new Error("Set serverURL to an API endpoint");
    const url = new URL(base);
    if (!["http:", "https:"].includes(url.protocol))
      throw new Error("Set serverURL to an HTTP(S) endpoint");
    let path = op.path;
    if (!path.startsWith("/") || /[?#]/.test(path)) throw new Error("Invalid operation path");
    const headers = new Headers(this.options.headers);
    if (op.accept) headers.set("Accept", op.accept);
    headers.set("User-Agent", this.options.userAgent ?? this.defaults.userAgent);
    const cookies: string[] = [];
    for (const p of op.params ?? []) {
      const v = Object.hasOwn(input, p.key) ? input[p.key] : undefined;
      if (v === undefined) {
        if (p.required) throw new TypeError("Missing parameter " + p.key);
        continue;
      }
      for (const [key, value] of entries(p, convert(this.codecs, p.type ?? "", v, true))) {
        if (p.in === "path") {
          if (!value || value === "." || value === "..") throw new Error("Invalid path parameter " + key);
          path = path.replaceAll("{" + key + "}", () => encodeURIComponent(value));
        } else if (p.in === "query") url.searchParams.append(key, value);
        else if (p.in === "header") headers.set(key, value);
        else if (p.in === "cookie") cookies.push(key + "=" + encodeURIComponent(value));
      }
    }
    if (/[{}]/.test(path)) throw new Error("Unresolved path parameter");
    url.pathname = url.pathname.replace(/\/$/, "") + path;
    if (op.security?.length) {
      const byID = this.options.credentials ?? {};
      const apiKey = this.options.apiKey;
      const group =
        op.security.find(
          (g) =>
            g.length && g.every((c) => c.in && (Object.hasOwn(byID, c.id) || (g.length === 1 && apiKey))),
        ) ?? op.security.find((g) => !g.length);
      if (!group) throw new Error("Missing required credentials");
      for (const c of group) {
        const token = Object.hasOwn(byID, c.id)
          ? byID[c.id]
          : typeof apiKey === "function"
            ? await apiKey()
            : apiKey;
        if (!token) throw new Error("Missing credential " + c.id);
        const value =
          c.scheme === "Basic" ? btoa(String.fromCharCode(...new TextEncoder().encode(token))) : token;
        if (c.in === "header") headers.set(c.name, c.scheme ? c.scheme + " " + value : value);
        if (c.in === "query") url.searchParams.set(c.name, value);
        if (c.in === "cookie") cookies.push(c.name + "=" + encodeURIComponent(value));
      }
    }
    if (cookies.length) headers.set("Cookie", cookies.join("; "));
    if (op.required && input.body === undefined) throw new TypeError("Missing request body");
    const body =
      op.body && input.body !== undefined
        ? encodeBody(op.body, convert(this.codecs, op.body.type ?? "", input.body, true), headers)
        : undefined;
    new Headers(options.headers).forEach((value, key) => headers.set(key, value));
    const timeout = options.timeoutMs ?? this.options.timeoutMs ?? op.timeout ?? this.defaults.timeoutMs;
    const signal = options.signal ?? this.options.signal;
    const retries = ["GET", "HEAD", "PUT", "DELETE", "OPTIONS"].includes(op.method)
      ? (options.retries ?? this.options.retries ?? this.defaults.retries)
      : 0;
    const fetcher = this.options.fetch ?? globalThis.fetch;
    let response: Response;
    for (let attempt = 0; ; attempt++) {
      const deadline = timeout > 0 ? AbortSignal.timeout(timeout) : undefined;
      const combined = deadline && signal ? AbortSignal.any([signal, deadline]) : (deadline ?? signal);
      response = await fetcher(url, {
        method: op.method,
        headers,
        body,
        signal: combined,
        redirect: "manual",
      });
      const delay = retryDelay(response, attempt);
      if (attempt >= retries || delay === undefined) break;
      await response.body?.cancel();
      await wait(delay, signal);
    }
    if (!response.ok) {
      const text = await response.text();
      let error: unknown = text;
      try {
        error = JSON.parse(text);
      } catch {
        /* not JSON */
      }
      throw new APIError(response.status, error, response.headers);
    }
    const status = String(response.status);
    const result = Object.hasOwn(op.results, status) ? op.results[status] : op.results["2XX"];
    if (!result || response.status === 204 || op.method === "HEAD") {
      await response.body?.cancel();
      return undefined as T;
    }
    switch (result.encoding) {
      case "event-stream":
      case "json-lines":
        return events(response, result, this.codecs) as T;
      case "text":
        return (await response.text()) as T;
      case "json":
        return convert(this.codecs, result.type ?? "", await response.json(), false) as T;
      default:
        return new Uint8Array(await response.arrayBuffer()) as T;
    }
  }
}
