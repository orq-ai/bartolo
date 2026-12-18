export type RequestInput = { url: URL; options?: RequestInit };
export type Fetcher = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;
export type Awaitable<T> = T | Promise<T>;
export interface HTTPClientOptions {
  fetcher?: Fetcher;
}
export type BeforeRequestHook = (req: Request) => Awaitable<Request | void>;
export type RequestErrorHook = (err: unknown, req: Request) => Awaitable<void>;
export type ResponseHook = (res: Response, req: Request) => Awaitable<void>;
type Hooks = { beforeRequest: BeforeRequestHook; requestError: RequestErrorHook; response: ResponseHook };

export class HTTPClient {
  private readonly fetcher: Fetcher;
  private readonly hooks: { [K in keyof Hooks]: Set<Hooks[K]> } = {
    beforeRequest: new Set(),
    requestError: new Set(),
    response: new Set(),
  };
  constructor(options: HTTPClientOptions = {}) {
    this.fetcher = options.fetcher ?? ((req, init) => globalThis.fetch(req, init));
  }
  addHook<K extends keyof Hooks>(hook: K, fn: Hooks[K]): this {
    this.hooks[hook].add(fn);
    return this;
  }
  removeHook<K extends keyof Hooks>(hook: K, fn: Hooks[K]): this {
    this.hooks[hook].delete(fn);
    return this;
  }
  clone(): HTTPClient {
    const clone = new HTTPClient({ fetcher: this.fetcher });
    for (const fn of this.hooks.beforeRequest) clone.addHook("beforeRequest", fn);
    for (const fn of this.hooks.requestError) clone.addHook("requestError", fn);
    for (const fn of this.hooks.response) clone.addHook("response", fn);
    return clone;
  }
  async request(request: Request): Promise<Response> {
    try {
      for (const hook of this.hooks.beforeRequest) request = (await hook(request)) ?? request;
      const response = await this.fetcher(request);
      for (const hook of this.hooks.response) await hook(response, request);
      return response;
    } catch (error) {
      for (const hook of this.hooks.requestError) await hook(error, request);
      throw error;
    }
  }
}

export type StatusCodePredicate = number | string | (number | string)[];

export function matchContentType(response: Response, pattern: string): boolean {
  if (pattern === "*" || pattern === "*/*") return true;
  const media = response.headers.get("content-type")?.split(";", 1)[0]?.trim().toLowerCase() ?? "";
  const parts = media.split("/");
  const desired = pattern.toLowerCase().split("/");
  return desired.length === parts.length && desired.every((part, i) => part === "*" || part === parts[i]);
}

export function matchStatusCode(response: Response, codes: StatusCodePredicate): boolean {
  const status = String(response.status);
  return (Array.isArray(codes) ? codes : [codes]).some((value) => {
    const code = String(value).toUpperCase();
    return code === "DEFAULT" || code === status || code === status[0] + "XX";
  });
}

export function matchResponse(response: Response, code: StatusCodePredicate, contentTypePattern: string) {
  return matchStatusCode(response, code) && matchContentType(response, contentTypePattern);
}

type NetworkFailure = { code?: string; name?: string; message?: string; cause?: { code?: string } };

export function isConnectionError(err: unknown): boolean {
  const e = err as NetworkFailure | null;
  return (
    /^(ECONN|EHOST|ENET|ENOTFOUND|EPIPE|EAI_AGAIN|UND_ERR_)/.test(e?.code ?? e?.cause?.code ?? "") ||
    /fetch failed|failed to fetch|network error|network request failed|networkerror|load failed/i.test(
      e?.message ?? "",
    )
  );
}
export function isTimeoutError(err: unknown): boolean {
  const e = err as NetworkFailure | null;
  return (
    e?.name === "TimeoutError" || /^(ETIMEDOUT|UND_ERR_.*TIMEOUT)$/.test(e?.code ?? e?.cause?.code ?? "")
  );
}
export function isAbortError(err: unknown): boolean {
  return (err as NetworkFailure | null)?.name === "AbortError";
}
