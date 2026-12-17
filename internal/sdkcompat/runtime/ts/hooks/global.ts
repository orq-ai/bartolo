// Application hook. Bartolo only creates this file once.
import type { BeforeRequestContext, BeforeRequestHook } from "./types.js";

export class GlobalHook implements BeforeRequestHook {
  beforeRequest(_ctx: BeforeRequestContext, request: Request): Request {
    return request;
  }
}
