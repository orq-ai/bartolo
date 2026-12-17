import { SDKHooks } from "../hooks/hooks.js";
import { serverURLFromOptions, type SDKOptions } from "./config.js";
import { HTTPClient } from "./http.js";
import type { RetryConfig } from "./retries.js";

type FetchOptions = Omit<RequestInit, "method" | "body">;
export type RequestOptions = FetchOptions & {
  timeoutMs?: number;
  retries?: RetryConfig;
  retryCodes?: string[];
  serverURL?: string | URL;
  fetchOptions?: FetchOptions;
};

export class ClientSDK {
  readonly _options: SDKOptions & { hooks: SDKHooks };
  readonly _baseURL: URL | null;
  constructor(options: SDKOptions = {}) {
    const existing = (options as SDKOptions & { hooks?: SDKHooks }).hooks;
    const hooks = existing ?? new SDKHooks();
    const settings = {
      client: options.httpClient ?? new HTTPClient(),
      baseURL: serverURLFromOptions(options),
    };
    const { client, baseURL } = existing ? settings : hooks.sdkInit(settings);
    this._options = { ...options, serverURL: baseURL?.toString(), httpClient: client, hooks };
    this._baseURL = baseURL;
  }
}
