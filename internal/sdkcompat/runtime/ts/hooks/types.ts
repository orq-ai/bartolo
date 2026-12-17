import type { SecurityState } from "../lib/security.js";
import type { SDKOptions } from "../lib/config.js";
import type { HTTPClient, RequestInput } from "../lib/http.js";
import type { RetryConfig } from "../lib/retries.js";

export type HookContext = {
  options: SDKOptions;
  operationID: string;
  baseURL: string | URL;
  oAuth2Scopes: string[] | null;
  securitySource?: SDKOptions["apiKey"];
  resolvedSecurity: SecurityState | null;
  retryConfig: RetryConfig;
  timeoutMs?: number;
};

export type Awaitable<T> = T | Promise<T>;
export type SDKInitOptions = { baseURL: URL | null; client: HTTPClient };
export type BeforeCreateRequestContext = HookContext;
export type BeforeRequestContext = HookContext;
export type AfterSuccessContext = HookContext;
export type AfterErrorContext = HookContext;
export interface SDKInitHook {
  sdkInit(options: SDKInitOptions): SDKInitOptions;
}
export interface BeforeCreateRequestHook {
  beforeCreateRequest(ctx: HookContext, input: RequestInput): RequestInput;
}
export interface BeforeRequestHook {
  beforeRequest(ctx: HookContext, request: Request): Awaitable<Request>;
}
export interface AfterSuccessHook {
  afterSuccess(ctx: HookContext, response: Response): Awaitable<Response>;
}
export interface AfterErrorHook {
  afterError(
    ctx: HookContext,
    response: Response | null,
    error: unknown,
  ): Awaitable<{ response: Response | null; error: unknown }>;
}
export type Hook =
  SDKInitHook | BeforeCreateRequestHook | BeforeRequestHook | AfterSuccessHook | AfterErrorHook;
export interface Hooks {
  registerSDKInitHook(hook: SDKInitHook): void;
  registerBeforeCreateRequestHook(hook: BeforeCreateRequestHook): void;
  registerBeforeRequestHook(hook: BeforeRequestHook): void;
  registerAfterSuccessHook(hook: AfterSuccessHook): void;
  registerAfterErrorHook(hook: AfterErrorHook): void;
}
