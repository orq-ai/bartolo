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
