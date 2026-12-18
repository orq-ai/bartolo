import type { HookContext } from "../hooks/types.js";
import {
  ConnectionError,
  InvalidRequestError,
  RequestAbortedError,
  RequestTimeoutError,
  UnexpectedClientError,
} from "../models/errors/httpclienterrors.js";
import { ERR, OK, type Result } from "../types/fp.js";
import { stringToBase64 } from "./base64.js";
import { isAbortError, isConnectionError, isTimeoutError } from "./http.js";
import { env } from "./env.js";
import { combineSignals } from "./primitives.js";
import { retry } from "./retries.js";
import type { SecurityState } from "./security.js";
import { pathToFunc, type Params } from "./url.js";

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

type RequestConfig = {
  method: string;
  path: string;
  baseURL?: string | URL;
  query?: string;
  body?: RequestInit["body"];
  headers?: HeadersInit;
  security?: SecurityState | null;
  uaHeader?: string;
  userAgent?: string;
  timeoutMs?: number;
};

export function encodePath(pathPattern: string, params: Params): Result<string, InvalidRequestError> {
  try {
    return OK(pathToFunc(pathPattern, { rejectDotSegments: true })(params));
  } catch (cause) {
    return ERR(new InvalidRequestError(cause instanceof Error ? cause.message : "Invalid path", { cause }));
  }
}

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
  _createRequest(
    context: HookContext,
    conf: RequestConfig,
    options: RequestOptions = {},
  ): Result<Request, InvalidRequestError | UnexpectedClientError> {
    try {
      const { timeoutMs, retries, retryCodes, serverURL, fetchOptions, ...init } = options;
      const base = (serverURL ?? conf.baseURL ?? this._baseURL)?.toString();
      if (!base) throw new Error("Missing server URL");
      const url = new URL(base);
      url.pathname = url.pathname.replace(/\/$/, "") + "/" + conf.path.replace(/^\/+/, "");
      if (conf.query) url.search = conf.query;
      const headers = new Headers(conf.headers);
      const agent = this._options.userAgent ?? conf.userAgent;
      if (agent) headers.set(conf.uaHeader ?? "User-Agent", agent);
      const security = conf.security;
      if (security) {
        for (const [k, v] of Object.entries(security.headers)) headers.set(k, v);
        for (const [k, v] of Object.entries(security.queryParams)) url.searchParams.set(k, v);
        const { username, password } = security.basic;
        if (username != null && password != null)
          headers.set("Authorization", "Basic " + stringToBase64(username + ":" + password));
      }
      const cookies = Object.entries(security?.cookies ?? {}).map(
        ([k, v]) => k + "=" + encodeURIComponent(v),
      );
      if (!headers.has("Cookie") || cookies.length) headers.set("Cookie", cookies.join("; "));
      for (const extra of [fetchOptions?.headers, init.headers]) {
        new Headers(extra).forEach((value, name) => headers.set(name, value));
      }
      const timeout = timeoutMs ?? this._options.timeoutMs ?? conf.timeoutMs ?? 0;
      const signal = combineSignals(
        init.signal,
        fetchOptions?.signal,
        timeout > 0 ? AbortSignal.timeout(timeout) : null,
      );
      const input = this._options.hooks.beforeCreateRequest(context, {
        url,
        options: { ...fetchOptions, ...init, method: conf.method, headers, body: conf.body ?? null, signal },
      });
      return OK(new Request(input.url, input.options));
    } catch (cause) {
      return ERR(new InvalidRequestError("Invalid request", { cause }));
    }
  }

  async _do(
    request: Request,
    options: {
      context: HookContext;
      isErrorStatusCode: (statusCode: number) => boolean;
      retryConfig: RetryConfig;
      retryCodes: string[];
    },
  ): Promise<
    Result<Response, RequestAbortedError | RequestTimeoutError | ConnectionError | UnexpectedClientError>
  > {
    const { context, retryConfig, retryCodes } = options;
    const { hooks, httpClient } = this._options;
    const logger = this._options.debugLogger ?? (env().ORQ_DEBUG ? console : undefined);
    // Log the operation and status only. Credentials and payloads stay private.
    const send = async () => {
      request.signal.throwIfAborted();
      const next = retryConfig.strategy === "none" ? request : request.clone();
      const ready = await hooks.beforeRequest(context, next);
      logger?.log("Request", context.operationID, ready.method);
      const res = await httpClient!.request(ready);
      logger?.log("Response", context.operationID, res.status);
      return res;
    };
    try {
      let response: Response;
      try {
        response = await retry(send, { config: retryConfig, statusCodes: retryCodes }, request.signal);
      } catch (cause) {
        const handled = await hooks.afterError(context, null, cause);
        if (handled.error || !handled.response) throw handled.error ?? cause;
        return OK(handled.response);
      }
      if (!options.isErrorStatusCode(response.status))
        return OK(await hooks.afterSuccess(context, response));
      const handled = await hooks.afterError(context, response, undefined);
      if (handled.error) throw handled.error;
      return OK(handled.response ?? response);
    } catch (cause) {
      const reason = request.signal.aborted ? request.signal.reason : cause;
      const ErrorType = isTimeoutError(reason)
        ? RequestTimeoutError
        : isAbortError(reason) || request.signal.aborted
          ? RequestAbortedError
          : isConnectionError(cause)
            ? ConnectionError
            : UnexpectedClientError;
      return ERR(new ErrorType(String(cause), { cause }));
    }
  }
}
