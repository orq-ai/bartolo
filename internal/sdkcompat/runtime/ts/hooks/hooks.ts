import type * as t from "./types.js";
import type { RequestInput } from "../lib/http.js";
import { initHooks } from "./registration.js";

export class SDKHooks implements t.Hooks {
  sdkInitHooks: t.SDKInitHook[] = [];
  beforeCreateRequestHooks: t.BeforeCreateRequestHook[] = [];
  beforeRequestHooks: t.BeforeRequestHook[] = [];
  afterSuccessHooks: t.AfterSuccessHook[] = [];
  afterErrorHooks: t.AfterErrorHook[] = [];
  constructor() {
    initHooks(this);
  }
  registerSDKInitHook(hook: t.SDKInitHook) {
    this.sdkInitHooks.push(hook);
  }
  registerBeforeCreateRequestHook(hook: t.BeforeCreateRequestHook) {
    this.beforeCreateRequestHooks.push(hook);
  }
  registerBeforeRequestHook(hook: t.BeforeRequestHook) {
    this.beforeRequestHooks.push(hook);
  }
  registerAfterSuccessHook(hook: t.AfterSuccessHook) {
    this.afterSuccessHooks.push(hook);
  }
  registerAfterErrorHook(hook: t.AfterErrorHook) {
    this.afterErrorHooks.push(hook);
  }

  sdkInit(options: t.SDKInitOptions) {
    return this.sdkInitHooks.reduce((cfg, hook) => hook.sdkInit(cfg), options);
  }
  beforeCreateRequest(ctx: t.HookContext, input: RequestInput) {
    return this.beforeCreateRequestHooks.reduce(
      (value, hook) => hook.beforeCreateRequest(ctx, value),
      input,
    );
  }
  async beforeRequest(ctx: t.HookContext, request: Request) {
    for (const hook of this.beforeRequestHooks) request = await hook.beforeRequest(ctx, request);
    return request;
  }
  async afterSuccess(ctx: t.HookContext, response: Response) {
    for (const hook of this.afterSuccessHooks) response = await hook.afterSuccess(ctx, response);
    return response;
  }
  async afterError(ctx: t.HookContext, response: Response | null, error: unknown) {
    for (const hook of this.afterErrorHooks)
      ({ response, error } = await hook.afterError(ctx, response, error));
    return { response, error };
  }
}
